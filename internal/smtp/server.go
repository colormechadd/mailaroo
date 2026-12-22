package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/pipeline"
	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

// RecipientInfo stores mapping details for a recipient
type RecipientInfo struct {
	Address     string
	MailboxID   uuid.UUID
	MappingID   uuid.UUID
	RcptSteps   []models.IngestionStep
	IsBounce    bool
	BounceJobID uuid.UUID
}

// SMTPAuthDB provides user authentication and sending permission checks.
type SMTPAuthDB interface {
	GetUserByUsername(ctx context.Context, username string) (*models.User, error)
	IsAuthorizedSendingAddress(ctx context.Context, userID uuid.UUID, address string) (bool, error)
}

// SMTPOutboundDB provides outbound job creation.
type SMTPOutboundDB interface {
	InsertOutboundJob(ctx context.Context, emailID *uuid.UUID, fromAddress string, recipients []string, rawMessage []byte) (*models.OutboundJob, error)
}

// Backend implements smtp.Backend
type Backend struct {
	cfg         config.SMTPConfig
	rateCfg     config.RateLimitConfig
	db          db.MailDB
	rateLimitDB db.RateLimitDB
	pipeline    *pipeline.Pipeline
	authDB      SMTPAuthDB
	outboundDB  SMTPOutboundDB
	logger      *slog.Logger
	mu          sync.Mutex
	userLimit   map[uuid.UUID]*rate.Limiter
}

func (bkd *Backend) getUserOutboundLimiter(userID uuid.UUID) *rate.Limiter {
	bkd.mu.Lock()
	defer bkd.mu.Unlock()
	if l, ok := bkd.userLimit[userID]; ok {
		return l
	}
	r := rate.Every(time.Hour / time.Duration(bkd.rateCfg.OutboundPerUserHour))
	l := rate.NewLimiter(r, bkd.rateCfg.OutboundPerUserHour)
	bkd.userLimit[userID] = l
	return l
}

func (bkd *Backend) NewSession(c *gosmtp.Conn) (gosmtp.Session, error) {
	remoteIP, _, _ := net.SplitHostPort(c.Conn().RemoteAddr().String())
	bkd.logger.Info("new smtp connection", "remote_addr", c.Conn().RemoteAddr().String())

	parsedIP := net.ParseIP(remoteIP)

	// Pipeline connect hooks (rate limiting, IP blocklist, DNSBL, etc.)
	ictx := &pipeline.IngestionContext{RemoteIP: parsedIP}
	connectSteps, err := bkd.pipeline.RunStageBuffered(context.Background(), pipeline.StageConnect, ictx)
	if err != nil {
		bkd.logger.Warn("smtp connection rejected by pipeline hook", "ip", remoteIP, "error", err)
		var re *pipeline.RejectError
		if errors.As(err, &re) {
			return nil, &gosmtp.SMTPError{Code: re.Code, Message: re.Message}
		}
		return nil, &gosmtp.SMTPError{Code: 421, Message: "Connection rejected"}
	}

	return &Session{
		backend:      bkd,
		remoteIP:     parsedIP,
		connectSteps: connectSteps,
	}, nil
}

// Session implements smtp.Session
type Session struct {
	backend       *Backend
	remoteIP      net.IP
	from          string
	to            []RecipientInfo
	connectSteps  []models.IngestionStep
	mailFromSteps []models.IngestionStep

	// Auth state (for authenticated MTA relay)
	authenticated bool
	userID        uuid.UUID
}

func (s *Session) AuthMechanisms() []string {
	if !s.backend.cfg.AuthEnabled {
		return nil
	}
	return []string{sasl.Plain}
}

func (s *Session) Auth(mech string) (sasl.Server, error) {
	if !s.backend.cfg.AuthEnabled {
		return nil, &gosmtp.SMTPError{
			Code:    503,
			Message: "AUTH not supported",
		}
	}

	return sasl.NewPlainServer(func(identity, username, password string) error {
		user, err := s.backend.authDB.GetUserByUsername(context.Background(), username)
		if err != nil || !user.IsActive {
			return &gosmtp.SMTPError{
				Code:    535,
				Message: "Authentication failed",
			}
		}

		valid, err := auth.ComparePassword(password, user.PasswordHash)
		if err != nil || !valid {
			return &gosmtp.SMTPError{
				Code:    535,
				Message: "Authentication failed",
			}
		}

		s.authenticated = true
		s.userID = user.ID
		return nil
	}), nil
}

func (s *Session) Mail(from string, opts *gosmtp.MailOptions) error {
	s.backend.logger.Info("smtp mail from", "from", from, "remote_ip", s.remoteIP, "authenticated", s.authenticated)

	if s.authenticated {
		ok, err := s.backend.authDB.IsAuthorizedSendingAddress(context.Background(), s.userID, from)
		if err != nil {
			s.backend.logger.Error("smtp: failed to check sending permission", "from", from, "user_id", s.userID, "error", err)
			return &gosmtp.SMTPError{
				Code:    550,
				Message: "Temporary failure checking sending permission",
			}
		}
		if !ok {
			s.backend.logger.Warn("smtp: unauthorized from address", "from", from, "user_id", s.userID)
			return &gosmtp.SMTPError{
				Code:    550,
				Message: "You do not have permission to send from this address",
			}
		}
	}

	// Pipeline mail from hooks (e.g., sender domain validation)
	ictx := &pipeline.IngestionContext{RemoteIP: s.remoteIP, FromAddress: from}
	mailSteps, err := s.backend.pipeline.RunStageBuffered(context.Background(), pipeline.StageMailFrom, ictx)
	if err != nil {
		s.backend.logger.Warn("smtp mail from rejected by pipeline hook", "from", from, "error", err)
		var re *pipeline.RejectError
		if errors.As(err, &re) {
			return &gosmtp.SMTPError{Code: re.Code, Message: re.Message}
		}
		return &gosmtp.SMTPError{Code: 550, Message: "Sender rejected"}
	}

	s.from = from
	s.mailFromSteps = mailSteps
	return nil
}

func (s *Session) Rcpt(to string, opts *gosmtp.RcptOptions) error {
	if s.authenticated {
		s.backend.logger.Debug("smtp rcpt (authenticated)", "to", to, "from", s.from)
		s.to = append(s.to, RecipientInfo{
			Address: to,
		})
		return nil
	}

	// Dedicated bounce address handling (bounces+<jobID>@<domain>)
	if jobID, ok := pipeline.ExtractBounceJobID(to); ok {
		if _, err := s.backend.pipeline.LookupBounceJob(context.Background(), jobID, to); err == nil {
			s.backend.logger.Info("bounce recipient accepted", "to", to, "job_id", jobID)
			s.to = append(s.to, RecipientInfo{
				Address:     to,
				IsBounce:    true,
				BounceJobID: jobID,
			})
			return nil
		}
	}

	// Resolve the target mailbox
	mb, mappingID, err := s.backend.db.LookupMailboxByAddress(context.Background(), to)
	if err != nil {
		s.backend.logger.Warn("recipient rejected: mailbox not found", "to", to, "from", s.from, "error", err)
		return &gosmtp.SMTPError{
			Code:         550,
			EnhancedCode: gosmtp.EnhancedCode{5, 1, 1},
			Message:      "User unknown",
		}
	}

	mbID := mb.ID

	// Greylisting: check (ip, from, to) triplet before running pipeline hooks
	// (gate to avoid writing "accepted" ingestion status for greylisted recipients)
	if s.remoteIP != nil && !s.remoteIP.IsLoopback() && s.backend.rateCfg.GreylistEnabled {
		pass, err := s.backend.rateLimitDB.CheckAndUpdateGreylist(
			context.Background(), s.remoteIP, s.from, to, s.backend.rateCfg.GreylistDelay,
		)
		if err != nil {
			s.backend.logger.Error("greylist check failed", "ip", s.remoteIP, "from", s.from, "to", to, "error", err)
		} else if !pass {
			s.backend.logger.Info("smtp recipient greylisted", "ip", s.remoteIP, "from", s.from, "to", to)
			return &gosmtp.SMTPError{
				Code:         451,
				EnhancedCode: gosmtp.EnhancedCode{4, 7, 1},
				Message:      "Greylisted, please try again later",
			}
		}
	}

	// Pipeline rcpt to hooks (e.g., block rules, additional validation)
	ictx := &pipeline.IngestionContext{
		RemoteIP:         s.remoteIP,
		FromAddress:      s.from,
		ToAddresses:      []string{to},
		TargetMailboxID:  mb.ID,
		AddressMappingID: mappingID,
	}
	rcptSteps, err := s.backend.pipeline.RunStageBuffered(context.Background(), pipeline.StageRcptTo, ictx)
	if err != nil {
		s.backend.logger.Warn("smtp recipient rejected by pipeline hook", "to", to, "error", err)
		var re *pipeline.RejectError
		if errors.As(err, &re) {
			return &gosmtp.SMTPError{Code: re.Code, Message: re.Message}
		}
		return &gosmtp.SMTPError{
			Code:         550,
			EnhancedCode: gosmtp.EnhancedCode{5, 1, 1},
			Message:      "User unknown",
		}
	}

	s.backend.logger.Info("recipient accepted", "to", to, "mailbox_id", mbID)
	s.to = append(s.to, RecipientInfo{
		Address:   to,
		MailboxID: mbID,
		MappingID: mappingID,
		RcptSteps: rcptSteps,
	})
	return nil
}

func (s *Session) Data(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		s.backend.logger.Error("failed to read email data", "error", err)
		return err
	}

	if s.authenticated {
		return s.handleOutbound(data)
	}

	return s.handleInbound(data)
}

func (s *Session) handleOutbound(data []byte) error {
	s.backend.logger.Info("smtp outbound relay", "from", s.from, "rcpt_count", len(s.to), "user_id", s.userID)

	// Rate limit check
	if s.backend.rateCfg.OutboundPerUserHour > 0 {
		limiter := s.backend.getUserOutboundLimiter(s.userID)
		if !limiter.Allow() {
			s.backend.logger.Warn("outbound rate limit exceeded", "user_id", s.userID, "from", s.from)
			return &gosmtp.SMTPError{
				Code:    550,
				Message: "Hourly sending limit reached, please try again later",
			}
		}
	}

	recipients := make([]string, 0, len(s.to))
	for _, rcpt := range s.to {
		recipients = append(recipients, rcpt.Address)
	}

	_, err := s.backend.outboundDB.InsertOutboundJob(
		context.Background(),
		nil,
		s.from,
		recipients,
		data,
	)
	if err != nil {
		s.backend.logger.Error("failed to enqueue outbound job", "from", s.from, "error", err)
		return &gosmtp.SMTPError{
			Code:    550,
			Message: "Failed to queue message for delivery",
		}
	}

	s.backend.logger.Info("outbound message queued for delivery", "from", s.from, "rcpt_count", len(s.to))
	return nil
}

func (s *Session) handleInbound(data []byte) error {
	s.backend.logger.Info("smtp data received, processing message", "from", s.from, "rcpt_count", len(s.to))

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var (
		deliveredCount int
		rejectErr      *pipeline.RejectError
		tempErr        error
	)

	for _, rcpt := range s.to {
		preSteps := make([]models.IngestionStep, 0, len(s.connectSteps)+len(s.mailFromSteps)+len(rcpt.RcptSteps))
		preSteps = append(preSteps, s.connectSteps...)
		preSteps = append(preSteps, s.mailFromSteps...)
		preSteps = append(preSteps, rcpt.RcptSteps...)

		var err error
		if rcpt.IsBounce {
			s.backend.logger.Info("processing bounce DSN", "from", s.from, "to", rcpt.Address, "job_id", rcpt.BounceJobID)
			err = s.backend.pipeline.ProcessBounce(ctx, rcpt.BounceJobID, s.from, rcpt.Address, data, preSteps)
		} else {
			ictx := &pipeline.IngestionContext{
				ID:               uuid.Must(uuid.NewV7()),
				EmailID:          uuid.Must(uuid.NewV7()),
				RemoteIP:         s.remoteIP,
				FromAddress:      s.from,
				ToAddresses:      []string{rcpt.Address},
				RawMessage:       data,
				TargetMailboxID:  rcpt.MailboxID,
				AddressMappingID: rcpt.MappingID,
				PreDataSteps:     preSteps,
			}

			s.backend.logger.Info("processing ingestion", "ingestion_id", ictx.ID, "from", s.from, "to", rcpt.Address)
			err = s.backend.pipeline.Process(ctx, ictx)
		}

		if err != nil {
			var re *pipeline.RejectError
			if errors.As(err, &re) {
				s.backend.logger.Warn("pipeline rejected message", "from", s.from, "to", rcpt.Address, "code", re.Code, "error", re.Message)
				if rejectErr == nil {
					rejectErr = re
				}
			} else {
				s.backend.logger.Error("pipeline processing failed", "from", s.from, "to", rcpt.Address, "error", err)
				if tempErr == nil {
					tempErr = err
				}
			}
			continue
		}

		deliveredCount++
	}

	if tempErr != nil {
		return &gosmtp.SMTPError{
			Code:         451,
			EnhancedCode: gosmtp.EnhancedCode{4, 3, 0},
			Message:      "Temporary failure, please try again later",
		}
	}
	if deliveredCount == 0 && rejectErr != nil {
		return &gosmtp.SMTPError{
			Code:    rejectErr.Code,
			Message: rejectErr.Message,
		}
	}

	return nil
}

func (s *Session) Reset() {
	s.backend.logger.Info("smtp session reset", "from", s.from)
	s.from = ""
	s.to = nil
	s.mailFromSteps = nil
}

func (s *Session) Logout() error {
	s.backend.logger.Info("smtp session logout", "from", s.from)
	return nil
}

// CreateServers initializes and starts the SMTP servers on the configured ports
func CreateServers(cfg config.SMTPConfig, rateCfg config.RateLimitConfig, mailDB db.MailDB, rateLimitDB db.RateLimitDB, p *pipeline.Pipeline, authDB SMTPAuthDB, outboundDB SMTPOutboundDB) ([]*gosmtp.Server, error) {
	var servers []*gosmtp.Server
	be := &Backend{
		cfg:         cfg,
		rateCfg:     rateCfg,
		db:          mailDB,
		rateLimitDB: rateLimitDB,
		pipeline:    p,
		authDB:      authDB,
		outboundDB:  outboundDB,
		logger:      slog.With("service", "smtp"),
		userLimit:   make(map[uuid.UUID]*rate.Limiter),
	}

	var tlsConfig *tls.Config
	if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
		be.logger.Info("loading smtp tls certificates", "cert", cfg.TLSCertFile, "key", cfg.TLSKeyFile)
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load TLS key pair: %w", err)
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	} else {
		be.logger.Warn("no smtp tls certificates provided, STARTTLS will not be available")
	}

	for _, port := range cfg.Ports {
		s := gosmtp.NewServer(be)
		s.Addr = fmt.Sprintf(":%d", port)
		s.Domain = cfg.Domain
		s.ReadTimeout = cfg.ReadTimeout
		s.WriteTimeout = cfg.WriteTimeout
		s.MaxMessageBytes = cfg.MaxMessageSize
		s.MaxRecipients = cfg.MaxRecipients
		s.AllowInsecureAuth = cfg.AuthEnabled && cfg.TLSCertFile == ""
		s.TLSConfig = tlsConfig

		servers = append(servers, s)
	}

	return servers, nil
}

func StartServer(srv *gosmtp.Server) error {
	log := slog.With("service", "smtp")
	tlsStatus := "disabled"
	if srv.TLSConfig != nil {
		tlsStatus = "enabled"
	}
	log.Info("Starting SMTP server", "addr", srv.Addr, "starttls", tlsStatus)

	var err error
	if strings.HasSuffix(srv.Addr, ":465") || strings.HasSuffix(srv.Addr, ":4650") {
		if srv.TLSConfig == nil {
			log.Error("Implicit TLS requested but no certificates provided. Skipping port.", "addr", srv.Addr)
			return err
		}
		log.Info("Using implicit TLS for port", "addr", srv.Addr)
		err = srv.ListenAndServeTLS()
	} else {
		err = srv.ListenAndServe()
	}

	if err != nil {
		log.Error("SMTP server failed", "addr", srv.Addr, "error", err)
	}
	return err
}
