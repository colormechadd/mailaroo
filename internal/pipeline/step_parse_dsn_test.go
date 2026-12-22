package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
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
		mockDB.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:           jobID,
			FromAddress:  "sender@mailaroo.example",
			AttemptCount: 2,
		}, nil).Once()
		mockDB.On("InsertOutboundJobAttempt", mock.Anything, jobID, 3, "BOUNCED", mock.MatchedBy(func(resp *string) bool {
			return resp != nil && *resp == expectedErr
		})).Return(nil).Once()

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

func TestLookupBounceJob(t *testing.T) {
	ctx := context.Background()

	t.Run("valid job with matching domain succeeds", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.Must(uuid.NewV7())
		expectedJob := &models.OutboundJob{
			ID:          jobID,
			FromAddress: "alice@Example.COM",
		}

		mockDB.On("GetOutboundJobByID", mock.Anything, jobID).Return(expectedJob, nil).Once()

		job, err := p.LookupBounceJob(ctx, jobID, fmt.Sprintf("bounces+%s@example.com", jobID))
		require.NoError(t, err)
		assert.Equal(t, expectedJob, job)
		mockDB.AssertExpectations(t)
	})

	t.Run("domain mismatch is rejected", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.Must(uuid.NewV7())

		mockDB.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:          jobID,
			FromAddress: "alice@example.com",
		}, nil).Once()

		job, err := p.LookupBounceJob(ctx, jobID, fmt.Sprintf("bounces+%s@other.com", jobID))
		assert.Error(t, err)
		assert.Nil(t, job)
		mockDB.AssertExpectations(t)
	})

	t.Run("missing job returns error", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.Must(uuid.NewV7())

		mockDB.On("GetOutboundJobByID", mock.Anything, jobID).Return(nil, errors.New("not found")).Once()

		job, err := p.LookupBounceJob(ctx, jobID, fmt.Sprintf("bounces+%s@example.com", jobID))
		assert.Error(t, err)
		assert.Nil(t, job)
		mockDB.AssertExpectations(t)
	})
}

func TestProcessBounce(t *testing.T) {
	ctx := context.Background()

	t.Run("valid DSN marks job failed, inserts BOUNCED attempt, and persists pre-data steps", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.Must(uuid.NewV7())
		toAddr := fmt.Sprintf("bounces+%s@mailaroo.example", jobID)

		rawDSN := fmt.Sprintf(
			"Message-ID: <dsn-1@mx.remote.example>\r\n"+
				"From: MAILER-DAEMON@mx.remote.example\r\n"+
				"To: %s\r\n"+
				"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b\"\r\n\r\n"+
				"--b\r\n"+
				"Content-Type: message/delivery-status\r\n\r\n"+
				"Status: 5.1.1\r\n"+
				"Diagnostic-Code: smtp; 550 user unknown\r\n"+
				"--b--\r\n",
			toAddr,
		)

		expectedErr := "bounce: status=5.1.1 diagnostic=smtp; 550 user unknown"
		var recordedIngestion *models.Ingestion
		var recordedSteps []*models.IngestionStep

		mockDB.On("CreateIngestion", mock.Anything, mock.AnythingOfType("*models.Ingestion")).Run(func(args mock.Arguments) {
			ing := args.Get(1).(*models.Ingestion)
			cp := *ing
			recordedIngestion = &cp
		}).Return(nil).Once()

		mockDB.On("CreateIngestionStep", mock.Anything, mock.AnythingOfType("*models.IngestionStep")).Run(func(args mock.Arguments) {
			st := args.Get(1).(*models.IngestionStep)
			cp := *st
			recordedSteps = append(recordedSteps, &cp)
		}).Return(nil).Times(2)

		mockDB.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:           jobID,
			FromAddress:  "sender@mailaroo.example",
			AttemptCount: 1,
		}, nil).Once()

		mockDB.On("UpdateOutboundJobFailed", mock.Anything, jobID, expectedErr).Return(nil).Once()
		mockDB.On("InsertOutboundJobAttempt", mock.Anything, jobID, 2, "BOUNCED", mock.MatchedBy(func(resp *string) bool {
			return resp != nil && *resp == expectedErr
		})).Return(nil).Once()

		mockDB.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "accepted").Return(nil).Once()

		preSteps := []models.IngestionStep{
			{StepName: "ip_block", Status: string(StatusPass), Details: json.RawMessage(`{"blocked":false}`)},
		}

		err := p.ProcessBounce(ctx, jobID, "", toAddr, []byte(rawDSN), preSteps)
		require.NoError(t, err)

		require.NotNil(t, recordedIngestion)
		assert.Equal(t, uuid.Version(7), recordedIngestion.ID.Version())
		require.NotNil(t, recordedIngestion.MessageID)
		assert.Equal(t, "<dsn-1@mx.remote.example>", *recordedIngestion.MessageID)

		require.Len(t, recordedSteps, 2)
		assert.Equal(t, "ip_block", recordedSteps[0].StepName)
		assert.Equal(t, "parse_dsn", recordedSteps[1].StepName)
		assert.Equal(t, string(StatusPass), recordedSteps[1].Status)
		assert.Equal(t, recordedIngestion.ID, recordedSteps[0].IngestionID)
		assert.Equal(t, recordedIngestion.ID, recordedSteps[1].IngestionID)

		mockDB.AssertExpectations(t)
	})

	t.Run("non-DSN message is recorded as ignored without failing job", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, logger: slog.With("service", "pipeline")}
		jobID := uuid.Must(uuid.NewV7())
		toAddr := fmt.Sprintf("bounces+%s@mailaroo.example", jobID)

		mockDB.On("CreateIngestion", mock.Anything, mock.AnythingOfType("*models.Ingestion")).Return(nil).Once()
		mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(st *models.IngestionStep) bool {
			return st.StepName == "parse_dsn" && st.Status == string(StatusSkipped)
		})).Return(nil).Once()
		mockDB.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "ignored").Return(nil).Once()

		err := p.ProcessBounce(ctx, jobID, "spammer@evil.example", toAddr, []byte("Subject: Hi\r\n\r\nNot a DSN"), nil)
		require.NoError(t, err)

		mockDB.AssertNotCalled(t, "UpdateOutboundJobFailed", mock.Anything, mock.Anything, mock.Anything)
		mockDB.AssertNotCalled(t, "InsertOutboundJobAttempt", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		mockDB.AssertExpectations(t)
	})
}
