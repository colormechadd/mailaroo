package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/colormechadd/mailaroo/internal/classifier"
	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/filterengine"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/rspamd"
	"github.com/colormechadd/mailaroo/internal/storage"
	"github.com/colormechadd/mailaroo/pkg/models"
	gomail "github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/time/rate"
)

var stripTagsPolicy = bluemonday.StripTagsPolicy()

type Stage string

const (
	StageConnect  Stage = "connect"
	StageMailFrom Stage = "mail_from"
	StageRcptTo   Stage = "rcpt_to"
	StageData     Stage = "data"
)

type StepStatus string

const (
	StatusPass        StepStatus = "pass"
	StatusFail        StepStatus = "fail"
	StatusNeutral     StepStatus = "neutral"
	StatusQuarantined StepStatus = "quarantined"
	StatusError       StepStatus = "error"
	StatusSkipped     StepStatus = "skipped"
	StatusNone        StepStatus = "none"
)

type Event struct {
	UserID    uuid.UUID
	MailboxID uuid.UUID
	Type      string
}

type Broadcaster interface {
	Broadcast(event Event)
}

type RejectError struct {
	Code    int
	Message string
}

func (e *RejectError) Error() string {
	return e.Message
}

type Step func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error)

type StepRegistration struct {
	Name  string
	Stage Stage
	Fn    Step
}

type Pipeline struct {
	logger     *slog.Logger
	cfg        *config.Config
	db         db.PipelineDB
	storage    storage.Storage
	hub        Broadcaster
	mail       *mail.Service
	rspamd     *rspamd.Client
	classifier classifier.Classifier
	steps      []StepRegistration

	mu              sync.Mutex
	limiters        map[string]*rate.Limiter
	limiterLastSeen map[string]time.Time
	violations      map[string]int
	cleanupTick     int
}

const limiterCleanupInterval = 100
const limiterStaleAge = 10 * time.Minute

func NewPipeline(cfg *config.Config, db db.PipelineDB, storage storage.Storage, hub Broadcaster, mailSvc *mail.Service, rspamdClient *rspamd.Client, classifier classifier.Classifier) *Pipeline {
	p := &Pipeline{
		logger:     slog.With("service", "pipeline"),
		cfg:        cfg,
		db:         db,
		storage:    storage,
		hub:        hub,
		mail:       mailSvc,
		rspamd:     rspamdClient,
		classifier: classifier,
		limiters:        make(map[string]*rate.Limiter),
		limiterLastSeen: make(map[string]time.Time),
		violations:      make(map[string]int),
	}

	p.Register(StageConnect, "ip_block", CheckIPBlock)
	p.Register(StageConnect, "ip_rate_limit", CheckRateLimit)
	p.Register(StageConnect, "rbl", ValidateRBL)
	p.Register(StageRcptTo, "from_address_block", CheckBlockingRules)
	p.Register(StageData, "validate_sender", ValidateSender)
	p.Register(StageData, "check_spam", CheckSpam)
	p.Register(StageData, "from_header_block", CheckHeaderBlockingRules)
	p.Register(StageData, "strip_tracking_pixels", StripTrackingPixels)
	p.Register(StageData, "deliver", Deliver)
	p.Register(StageData, "parse_dsn", ParseDSN)
	p.Register(StageData, "classify_email", ClassifyEmail)
	p.Register(StageData, "apply_filter_rules", ApplyFilterRules)
	p.Register(StageData, "finalize", Finalize)
	p.Register(StageData, "notify", Notify)

	return p
}

type IngestionContext struct {
	ID                  uuid.UUID
	RemoteIP            net.IP
	FromAddress         string
	ToAddresses         []string
	RawMessage          []byte
	TargetMailboxID     uuid.UUID
	AddressMappingID    uuid.UUID
	StorageKey          string
	EmailID             uuid.UUID
	MatchedFilterRuleID *uuid.UUID
	FilterAction        string
	FilterActions       []string
	Quarantined         bool
	IsRead              bool
	Category            string
	FinalStatus         models.EmailStatus
	ParsedMessage       *filterengine.ParsedMessage
}

func formatAddressList(addrs []*gomail.Address) string {
	parts := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if a == nil {
			continue
		}
		if a.Name != "" {
			parts = append(parts, a.String())
		} else if a.Address != "" {
			parts = append(parts, a.Address)
		}
	}
	return strings.Join(parts, ", ")
}

// GetParsedMessage lazily parses ictx.RawMessage once and caches the result.
func (ictx *IngestionContext) GetParsedMessage() *filterengine.ParsedMessage {
	if ictx.ParsedMessage != nil {
		return ictx.ParsedMessage
	}

	msg := &filterengine.ParsedMessage{
		From: ictx.FromAddress,
	}
	if len(ictx.ToAddresses) > 0 {
		msg.To = ictx.ToAddresses[0]
	}

	mr, err := gomail.CreateReader(bytes.NewReader(ictx.RawMessage))
	if err != nil {
		ictx.ParsedMessage = msg
		return msg
	}
	defer mr.Close()

	h := mr.Header
	if addrs, err := h.AddressList("From"); err == nil && len(addrs) > 0 {
		if formatted := formatAddressList(addrs); formatted != "" {
			msg.From = formatted
		}
	} else if rawFrom := strings.TrimSpace(h.Get("From")); rawFrom != "" {
		msg.From = rawFrom
	}

	if addrs, err := h.AddressList("To"); err == nil && len(addrs) > 0 {
		if formatted := formatAddressList(addrs); formatted != "" {
			msg.To = formatted
		}
	} else if rawTo := strings.TrimSpace(h.Get("To")); rawTo != "" {
		msg.To = rawTo
	}

	if subject, err := h.Subject(); err == nil {
		msg.Subject = subject
	}

	var plainBody, htmlBody string
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		switch ph := part.Header.(type) {
		case *gomail.InlineHeader:
			ct, _, _ := ph.ContentType()
			if ct == "text/plain" && plainBody == "" {
				b, _ := io.ReadAll(part.Body)
				plainBody = string(b)
			} else if ct == "text/html" && htmlBody == "" {
				b, _ := io.ReadAll(part.Body)
				htmlBody = string(b)
			}
		case *gomail.AttachmentHeader:
			_ = ph
			msg.HasAttachment = true
		}
	}

	if plainBody != "" {
		msg.Body = plainBody
	} else if htmlBody != "" {
		msg.Body = stripTagsPolicy.Sanitize(htmlBody)
	}

	ictx.ParsedMessage = msg
	return msg
}

func (p *Pipeline) Register(stage Stage, name string, fn Step) {
	p.steps = append(p.steps, StepRegistration{Name: name, Stage: stage, Fn: fn})
}

func (p *Pipeline) NewIngestion(ctx context.Context, ictx *IngestionContext) error {
	ingestion := &models.Ingestion{
		ID:     ictx.ID,
		Status: "processing",
	}
	if ictx.FromAddress != "" {
		ingestion.FromAddress = &ictx.FromAddress
	}
	if len(ictx.ToAddresses) > 0 {
		ingestion.ToAddress = &ictx.ToAddresses[0]
	}
	return p.db.CreateIngestion(ctx, ingestion)
}

func (p *Pipeline) RunStage(ctx context.Context, stage Stage, ictx *IngestionContext) error {
	for _, step := range p.steps {
		if step.Stage != stage {
			continue
		}
		status, stepErr := p.runStep(ctx, ictx, step.Name, step.Fn)
		switch status {
		case StatusFail, StatusError:
			if err := p.db.UpdateIngestionStatus(ctx, ictx.ID, "rejected"); err != nil {
				p.logger.Error("failed to update ingestion status", "ingestion_id", ictx.ID, "error", err)
			}
			if stepErr != nil {
				return stepErr
			}
			return &RejectError{Code: 550, Message: fmt.Sprintf("pipeline step %q rejected", step.Name)}
		}
	}

	if err := p.db.UpdateIngestionStatus(ctx, ictx.ID, "accepted"); err != nil {
		p.logger.Error("failed to update ingestion status", "ingestion_id", ictx.ID, "error", err)
	}
	return nil
}

func (p *Pipeline) Process(ctx context.Context, ictx *IngestionContext) error {
	p.logger.Info("processing ingestion", "ingestion_id", ictx.ID, "from", ictx.FromAddress, "mailbox_id", ictx.TargetMailboxID)

	ingestion := &models.Ingestion{
		ID:          ictx.ID,
		FromAddress: &ictx.FromAddress,
		Status:      "processing",
	}
	if len(ictx.ToAddresses) > 0 {
		ingestion.ToAddress = &ictx.ToAddresses[0]
	}

	if err := p.db.CreateIngestion(ctx, ingestion); err != nil {
		p.logger.Error("failed to create ingestion record", "ingestion_id", ictx.ID, "error", err)
		return err
	}

	for _, step := range p.steps {
		if step.Stage != StageData {
			continue
		}
		status, _ := p.runStep(ctx, ictx, step.Name, step.Fn)
		if status == StatusFail {
			p.logger.Warn("ingestion rejected", "ingestion_id", ictx.ID, "step", step.Name)
			return p.db.UpdateIngestionStatus(ctx, ictx.ID, "rejected")
		}
		if status == StatusError {
			p.logger.Error("ingestion failed", "ingestion_id", ictx.ID, "step", step.Name)
			return p.db.UpdateIngestionStatus(ctx, ictx.ID, "failed")
		}
	}

	p.logger.Info("ingestion completed successfully", "ingestion_id", ictx.ID)
	return p.db.UpdateIngestionStatus(ctx, ictx.ID, "accepted")
}

func (p *Pipeline) runStep(ctx context.Context, ictx *IngestionContext, name string, fn Step) (StepStatus, error) {
	start := time.Now()
	status, details, stepErr := fn(ctx, p, ictx)
	duration := time.Since(start)

	detailsJSON, _ := json.Marshal(details)
	if stepErr != nil {
		p.logger.Error("pipeline step error", "ingestion_id", ictx.ID, "step", name, "status", status, "error", stepErr)
		if details == nil {
			detailsJSON, _ = json.Marshal(map[string]string{"error": stepErr.Error()})
		}
	}

	step := &models.IngestionStep{
		ID:          uuid.Must(uuid.NewV7()),
		IngestionID: ictx.ID,
		StepName:    name,
		Status:      string(status),
		Details:     detailsJSON,
		DurationMS:  int(duration.Milliseconds()),
	}
	if dbErr := p.db.CreateIngestionStep(ctx, step); dbErr != nil {
		p.logger.Error("failed to record ingestion step", "ingestion_id", ictx.ID, "step", name, "error", dbErr)
	}

	return status, stepErr
}
