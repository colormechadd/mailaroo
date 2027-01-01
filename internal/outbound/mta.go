package outbound

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/netutil"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"
)

const (
	mxLookupTimeout     = 15 * time.Second
	smtpDeliveryTimeout = 2 * time.Minute
)

type Attachment struct {
	Filename    string
	ContentType string
	Content     io.Reader
}

type InlineImage struct {
	ContentID   string
	Filename    string
	ContentType string
	Content     io.Reader
}

type Message struct {
	From            string
	FromDisplayName string
	To              []string
	Cc              []string
	Bcc             []string
	Subject         string
	TextBody        string
	HTMLBody        string
	InReplyTo       string
	References      string
	InlineImages    []InlineImage
	Attachments     []Attachment
}

type Sender interface {
	Send(from string, to []string, msg []byte) error
	SendMessage(msg Message) ([]byte, error)
	BuildMessage(msg Message) (rawBytes []byte, from string, recipients []string, err error)
}

type MTA struct {
	logger      *slog.Logger
	hostname    string
	relay       string // optional smarthost "host:port"; if set, skip MX lookup
	dkim        *DKIMSigner
	requireTLS  bool
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	lookupMX    func(ctx context.Context, domain string) ([]*net.MX, error)
}

func NewMTA(hostname string, relay string, dkim *DKIMSigner, requireTLS bool) *MTA {
	if hostname == "" {
		hostname = "localhost"
	}

	log := slog.With("service", "outbound")
	if relay != "" {
		log.Debug("Using MTA relay", "relay", relay)
	} else {
		log.Debug("Using MTA host", "host", hostname)
	}
	return &MTA{
		logger:      slog.With("service", "outbound"),
		hostname:    hostname,
		relay:       relay,
		dkim:        dkim,
		requireTLS:  requireTLS,
		dialContext: netutil.SafeDialContext,
		lookupMX:    net.DefaultResolver.LookupMX,
	}
}

func (m *MTA) BuildMessage(msg Message) (rawBytes []byte, from string, recipients []string, err error) {
	var buf bytes.Buffer
	var h mail.Header
	h.SetAddressList("From", []*mail.Address{{Name: msg.FromDisplayName, Address: msg.From}})

	toAddrs := make([]*mail.Address, len(msg.To))
	for i, a := range msg.To {
		toAddrs[i] = &mail.Address{Address: a}
	}
	h.SetAddressList("To", toAddrs)

	if len(msg.Cc) > 0 {
		ccAddrs := make([]*mail.Address, len(msg.Cc))
		for i, a := range msg.Cc {
			ccAddrs[i] = &mail.Address{Address: a}
		}
		h.SetAddressList("Cc", ccAddrs)
	}

	h.SetSubject(msg.Subject)
	h.SetDate(time.Now())
	msgIDHost := m.hostname
	if parts := strings.SplitN(msg.From, "@", 2); len(parts) == 2 {
		msgIDHost = parts[1]
	}
	h.Set("Message-ID", fmt.Sprintf("<%s@%s>", uuid.Must(uuid.NewV7()).String(), msgIDHost))
	h.Set("MIME-Version", "1.0")

	if msg.InReplyTo != "" {
		h.Set("In-Reply-To", msg.InReplyTo)
	}
	if msg.References != "" {
		h.Set("References", msg.References)
	}

	if len(msg.InlineImages) > 0 {
		if err := writeMessageWithInlineImages(&buf, h, msg, m.logger); err != nil {
			return nil, "", nil, err
		}
	} else {
		mw, err := mail.CreateWriter(&buf, h)
		if err != nil {
			return nil, "", nil, fmt.Errorf("failed to create mail writer: %w", err)
		}

		if msg.TextBody != "" && msg.HTMLBody != "" {
			iw, err := mw.CreateInline()
			if err != nil {
				return nil, "", nil, fmt.Errorf("failed to create inline multipart: %w", err)
			}
			var th mail.InlineHeader
			th.Set("Content-Type", "text/plain; charset=utf-8")
			tw, err := iw.CreatePart(th)
			if err != nil {
				return nil, "", nil, fmt.Errorf("failed to create text part: %w", err)
			}
			io.WriteString(tw, msg.TextBody)
			tw.Close()

			var hh mail.InlineHeader
			hh.Set("Content-Type", "text/html; charset=utf-8")
			hw, err := iw.CreatePart(hh)
			if err != nil {
				return nil, "", nil, fmt.Errorf("failed to create html part: %w", err)
			}
			io.WriteString(hw, msg.HTMLBody)
			hw.Close()
			iw.Close()
		} else if msg.HTMLBody != "" {
			var hh mail.InlineHeader
			hh.Set("Content-Type", "text/html; charset=utf-8")
			hw, err := mw.CreateSingleInline(hh)
			if err != nil {
				return nil, "", nil, fmt.Errorf("failed to create html part: %w", err)
			}
			io.WriteString(hw, msg.HTMLBody)
			hw.Close()
		} else {
			var th mail.InlineHeader
			th.Set("Content-Type", "text/plain; charset=utf-8")
			tw, err := mw.CreateSingleInline(th)
			if err != nil {
				return nil, "", nil, fmt.Errorf("failed to create text part: %w", err)
			}
			io.WriteString(tw, msg.TextBody)
			tw.Close()
		}

		for _, att := range msg.Attachments {
			var ah mail.AttachmentHeader
			ah.SetFilename(att.Filename)
			if att.ContentType != "" {
				ah.Set("Content-Type", att.ContentType)
			} else {
				ah.Set("Content-Type", "application/octet-stream")
			}
			aw, err := mw.CreateAttachment(ah)
			if err != nil {
				m.logger.Error("failed to create attachment part", "filename", att.Filename, "error", err)
				continue
			}
			io.Copy(aw, att.Content)
			aw.Close()
		}

		mw.Close()
	}

	raw := buf.Bytes()

	if m.dkim != nil {
		domain := ""
		if parts := strings.SplitN(msg.From, "@", 2); len(parts) == 2 {
			domain = parts[1]
		}
		if domain != "" {
			signed, err := m.dkim.Sign(domain, raw)
			if err != nil {
				m.logger.Warn("dkim signing failed, sending unsigned", "domain", domain, "error", err)
			} else {
				raw = signed
			}
		}
	}

	allRecipients := append([]string{}, msg.To...)
	allRecipients = append(allRecipients, msg.Cc...)
	allRecipients = append(allRecipients, msg.Bcc...)

	return raw, msg.From, allRecipients, nil
}

// writeMessageWithInlineImages builds an RFC 2387 MIME structure:
//
//	multipart/mixed
//	├── multipart/related
//	│   ├── multipart/alternative (text/plain + text/html) or single text part
//	│   └── inline images (Content-Disposition: inline, Content-ID: <...>)
//	└── regular attachments (Content-Disposition: attachment)
func writeMessageWithInlineImages(buf *bytes.Buffer, h mail.Header, msg Message, logger *slog.Logger) error {
	topHeader := h.Copy()
	topHeader.Set("Content-Type", "multipart/mixed")

	mixedWriter, err := message.CreateWriter(buf, topHeader.Header)
	if err != nil {
		return fmt.Errorf("failed to create mixed writer: %w", err)
	}

	var relHeader message.Header
	relHeader.SetContentType("multipart/related", map[string]string{"type": "multipart/alternative"})
	relWriter, err := mixedWriter.CreatePart(relHeader)
	if err != nil {
		return fmt.Errorf("failed to create related writer: %w", err)
	}

	if msg.TextBody != "" && msg.HTMLBody != "" {
		var altHeader message.Header
		altHeader.Set("Content-Type", "multipart/alternative")
		altWriter, err := relWriter.CreatePart(altHeader)
		if err != nil {
			return fmt.Errorf("failed to create alternative writer: %w", err)
		}

		if err := writeTextPart(altWriter, "text/plain; charset=utf-8", msg.TextBody); err != nil {
			return err
		}
		if err := writeTextPart(altWriter, "text/html; charset=utf-8", msg.HTMLBody); err != nil {
			return err
		}
		if err := altWriter.Close(); err != nil {
			return err
		}
	} else if msg.HTMLBody != "" {
		if err := writeTextPart(relWriter, "text/html; charset=utf-8", msg.HTMLBody); err != nil {
			return err
		}
	} else {
		if err := writeTextPart(relWriter, "text/plain; charset=utf-8", msg.TextBody); err != nil {
			return err
		}
	}

	for _, img := range msg.InlineImages {
		var ih message.Header
		ct := img.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		if img.Filename != "" {
			ih.SetContentType(ct, map[string]string{"name": img.Filename})
			ih.SetContentDisposition("inline", map[string]string{"filename": img.Filename})
		} else {
			ih.Set("Content-Type", ct)
			ih.Set("Content-Disposition", "inline")
		}
		ih.Set("Content-Transfer-Encoding", "base64")
		cid := strings.Trim(strings.TrimSpace(img.ContentID), "<>")
		if cid != "" {
			ih.Set("Content-ID", "<"+cid+">")
		}
		iw, err := relWriter.CreatePart(ih)
		if err != nil {
			logger.Error("failed to create inline image part", "filename", img.Filename, "error", err)
			continue
		}
		_, _ = io.Copy(iw, img.Content)
		iw.Close()
	}

	if err := relWriter.Close(); err != nil {
		return err
	}

	for _, att := range msg.Attachments {
		var ah message.Header
		ct := att.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		ah.Set("Content-Type", ct)
		ah.SetContentDisposition("attachment", map[string]string{"filename": att.Filename})
		ah.Set("Content-Transfer-Encoding", "base64")
		aw, err := mixedWriter.CreatePart(ah)
		if err != nil {
			logger.Error("failed to create attachment part", "filename", att.Filename, "error", err)
			continue
		}
		_, _ = io.Copy(aw, att.Content)
		aw.Close()
	}

	return mixedWriter.Close()
}

func writeTextPart(w *message.Writer, contentType, body string) error {
	var th message.Header
	th.Set("Content-Type", contentType)
	th.Set("Content-Disposition", "inline")
	th.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := w.CreatePart(th)
	if err != nil {
		return fmt.Errorf("failed to create %s part: %w", contentType, err)
	}
	if _, err := io.WriteString(pw, body); err != nil {
		pw.Close()
		return err
	}
	return pw.Close()
}

func (m *MTA) SendMessage(msg Message) ([]byte, error) {
	raw, from, recipients, err := m.BuildMessage(msg)
	if err != nil {
		return nil, err
	}
	if err := m.Send(from, recipients, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Send delivers a message and discards the server response text.
func (m *MTA) Send(from string, to []string, msg []byte) error {
	_, err := m.SendWithResponse(from, to, msg)
	return err
}

// SendWithResponse delivers a message and returns the SMTP server's response text (e.g. "250 OK").
func (m *MTA) SendWithResponse(from string, to []string, msg []byte) (string, error) {
	return m.SendWithResponseContext(context.Background(), from, to, msg)
}

// SendWithResponseContext delivers a message honoring ctx cancellation and deadlines.
func (m *MTA) SendWithResponseContext(ctx context.Context, from string, to []string, msg []byte) (string, error) {
	if m.relay != "" {
		m.logger.Debug("delivering via relay", "relay", m.relay)
		return m.deliverToRelay(ctx, m.relay, from, to, msg)
	}

	domains := make(map[string][]string)
	for _, rcpt := range to {
		parts := strings.Split(rcpt, "@")
		if len(parts) != 2 {
			m.logger.Warn("invalid recipient address", "address", rcpt)
			continue
		}
		domain := parts[1]
		domains[domain] = append(domains[domain], rcpt)
	}

	var (
		lastResp string
		errs     []error
	)
	for domain, recipients := range domains {
		resp, err := m.deliverToDomain(ctx, domain, from, recipients, msg)
		if err != nil {
			m.logger.Error("failed to deliver email", "domain", domain, "error", err)
			errs = append(errs, err)
		} else {
			lastResp = resp
		}
	}

	if len(errs) > 0 {
		return "", fmt.Errorf("failed to deliver to some recipients: %v", errs)
	}
	return lastResp, nil
}

func deliveryDeadline(ctx context.Context) time.Time {
	d := time.Now().Add(smtpDeliveryTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(d) {
		return ctxDeadline
	}
	return d
}

// sendDataCapture sends the DATA command and message body, returning the server's 250 response text.
// net/smtp's standard Data()/Close() path consumes the 250 response internally without exposing it,
// so we drive the DATA sequence manually via c.Text to capture it.
func sendDataCapture(c *smtp.Client, data []byte) (string, error) {
	if err := c.Text.PrintfLine("DATA"); err != nil {
		return "", err
	}
	if _, _, err := c.Text.ReadResponse(354); err != nil {
		return "", err
	}
	w := c.Text.DotWriter()
	if _, err := w.Write(data); err != nil {
		w.Close()
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	code, msg, err := c.Text.ReadResponse(250)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d %s", code, msg), nil
}

func (m *MTA) deliverToRelay(ctx context.Context, address string, from string, to []string, msg []byte) (string, error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return "", fmt.Errorf("relay connection failed: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deliveryDeadline(ctx))

	host, _, _ := net.SplitHostPort(address)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return "", fmt.Errorf("relay smtp client: %w", err)
	}
	defer c.Close()

	if err := c.Hello(m.hostname); err != nil {
		return "", err
	}

	if ok, _ := c.Extension("STARTTLS"); ok {
		config := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		if err := c.StartTLS(config); err != nil {
			if m.requireTLS {
				return "", fmt.Errorf("relay starttls failed and TLS is required: %w", err)
			}
			m.logger.Error("relay starttls failed, delivering in plaintext", "relay", address, "error", err)
		}
	} else if m.requireTLS {
		return "", fmt.Errorf("relay does not support STARTTLS and TLS is required")
	}

	if err := c.Mail(from); err != nil {
		return "", err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			m.logger.Warn("relay rejected recipient", "rcpt", rcpt, "error", err)
		}
	}
	resp, err := sendDataCapture(c, msg)
	if err != nil {
		return "", err
	}
	c.Quit()
	return resp, nil
}

func (m *MTA) deliverToDomain(ctx context.Context, domain string, from string, to []string, msg []byte) (string, error) {
	lookupMX := m.lookupMX
	if lookupMX == nil {
		lookupMX = net.DefaultResolver.LookupMX
	}
	lookupCtx, cancel := context.WithTimeout(ctx, mxLookupTimeout)
	defer cancel()

	mxs, err := lookupMX(lookupCtx, domain)
	if err != nil {
		return "", fmt.Errorf("mx lookup failed: %w", err)
	}
	if len(mxs) == 0 {
		mxs = []*net.MX{{Host: domain, Pref: 0}}
	}

	var lastErr error
	for _, mx := range mxs {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		mxHost := strings.TrimSuffix(mx.Host, ".")
		resp, err := m.deliverToMX(ctx, domain, mxHost, from, to, msg)
		if err != nil {
			lastErr = err
			continue
		}
		return resp, nil
	}

	return "", fmt.Errorf("all MX records failed, last error: %w", lastErr)
}

func (m *MTA) deliverToMX(ctx context.Context, domain, mxHost, from string, to []string, msg []byte) (string, error) {
	address := net.JoinHostPort(mxHost, "25")
	m.logger.Debug("attempting delivery", "mx", address, "domain", domain)

	dialFn := m.dialContext
	if dialFn == nil {
		dialFn = netutil.SafeDialContext
	}
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	conn, err := dialFn(dialCtx, "tcp", address)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(deliveryDeadline(ctx))

	c, err := smtp.NewClient(conn, mxHost)
	if err != nil {
		return "", err
	}
	defer c.Close()

	if err := c.Hello(m.hostname); err != nil {
		return "", err
	}

	if ok, _ := c.Extension("STARTTLS"); ok {
		config := &tls.Config{ServerName: mxHost, MinVersion: tls.VersionTLS12}
		if err := c.StartTLS(config); err != nil {
			if m.requireTLS {
				m.logger.Error("starttls failed, skipping MX", "mx", mxHost, "error", err)
				return "", err
			}
			m.logger.Error("starttls failed, delivering in plaintext", "mx", mxHost, "error", err)
		}
	} else if m.requireTLS {
		m.logger.Error("mx does not support STARTTLS, skipping", "mx", mxHost)
		return "", fmt.Errorf("MX %s does not support STARTTLS and TLS is required", mxHost)
	}

	if err := c.Mail(from); err != nil {
		return "", err
	}

	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			m.logger.Warn("recipient rejected by server", "mx", mxHost, "rcpt", rcpt, "error", err)
		}
	}

	resp, err := sendDataCapture(c, msg)
	if err != nil {
		return "", err
	}

	c.Quit()
	return resp, nil
}
