package pipeline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

// ParseDSN detects inbound Delivery Status Notifications addressed to a tagged
// bounce address (bounces+<job-id>@domain) and marks the corresponding outbound
// job as FAILED. Non-bounce messages are passed through unchanged.
func ParseDSN(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	if len(ictx.ToAddresses) == 0 {
		return StatusSkipped, nil, nil
	}
	jobID, ok := ExtractBounceJobID(ictx.ToAddresses[0])
	if !ok {
		return StatusSkipped, nil, nil
	}

	dsnStatus, diagnostic, found := parseDSNMessage(ictx.RawMessage)
	if !found || dsnStatus == "" {
		return StatusSkipped, nil, nil
	}

	lastError := fmt.Sprintf("bounce: status=%s diagnostic=%s", dsnStatus, diagnostic)

	if err := p.db.UpdateOutboundJobFailed(ctx, jobID, lastError); err != nil {
		if p.logger != nil {
			p.logger.Error("failed to update outbound job via bounce DSN", "job_id", jobID, "error", err)
		}
	}

	if job, err := p.db.GetOutboundJobByID(ctx, jobID); err == nil && job != nil {
		if err := p.db.InsertOutboundJobAttempt(ctx, jobID, job.AttemptCount+1, "BOUNCED", &lastError); err != nil {
			if p.logger != nil {
				p.logger.Error("failed to record bounced outbound job attempt", "job_id", jobID, "error", err)
			}
		}
	}

	return StatusPass, map[string]any{
		"bounce_job_id": jobID.String(),
		"dsn_status":    dsnStatus,
		"diagnostic":    diagnostic,
	}, nil
}

// ExtractBounceJobID parses a bounce address of the form bounces+<uuid>@domain
// and returns the embedded job UUID.
func ExtractBounceJobID(address string) (uuid.UUID, bool) {
	local, _, found := strings.Cut(address, "@")
	if !found || !strings.HasPrefix(strings.ToLower(local), "bounces+") {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(local[len("bounces+"):])
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// LookupBounceJob verifies that jobID exists and that rcptAddress belongs to
// the same domain as the outbound job's sender address.
func (p *Pipeline) LookupBounceJob(ctx context.Context, jobID uuid.UUID, rcptAddress string) (*models.OutboundJob, error) {
	job, err := p.db.GetOutboundJobByID(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, fmt.Errorf("outbound job %s not found", jobID)
	}
	rcptDomain := extractDomain(rcptAddress)
	jobDomain := extractDomain(job.FromAddress)
	if rcptDomain == "" || !strings.EqualFold(rcptDomain, jobDomain) {
		return nil, fmt.Errorf("bounce recipient domain %q does not match outbound job domain %q", rcptDomain, jobDomain)
	}
	return job, nil
}

// ProcessBounce records an inbound bounce ingestion and updates the matching
// outbound job when the raw message contains a valid RFC 3464 DSN. Non-DSN
// messages sent to bounce addresses are recorded as ignored without delivering
// to any mailbox.
func (p *Pipeline) ProcessBounce(ctx context.Context, jobID uuid.UUID, fromAddr, toAddr string, raw []byte, preDataSteps []models.IngestionStep) error {
	ingestionID := uuid.Must(uuid.NewV7())
	msgID := extractMessageID(raw)

	ingestion := &models.Ingestion{
		ID:          ingestionID,
		FromAddress: &fromAddr,
		ToAddress:   &toAddr,
		Status:      "processing",
	}
	if msgID != "" {
		ingestion.MessageID = &msgID
	}

	if err := p.db.CreateIngestion(ctx, ingestion); err != nil {
		if p.logger != nil {
			p.logger.Error("failed to create bounce ingestion record", "ingestion_id", ingestionID, "job_id", jobID, "error", err)
		}
		return err
	}

	p.persistPreDataSteps(ctx, ingestionID, preDataSteps)

	start := time.Now()
	dsnStatus, diagnostic, found := parseDSNMessage(raw)
	if !found || dsnStatus == "" {
		detailsJSON, _ := json.Marshal(map[string]any{
			"bounce_job_id": jobID.String(),
			"reason":        "not a valid DSN",
		})
		if err := p.db.CreateIngestionStep(ctx, &models.IngestionStep{
			ID:          uuid.Must(uuid.NewV7()),
			IngestionID: ingestionID,
			StepName:    "parse_dsn",
			Status:      string(StatusSkipped),
			Details:     detailsJSON,
			DurationMS:  int(time.Since(start).Milliseconds()),
		}); err != nil && p.logger != nil {
			p.logger.Error("failed to record parse_dsn step", "ingestion_id", ingestionID, "error", err)
		}
		return p.db.UpdateIngestionStatus(ctx, ingestionID, "ignored")
	}

	lastError := fmt.Sprintf("bounce: status=%s diagnostic=%s", dsnStatus, diagnostic)

	attemptNumber := 1
	if job, err := p.db.GetOutboundJobByID(ctx, jobID); err != nil {
		if p.logger != nil {
			p.logger.Error("failed to fetch outbound job for bounce DSN", "job_id", jobID, "error", err)
		}
	} else if job != nil {
		attemptNumber = job.AttemptCount + 1
	}

	if err := p.db.UpdateOutboundJobFailed(ctx, jobID, lastError); err != nil {
		if p.logger != nil {
			p.logger.Error("failed to update outbound job via bounce DSN", "job_id", jobID, "error", err)
		}
		detailsJSON, _ := json.Marshal(map[string]any{"error": err.Error()})
		_ = p.db.CreateIngestionStep(ctx, &models.IngestionStep{
			ID:          uuid.Must(uuid.NewV7()),
			IngestionID: ingestionID,
			StepName:    "parse_dsn",
			Status:      string(StatusError),
			Details:     detailsJSON,
			DurationMS:  int(time.Since(start).Milliseconds()),
		})
		_ = p.db.UpdateIngestionStatus(ctx, ingestionID, "failed")
		return err
	}

	if err := p.db.InsertOutboundJobAttempt(ctx, jobID, attemptNumber, "BOUNCED", &lastError); err != nil {
		if p.logger != nil {
			p.logger.Error("failed to record bounced outbound job attempt", "job_id", jobID, "error", err)
		}
	}

	detailsJSON, _ := json.Marshal(map[string]any{
		"bounce_job_id": jobID.String(),
		"dsn_status":    dsnStatus,
		"diagnostic":    diagnostic,
	})
	if err := p.db.CreateIngestionStep(ctx, &models.IngestionStep{
		ID:          uuid.Must(uuid.NewV7()),
		IngestionID: ingestionID,
		StepName:    "parse_dsn",
		Status:      string(StatusPass),
		Details:     detailsJSON,
		DurationMS:  int(time.Since(start).Milliseconds()),
	}); err != nil && p.logger != nil {
		p.logger.Error("failed to record parse_dsn step", "ingestion_id", ingestionID, "error", err)
	}

	return p.db.UpdateIngestionStatus(ctx, ingestionID, "accepted")
}

// parseDSNMessage walks a multipart/report message and extracts the Status and
// Diagnostic-Code fields from the message/delivery-status part (RFC 3464).
// Returns ok=true only when a valid multipart/report contains a
// message/delivery-status part with a non-empty Status field.
func parseDSNMessage(raw []byte) (status, diagnostic string, ok bool) {
	br := bufio.NewReader(bytes.NewReader(raw))
	tp := textproto.NewReader(br)

	headers, err := tp.ReadMIMEHeader()
	if err != nil {
		return "", "", false
	}

	mediaType, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "multipart/report") {
		return "", "", false
	}
	boundary := params["boundary"]
	if boundary == "" {
		return "", "", false
	}

	mr := multipart.NewReader(br, boundary)
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		partMediaType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if !strings.EqualFold(partMediaType, "message/delivery-status") {
			continue
		}
		body, _ := io.ReadAll(part)
		status, diagnostic = parseDSNFields(string(body))
		return status, diagnostic, status != ""
	}
	return "", "", false
}

// parseDSNFields extracts Status and Diagnostic-Code from a delivery-status body,
// handling RFC 3464 folded multi-line Diagnostic-Code continuation lines.
func parseDSNFields(body string) (status, diagnostic string) {
	inDiagnostic := false
	for rawLine := range strings.SplitSeq(body, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if inDiagnostic && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			cont := strings.TrimSpace(line)
			if cont != "" {
				if diagnostic == "" {
					diagnostic = cont
				} else {
					diagnostic += " " + cont
				}
			}
			continue
		}
		inDiagnostic = false

		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "status:") {
			status = strings.TrimSpace(trimmed[7:])
		} else if strings.HasPrefix(lower, "diagnostic-code:") {
			diagnostic = strings.TrimSpace(trimmed[16:])
			inDiagnostic = true
		}
	}
	return status, diagnostic
}
