package templates

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func renderEmailPipeline(t *testing.T, email *models.Email, steps []models.IngestionStep) string {
	t.Helper()
	var buf bytes.Buffer
	err := EmailPipeline(email, steps).Render(context.Background(), &buf)
	require.NoError(t, err)
	return buf.String()
}

func TestEmailPipeline_Empty(t *testing.T) {
	email := &models.Email{
		ID:          uuid.Must(uuid.NewV7()),
		Subject:     "Empty Pipeline Test",
		FromAddress: "sender@example.com",
		Status:      models.StatusInbox,
	}

	html := renderEmailPipeline(t, email, nil)
	assert.Contains(t, html, "Validation Pipeline")
	assert.Contains(t, html, "No validation steps recorded for this email.")
}

func TestEmailPipeline_AllStepCustomLayouts(t *testing.T) {
	email := &models.Email{
		ID:          uuid.Must(uuid.NewV7()),
		Subject:     "Quarterly Update",
		FromAddress: "alice@example.com",
		Status:      models.StatusInbox,
	}

	steps := []models.IngestionStep{
		{
			StepName:   "ip_block",
			Status:     "pass",
			DurationMS: 2,
			Details:    json.RawMessage(`{"blocked":false}`),
		},
		{
			StepName:   "ip_rate_limit",
			Status:     "pass",
			DurationMS: 1,
		},
		{
			StepName:   "rbl",
			Status:     "fail",
			DurationMS: 45,
			Details:    json.RawMessage(`{"rbl_hits":["zen.spamhaus.org"]}`),
		},
		{
			StepName:   "from_address_block",
			Status:     "fail",
			DurationMS: 3,
			Details:    json.RawMessage(`{"blocked":true,"rule_id":"r1","address_pattern":"^spam@bad\\.com$"}`),
		},
		{
			StepName:   "validate_sender",
			Status:     "pass",
			DurationMS: 120,
			Details: json.RawMessage(`{
				"spf": {"result": "pass", "explanation": "sender IP authorized", "error": null},
				"dkim": [{"domain": "example.com", "status": "pass", "error": null}],
				"dmarc": {"policy": "reject", "used_org_domain": true, "status": "found"}
			}`),
		},
		{
			StepName:   "check_spam",
			Status:     "pass",
			DurationMS: 85,
			Details: json.RawMessage(`{
				"score": 1.25,
				"required_score": 15.0,
				"action": "no action",
				"symbols": [
					{"name": "DKIM_SIGNED", "score": -0.1, "description": "Message has a DKIM signature"},
					{"name": "HTML_IMAGE_ONLY", "score": 1.35, "description": "Mostly image HTML"}
				]
			}`),
		},
		{
			StepName:   "from_header_block",
			Status:     "pass",
			DurationMS: 2,
			Details:    json.RawMessage(`{"blocked":false,"header_from":"newsletter@example.com"}`),
		},
		{
			StepName:   "strip_tracking_pixels",
			Status:     "pass",
			DurationMS: 14,
			Details: json.RawMessage(`{
				"removed": 1,
				"pixels": [{"src": "https://track.hubspot.com/o/123", "method": "domain"}],
				"original_key": "mb/email/original.eml"
			}`),
		},
		{
			StepName:   "deliver",
			Status:     "pass",
			DurationMS: 22,
			Details: json.RawMessage(`{
				"email_id": "019e5c49-c3c3-7c8e-9109-582768c4c7fc",
				"thread_id": "019e5c49-c3c3-7c8e-9109-582768c4c7fd",
				"storage_key": "mb/019e5c49/processed.eml"
			}`),
		},
		{
			StepName:   "parse_dsn",
			Status:     "pass",
			DurationMS: 4,
			Details: json.RawMessage(`{
				"bounce_job_id": "019e5c49-0000-7000-8000-000000000001",
				"dsn_status": "5.1.1",
				"diagnostic": "smtp; 550 5.1.1 User unknown"
			}`),
		},
		{
			StepName:   "apply_filter_rules",
			Status:     "pass",
			DurationMS: 5,
			Details: json.RawMessage(`{
				"matched": true,
				"rule_id": "f1",
				"rule": "Archive Newsletters",
				"action": "archive",
				"rules": [
					{"rule_id": "f1", "rule": "Archive Newsletters", "action": "archive"},
					{"rule_id": "f2", "rule": "Mark Read", "action": "mark_read"}
				]
			}`),
		},
		{
			StepName:   "finalize",
			Status:     "pass",
			DurationMS: 3,
			Details:    json.RawMessage(`{"status":"ARCHIVED"}`),
		},
		{
			StepName:   "notify",
			Status:     "skipped",
			DurationMS: 0,
		},
		{
			StepName:   "classify_email",
			Status:     "pass",
			DurationMS: 950,
			Details:    json.RawMessage(`{"category":"newsletter"}`),
		},
		{
			StepName:   "custom_unknown_step",
			Status:     "pass",
			DurationMS: 7,
			Details:    json.RawMessage(`{"custom_metric":42,"verified":true}`),
		},
	}

	html := renderEmailPipeline(t, email, steps)

	// Summary & header
	assert.Contains(t, html, "Quarterly Update")
	assert.Contains(t, html, "alice@example.com")
	assert.Contains(t, html, "1.26s") // sum of durations = 1263ms

	// IP Block & Rate Limit
	assert.Contains(t, html, "IP Blocklist")
	assert.Contains(t, html, "Remote IP is not on the IP blocklist.")
	assert.Contains(t, html, "Connection Rate Limit")
	assert.Contains(t, html, "within connection rate limits")

	// RBL
	assert.Contains(t, html, "DNS Blocklist (RBL)")
	assert.Contains(t, html, "zen.spamhaus.org")

	// Envelope & Header Block Rules
	assert.Contains(t, html, "Envelope Sender Block Rules")
	assert.Contains(t, html, `^spam@bad\.com$`)
	assert.Contains(t, html, "Header Sender Block Rules")
	assert.Contains(t, html, "newsletter@example.com")

	// Sender Authentication (SPF / DKIM / DMARC)
	assert.Contains(t, html, "Sender Authentication")
	assert.Contains(t, html, "sender IP authorized")
	assert.Contains(t, html, "example.com")
	assert.Contains(t, html, "p=reject")
	assert.Contains(t, html, "Org domain")

	// Spam Analysis
	assert.Contains(t, html, "Spam Analysis")
	assert.Contains(t, html, "1.25")
	assert.Contains(t, html, "/ 15.00 required")
	assert.Contains(t, html, "DKIM_SIGNED")
	assert.Contains(t, html, "+1.35")
	assert.Contains(t, html, "-0.10")

	// Tracking Pixels
	assert.Contains(t, html, "Tracking Pixel Protection")
	assert.Contains(t, html, "1 stripped")
	assert.Contains(t, html, "Tracker Domain")
	assert.Contains(t, html, "https://track.hubspot.com/o/123")
	assert.Contains(t, html, "mb/email/original.eml")

	// Deliver
	assert.Contains(t, html, "Message Storage &amp; Threading")
	assert.Contains(t, html, "019e5c49-c3c3-7c8e-9109-582768c4c7fc")
	assert.Contains(t, html, "mb/019e5c49/processed.eml")

	// DSN
	assert.Contains(t, html, "Bounce / DSN Detection")
	assert.Contains(t, html, "5.1.1")
	assert.Contains(t, html, "550 5.1.1 User unknown")

	// Filter Rules
	assert.Contains(t, html, "Mailbox Filter Rules")
	assert.Contains(t, html, "Archive Newsletters")
	assert.Contains(t, html, "Mark Read")
	assert.Contains(t, html, "Mark as Read")

	// Finalize
	assert.Contains(t, html, "Final Disposition")
	assert.Contains(t, html, "Archived")

	// Notify
	assert.Contains(t, html, "Real-Time Notification")

	// Classify
	assert.Contains(t, html, "AI Categorization")
	assert.Contains(t, html, "Newsletter")

	// Fallback custom step
	assert.Contains(t, html, "Custom Unknown Step")
	assert.Contains(t, html, "Custom Metric")
	assert.Contains(t, html, "42")
	assert.Contains(t, html, "Yes")
}

func TestEmailPipeline_HandlesMalformedAndNullDetails(t *testing.T) {
	email := &models.Email{
		ID:          uuid.Must(uuid.NewV7()),
		Subject:     "Edge Case",
		FromAddress: "test@example.com",
		Status:      models.StatusQuarantined,
	}

	steps := []models.IngestionStep{
		{StepName: "validate_sender", Status: "error", Details: json.RawMessage(`{"error":"dns timeout"}`)},
		{StepName: "check_spam", Status: "neutral", Details: json.RawMessage(`{"error":"connection refused"}`)},
		{StepName: "strip_tracking_pixels", Status: "neutral", Details: json.RawMessage(`{"detected":2,"note":"message could not be rebuilt"}`)},
		{StepName: "deliver", Status: "pass", Details: json.RawMessage(`not-valid-json`)},
		{StepName: "finalize", Status: "pass", Details: json.RawMessage(`null`)},
	}

	html := renderEmailPipeline(t, email, steps)
	assert.Contains(t, html, "dns timeout")
	assert.Contains(t, html, "Rspamd unavailable (failed open): connection refused")
	assert.Contains(t, html, "2 tracking pixel(s) detected:")
	assert.Contains(t, html, "Final status applied.")
}

func TestEmailPipeline_ClassifyStates(t *testing.T) {
	email := &models.Email{
		ID:          uuid.Must(uuid.NewV7()),
		Subject:     "Classify States",
		FromAddress: "test@example.com",
		Status:      models.StatusInbox,
	}

	t.Run("neutral with raw response shows uncategorized not skipped", func(t *testing.T) {
		steps := []models.IngestionStep{
			{
				StepName:   "classify_email",
				Status:     "neutral",
				DurationMS: 420,
				Details:    json.RawMessage(`{"category":"","raw_response":"none"}`),
			},
		}
		html := renderEmailPipeline(t, email, steps)
		assert.Contains(t, html, "No category assigned")
		assert.Contains(t, html, "Model response:")
		assert.Contains(t, html, "none")
		assert.Contains(t, html, "Neutral")
		assert.NotContains(t, html, "Skipped — AI classifier")
	})

	t.Run("neutral with empty response reason", func(t *testing.T) {
		steps := []models.IngestionStep{
			{
				StepName:   "classify_email",
				Status:     "neutral",
				DurationMS: 310,
				Details:    json.RawMessage(`{"category":"","reason":"empty_response"}`),
			},
		}
		html := renderEmailPipeline(t, email, steps)
		assert.Contains(t, html, "No category assigned")
		assert.Contains(t, html, "Model returned an empty response.")
		assert.NotContains(t, html, "Skipped — AI classifier")
	})

	t.Run("neutral with classifier provider error shows warning banner", func(t *testing.T) {
		steps := []models.IngestionStep{
			{
				StepName:   "classify_email",
				Status:     "neutral",
				DurationMS: 500,
				Details:    json.RawMessage(`{"error":"classifier: api error (status 429)"}`),
			},
		}
		html := renderEmailPipeline(t, email, steps)
		assert.Contains(t, html, "AI classifier failed (no category assigned): classifier: api error (status 429)")
		assert.NotContains(t, html, "Skipped — AI classifier")
	})

	t.Run("skipped when disabled", func(t *testing.T) {
		steps := []models.IngestionStep{
			{
				StepName: "classify_email",
				Status:   "skipped",
			},
		}
		html := renderEmailPipeline(t, email, steps)
		assert.Contains(t, html, "Skipped — AI classifier is disabled.")
	})

	t.Run("pass with confidence shows percentage", func(t *testing.T) {
		steps := []models.IngestionStep{
			{
				StepName:   "classify_email",
				Status:     "pass",
				DurationMS: 85,
				Details:    json.RawMessage(`{"category":"transactional","confidence":0.91,"probabilities":{"transactional":0.94}}`),
			},
		}
		html := renderEmailPipeline(t, email, steps)
		assert.Contains(t, html, "Transactional")
		assert.Contains(t, html, "91% confidence")
	})
}
