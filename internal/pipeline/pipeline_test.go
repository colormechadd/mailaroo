package pipeline

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
)

func TestProcess_Success(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	mockStorage := new(MockStorage)
	mockHub := new(MockHub)
	cfg := &config.Config{}
	cfg.Compression = "none"

	mailSvc := mail.NewService(mockDB, mockStorage, "none", nil)
	p := NewPipeline(cfg, mockDB, mockStorage, mockHub, mailSvc, nil, nil)

	// Override steps for controlled test
	p.steps = []StepRegistration{
		{Name: "deliver", Stage: StageData, Fn: Deliver},
		{Name: "finalize", Stage: StageData, Fn: Finalize},
		{Name: "notify", Stage: StageData, Fn: Notify},
	}

	mailboxID := uuid.New()
	ictx := &IngestionContext{
		ID:               uuid.New(),
		RemoteIP:         net.ParseIP("127.0.0.1"),
		FromAddress:      "sender@test.com",
		ToAddresses:      []string{"rcpt@test.com"},
		RawMessage:       []byte("Subject: Test\nIn-Reply-To: <parent@test.com>\n\nHello"),
		TargetMailboxID:  mailboxID,
		AddressMappingID: uuid.New(),
	}

	userID := uuid.New()
	mockDB.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
	mockStorage.On("Save", mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("FindThreadIDByMessageIDs", mock.Anything, mock.Anything, mock.Anything).Return(uuid.Nil, nil).Once()
	mockDB.On("CreateThread", mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("CreateEmail", mock.Anything, mock.MatchedBy(func(e *models.Email) bool {
		return e.Status == models.StatusQuarantined && e.Direction == models.DirectionInbound
	})).Return(nil).Once()
	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		return s.StepName == "deliver" && s.Status == "pass"
	})).Return(nil).Once()

	mockDB.On("SetEmailFields", mock.Anything, mock.Anything, false, false, models.StatusInbox).Return(nil).Once()
	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		return s.StepName == "finalize" && s.Status == "pass"
	})).Return(nil).Once()

	mockDB.On("GetMailboxUserIDs", mock.Anything, mailboxID).Return([]uuid.UUID{userID}, nil).Once()
	mockHub.On("Broadcast", mock.Anything).Return().Once()
	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		return s.StepName == "notify"
	})).Return(nil).Once()

	mockDB.On("UpdateIngestionStatus", mock.Anything, ictx.ID, "accepted").Return(nil).Once()

	err := p.Process(ctx, ictx)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	mockDB.AssertExpectations(t)
	mockStorage.AssertExpectations(t)
	mockHub.AssertExpectations(t)
}

func TestProcess_FailureLeavesQuarantined(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	mockStorage := new(MockStorage)
	mockHub := new(MockHub)
	cfg := &config.Config{}
	cfg.Compression = "none"

	mailSvc := mail.NewService(mockDB, mockStorage, "none", nil)
	p := NewPipeline(cfg, mockDB, mockStorage, mockHub, mailSvc, nil, nil)

	failStep := func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
		return StatusFail, nil, errors.New("validation failed")
	}

	p.steps = []StepRegistration{
		{Name: "deliver", Stage: StageData, Fn: Deliver},
		{Name: "fail", Stage: StageData, Fn: failStep},
		{Name: "finalize", Stage: StageData, Fn: Finalize},
	}

	ictx := &IngestionContext{
		ID:               uuid.New(),
		RemoteIP:         net.ParseIP("127.0.0.1"),
		FromAddress:      "sender@test.com",
		ToAddresses:      []string{"rcpt@test.com"},
		RawMessage:       []byte("Subject: Test\nIn-Reply-To: <parent@test.com>\n\nHello"),
		TargetMailboxID:  uuid.New(),
		AddressMappingID: uuid.New(),
	}

	mockDB.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
	mockStorage.On("Save", mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("FindThreadIDByMessageIDs", mock.Anything, mock.Anything, mock.Anything).Return(uuid.Nil, nil).Once()
	mockDB.On("CreateThread", mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("CreateEmail", mock.Anything, mock.MatchedBy(func(e *models.Email) bool {
		return e.Status == models.StatusQuarantined && e.Direction == models.DirectionInbound
	})).Return(nil).Once()
	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		return s.StepName == "deliver"
	})).Return(nil).Once()

	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		return s.StepName == "fail"
	})).Return(nil).Once()

	mockDB.On("UpdateIngestionStatus", mock.Anything, ictx.ID, "rejected").Return(nil).Once()

	// UpdateEmailQuarantineStatus should NOT be called
	// We don't need to explicitly mock it if we use AssertExpectations

	err := p.Process(ctx, ictx)
	if err != nil {
		t.Logf("Process returned expected error/rejection: %v", err)
	}

	mockDB.AssertExpectations(t)
	// Verify UpdateEmailQuarantineStatus was NOT called
	for _, call := range mockDB.Calls {
		if call.Method == "UpdateEmailQuarantineStatus" {
			t.Errorf("UpdateEmailQuarantineStatus was called but should not have been")
		}
	}
}

func TestNewPipeline_StageDataOrder(t *testing.T) {
	p := NewPipeline(&config.Config{}, nil, nil, nil, nil, nil, nil)
	var dataSteps []string
	for _, s := range p.steps {
		if s.Stage == StageData {
			dataSteps = append(dataSteps, s.Name)
		}
	}

	expected := []string{
		"validate_sender",
		"check_spam",
		"from_header_block",
		"strip_tracking_pixels",
		"deliver",
		"parse_dsn",
		"classify_email",
		"apply_filter_rules",
		"finalize",
		"notify",
	}

	if len(dataSteps) != len(expected) {
		t.Fatalf("expected %d StageData steps, got %d: %v", len(expected), len(dataSteps), dataSteps)
	}
	for i := range expected {
		if dataSteps[i] != expected[i] {
			t.Errorf("StageData step[%d] = %q, want %q (all: %v)", i, dataSteps[i], expected[i], dataSteps)
		}
	}
}

func TestIngestionContext_GetParsedMessage(t *testing.T) {
	t.Run("caches result and extracts RFC 5322 headers, plain text, and attachment", func(t *testing.T) {
		raw := "From: Alice <alice@example.com>\r\n" +
			"To: Bob <bob@example.com>\r\n" +
			"Subject: Quarterly Report\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
			"--b1\r\n" +
			"Content-Type: text/html; charset=utf-8\r\n\r\n" +
			"<p>HTML body</p>\r\n" +
			"--b1\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
			"Plain text body\r\n" +
			"--b1\r\n" +
			"Content-Type: application/pdf; name=\"report.pdf\"\r\n" +
			"Content-Disposition: attachment; filename=\"report.pdf\"\r\n\r\n" +
			"%PDF-1.4\r\n" +
			"--b1--\r\n"

		ictx := &IngestionContext{
			FromAddress: "envelope@sender.com",
			ToAddresses: []string{"envelope@rcpt.com"},
			RawMessage:  []byte(raw),
		}

		msg1 := ictx.GetParsedMessage()
		msg2 := ictx.GetParsedMessage()
		if msg1 != msg2 {
			t.Fatalf("expected GetParsedMessage to return cached pointer")
		}
		if msg1.From != `"Alice" <alice@example.com>` {
			t.Errorf("From = %q, want %q", msg1.From, `"Alice" <alice@example.com>`)
		}
		if msg1.To != `"Bob" <bob@example.com>` {
			t.Errorf("To = %q, want %q", msg1.To, `"Bob" <bob@example.com>`)
		}
		if msg1.Subject != "Quarterly Report" {
			t.Errorf("Subject = %q, want %q", msg1.Subject, "Quarterly Report")
		}
		if msg1.Body != "Plain text body" {
			t.Errorf("Body = %q, want %q", msg1.Body, "Plain text body")
		}
		if !msg1.HasAttachment {
			t.Errorf("HasAttachment = false, want true")
		}
	})

	t.Run("strips HTML tags when only text/html is present", func(t *testing.T) {
		raw := "From: sender@example.com\r\n" +
			"Subject: HTML only\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: text/html; charset=utf-8\r\n\r\n" +
			"<html><body><h1>Hello</h1><p>Click <a href=\"https://ex.com\">here</a></p></body></html>"

		ictx := &IngestionContext{
			FromAddress: "env@example.com",
			ToAddresses: []string{"rcpt@example.com"},
			RawMessage:  []byte(raw),
		}

		msg := ictx.GetParsedMessage()
		if msg.From != "sender@example.com" {
			t.Errorf("From = %q, want %q", msg.From, "sender@example.com")
		}
		if msg.To != "rcpt@example.com" {
			t.Errorf("To = %q, want fallback %q", msg.To, "rcpt@example.com")
		}
		if msg.Body != "HelloClick here" {
			t.Errorf("Body = %q, want stripped text without HTML tags", msg.Body)
		}
	})

	t.Run("falls back to envelope addresses when headers are missing", func(t *testing.T) {
		ictx := &IngestionContext{
			FromAddress: "env-from@example.com",
			ToAddresses: []string{"env-to@example.com"},
			RawMessage:  []byte("Subject: No From or To\r\n\r\nhello"),
		}

		msg := ictx.GetParsedMessage()
		if msg.From != "env-from@example.com" {
			t.Errorf("From = %q, want %q", msg.From, "env-from@example.com")
		}
		if msg.To != "env-to@example.com" {
			t.Errorf("To = %q, want %q", msg.To, "env-to@example.com")
		}
	})
}

func TestRunStep_UsesUUIDv7(t *testing.T) {
	mockDB := new(MockDB)
	p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
	ictx := &IngestionContext{ID: uuid.Must(uuid.NewV7())}

	var recordedID uuid.UUID
	mockDB.On("CreateIngestionStep", mock.Anything, mock.MatchedBy(func(s *models.IngestionStep) bool {
		recordedID = s.ID
		return s.StepName == "noop" && s.Status == string(StatusPass)
	})).Return(nil).Once()

	status, err := p.runStep(context.Background(), ictx, "noop", func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
		return StatusPass, nil, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != StatusPass {
		t.Fatalf("status = %q, want %q", status, StatusPass)
	}
	if recordedID.Version() != 7 {
		t.Errorf("step ID version = %d, want 7 (UUIDv7)", recordedID.Version())
	}
	mockDB.AssertExpectations(t)
}
