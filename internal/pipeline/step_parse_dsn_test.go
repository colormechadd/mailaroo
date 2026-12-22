package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestParseDSN(t *testing.T) {
	ctx := context.Background()

	t.Run("valid DSN with folded Diagnostic-Code marks outbound job failed", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.New()

		rawDSN := fmt.Sprintf(
			"From: MAILER-DAEMON@mx.remote.example\r\n"+
				"To: bounces+%s@mailaroo.example\r\n"+
				"Subject: Undelivered Mail Returned to Sender\r\n"+
				"MIME-Version: 1.0\r\n"+
				"Content-Type: multipart/report; report-type=delivery-status; boundary=\"dsn-bound\"\r\n\r\n"+
				"--dsn-bound\r\n"+
				"Content-Type: text/plain\r\n\r\n"+
				"Your message could not be delivered.\r\n"+
				"--dsn-bound\r\n"+
				"Content-Type: message/delivery-status\r\n\r\n"+
				"Reporting-MTA: dns; mx.remote.example\r\n\r\n"+
				"Final-Recipient: rfc822; missing@remote.example\r\n"+
				"Action: failed\r\n"+
				"Status: 5.1.1\r\n"+
				"Diagnostic-Code: smtp; 550 5.1.1 The email account that you tried to reach\r\n"+
				" does not exist. Please try double-checking\r\n"+
				"\tthe recipient's email address.\r\n"+
				"Last-Attempt-Date: Tue, 22 Dec 2026 10:00:00 +0000\r\n"+
				"--dsn-bound--\r\n",
			jobID.String(),
		)

		expectedDiagnostic := "smtp; 550 5.1.1 The email account that you tried to reach does not exist. Please try double-checking the recipient's email address."
		expectedErr := "bounce: status=5.1.1 diagnostic=" + expectedDiagnostic

		mockDB.On("UpdateOutboundJobFailed", mock.Anything, jobID, expectedErr).Return(nil).Once()

		ictx := &IngestionContext{
			ToAddresses: []string{fmt.Sprintf("bounces+%s@mailaroo.example", jobID.String())},
			RawMessage:  []byte(rawDSN),
		}

		status, details, err := ParseDSN(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)

		d := details.(map[string]any)
		assert.Equal(t, jobID.String(), d["bounce_job_id"])
		assert.Equal(t, "5.1.1", d["dsn_status"])
		assert.Equal(t, expectedDiagnostic, d["diagnostic"])
		mockDB.AssertExpectations(t)
	})

	t.Run("non-bounce recipient skips", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		ictx := &IngestionContext{
			ToAddresses: []string{"user@mailaroo.example"},
			RawMessage:  []byte("Subject: Hello\r\n\r\nNormal email"),
		}

		status, _, err := ParseDSN(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "UpdateOutboundJobFailed", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("non-DSN plain text email sent to bounce address skips without failing job", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.New()

		ictx := &IngestionContext{
			ToAddresses: []string{fmt.Sprintf("bounces+%s@mailaroo.example", jobID.String())},
			RawMessage:  []byte("From: attacker@evil.example\r\nContent-Type: text/plain\r\n\r\nFake bounce"),
		}

		status, _, err := ParseDSN(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "UpdateOutboundJobFailed", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("multipart/report missing status field skips without failing job", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.New()

		raw := "Content-Type: multipart/report; boundary=\"b\"\r\n\r\n" +
			"--b\r\nContent-Type: message/delivery-status\r\n\r\n" +
			"Reporting-MTA: dns; mx.example\r\n" +
			"--b--\r\n"

		ictx := &IngestionContext{
			ToAddresses: []string{fmt.Sprintf("bounces+%s@mailaroo.example", jobID.String())},
			RawMessage:  []byte(raw),
		}

		status, _, err := ParseDSN(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "UpdateOutboundJobFailed", mock.Anything, mock.Anything, mock.Anything)
	})
}
