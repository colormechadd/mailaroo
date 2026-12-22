package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/classifier"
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
	if err == nil {
		t.Fatalf("expected RejectError, got nil")
	}
	var re *RejectError
	if !errors.As(err, &re) {
		t.Fatalf("expected *RejectError, got %T: %v", err, err)
	}
	if re.Code != 550 {
		t.Errorf("RejectError.Code = %d, want 550", re.Code)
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

func TestRunStageBuffered(t *testing.T) {
	ctx := context.Background()

	t.Run("buffers steps without touching DB", func(t *testing.T) {
		mockDB := new(MockDB)
		p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
		p.steps = []StepRegistration{
			{
				Name:  "step_one",
				Stage: StageConnect,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					return StatusPass, map[string]any{"ok": true}, nil
				},
			},
			{
				Name:  "step_two",
				Stage: StageConnect,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					return StatusSkipped, nil, nil
				},
			},
		}

		steps, err := p.RunStageBuffered(ctx, StageConnect, &IngestionContext{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(steps) != 2 {
			t.Fatalf("expected 2 buffered steps, got %d", len(steps))
		}
		if steps[0].StepName != "step_one" || steps[0].Status != string(StatusPass) {
			t.Errorf("unexpected step[0]: %+v", steps[0])
		}
		if steps[1].StepName != "step_two" || steps[1].Status != string(StatusSkipped) {
			t.Errorf("unexpected step[1]: %+v", steps[1])
		}
		// No DB calls should have been made
		if len(mockDB.Calls) != 0 {
			t.Errorf("expected zero DB calls, got %d: %+v", len(mockDB.Calls), mockDB.Calls)
		}
	})

	t.Run("returns default 550 RejectError on StatusFail without stepErr", func(t *testing.T) {
		mockDB := new(MockDB)
		p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
		p.steps = []StepRegistration{
			{
				Name:  "block_step",
				Stage: StageRcptTo,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					return StatusFail, map[string]any{"blocked": true}, nil
				},
			},
			{
				Name:  "should_not_run",
				Stage: StageRcptTo,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					t.Error("subsequent step should not run after StatusFail")
					return StatusPass, nil, nil
				},
			},
		}

		steps, err := p.RunStageBuffered(ctx, StageRcptTo, &IngestionContext{})
		if err == nil {
			t.Fatalf("expected error, got nil")
		}
		var re *RejectError
		if !errors.As(err, &re) {
			t.Fatalf("expected *RejectError, got %T: %v", err, err)
		}
		if re.Code != 550 {
			t.Errorf("RejectError.Code = %d, want 550", re.Code)
		}
		if len(steps) != 1 || steps[0].StepName != "block_step" || steps[0].Status != string(StatusFail) {
			t.Errorf("unexpected steps: %+v", steps)
		}
		if len(mockDB.Calls) != 0 {
			t.Errorf("expected zero DB calls, got %d", len(mockDB.Calls))
		}
	})

	t.Run("returns custom RejectError on StatusFail and 451 on StatusError", func(t *testing.T) {
		mockDB := new(MockDB)
		p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
		p.steps = []StepRegistration{
			{
				Name:  "rate_limit",
				Stage: StageConnect,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					return StatusFail, nil, &RejectError{Code: 421, Message: "too fast"}
				},
			},
			{
				Name:  "temp_err",
				Stage: StageMailFrom,
				Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
					return StatusError, nil, nil
				},
			},
		}

		_, err := p.RunStageBuffered(ctx, StageConnect, &IngestionContext{})
		var re *RejectError
		if !errors.As(err, &re) || re.Code != 421 || re.Message != "too fast" {
			t.Fatalf("expected 421 RejectError, got %v", err)
		}

		_, err = p.RunStageBuffered(ctx, StageMailFrom, &IngestionContext{})
		var re2 *RejectError
		if !errors.As(err, &re2) || re2.Code != 451 {
			t.Fatalf("expected 451 RejectError, got %v", err)
		}
	})
}

func TestProcess_PersistsPreDataStepsAndMessageID(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
	p.steps = []StepRegistration{
		{
			Name:  "data_step",
			Stage: StageData,
			Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
				return StatusPass, map[string]any{"ok": true}, nil
			},
		},
	}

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
	}).Return(nil).Times(3)

	mockDB.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "accepted").Return(nil).Once()

	ictx := &IngestionContext{
		FromAddress: "alice@example.com",
		ToAddresses: []string{"bob@example.com"},
		RawMessage:  []byte("Message-ID: <msg-123@example.com>\r\nSubject: Hi\r\n\r\nBody"),
		PreDataSteps: []models.IngestionStep{
			{StepName: "ip_block", Status: string(StatusPass), Details: json.RawMessage(`{"blocked":false}`)},
			{StepName: "from_address_block", Status: string(StatusPass), Details: json.RawMessage(`{"blocked":false}`)},
		},
	}

	if err := p.Process(ctx, ictx); err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	if ictx.ID == uuid.Nil || ictx.ID.Version() != 7 {
		t.Fatalf("expected UUIDv7 ingestion ID, got %v (v%d)", ictx.ID, ictx.ID.Version())
	}
	if recordedIngestion == nil || recordedIngestion.MessageID == nil || *recordedIngestion.MessageID != "<msg-123@example.com>" {
		t.Fatalf("expected MessageID <msg-123@example.com>, got %+v", recordedIngestion)
	}
	if len(recordedSteps) != 3 {
		t.Fatalf("expected 3 persisted steps, got %d", len(recordedSteps))
	}
	wantOrder := []string{"ip_block", "from_address_block", "data_step"}
	for i, want := range wantOrder {
		if recordedSteps[i].StepName != want {
			t.Errorf("step[%d] = %q, want %q", i, recordedSteps[i].StepName, want)
		}
		if recordedSteps[i].IngestionID != ictx.ID {
			t.Errorf("step[%d].IngestionID = %v, want %v", i, recordedSteps[i].IngestionID, ictx.ID)
		}
		if recordedSteps[i].ID.Version() != 7 {
			t.Errorf("step[%d].ID version = %d, want 7", i, recordedSteps[i].ID.Version())
		}
	}

	mockDB.AssertExpectations(t)
}

func TestProcess_StatusErrorReturnsTransientError(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, nil)
	dbBoom := errors.New("disk full")
	p.steps = []StepRegistration{
		{
			Name:  "deliver",
			Stage: StageData,
			Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
				return StatusError, nil, dbBoom
			},
		},
	}

	mockDB.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("CreateIngestionStep", mock.Anything, mock.Anything).Return(nil).Once()
	mockDB.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "failed").Return(nil).Once()

	err := p.Process(ctx, &IngestionContext{
		ID:          uuid.Must(uuid.NewV7()),
		FromAddress: "a@example.com",
		ToAddresses: []string{"b@example.com"},
	})
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var re *RejectError
	if errors.As(err, &re) {
		t.Fatalf("expected non-RejectError transient error, got *RejectError: %v", re)
	}
	if !errors.Is(err, dbBoom) {
		t.Errorf("expected wrapped error %v, got %v", dbBoom, err)
	}
	mockDB.AssertExpectations(t)
}

func TestProcess_AsyncClassifyWorkerPoolAndClose(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	mockCls := new(MockClassifier)

	p := NewPipeline(&config.Config{}, mockDB, nil, nil, nil, nil, mockCls)
	p.steps = []StepRegistration{
		{
			Name:  "deliver",
			Stage: StageData,
			Fn: func(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
				return StatusPass, nil, nil
			},
		},
	}

	const count = 8
	var mu sync.Mutex
	classifiedSteps := make(map[uuid.UUID]string)
	classifiedEmails := make(map[uuid.UUID]models.Category)

	mockDB.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Times(count)
	mockDB.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "accepted").Return(nil).Times(count)
	mockDB.On("CreateIngestionStep", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		step := args.Get(1).(*models.IngestionStep)
		if step.StepName == "classify_email" {
			mu.Lock()
			classifiedSteps[step.IngestionID] = step.Status
			mu.Unlock()
		}
	}).Return(nil).Times(count * 2) // deliver + classify_email per message

	mockCls.On("Classify", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		time.Sleep(10 * time.Millisecond)
	}).Return(classifier.Transactional, nil).Times(count)

	mockDB.On("SetEmailCategory", mock.Anything, mock.Anything, classifier.Transactional).Run(func(args mock.Arguments) {
		emailID := args.Get(1).(uuid.UUID)
		cat := args.Get(2).(models.Category)
		mu.Lock()
		classifiedEmails[emailID] = cat
		mu.Unlock()
	}).Return(nil).Times(count)

	ingestionIDs := make([]uuid.UUID, 0, count)
	emailIDs := make([]uuid.UUID, 0, count)

	var wg sync.WaitGroup
	for range count {
		ingID := uuid.Must(uuid.NewV7())
		emailID := uuid.Must(uuid.NewV7())
		ingestionIDs = append(ingestionIDs, ingID)
		emailIDs = append(emailIDs, emailID)

		wg.Add(1)
		go func(iID, eID uuid.UUID) {
			defer wg.Done()
			err := p.Process(ctx, &IngestionContext{
				ID:          iID,
				EmailID:     eID,
				FromAddress: "shop@example.com",
				ToAddresses: []string{"user@example.com"},
				RawMessage:  []byte("Subject: Order Confirmation\r\n\r\nYour order shipped."),
			})
			if err != nil {
				t.Errorf("Process failed: %v", err)
			}
		}(ingID, emailID)
	}
	wg.Wait()

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.Close(closeCtx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Verify idempotent Close and safe enqueue after Close
	if err := p.Close(closeCtx); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	p.enqueueClassify(classifyJob{ingestionID: uuid.Must(uuid.NewV7()), emailID: uuid.Must(uuid.NewV7())})

	mu.Lock()
	defer mu.Unlock()
	for i, id := range ingestionIDs {
		if status, ok := classifiedSteps[id]; !ok || status != string(StatusPass) {
			t.Errorf("ingestion %v missing classify_email pass step (got %q, ok=%v)", id, status, ok)
		}
		if cat, ok := classifiedEmails[emailIDs[i]]; !ok || cat != classifier.Transactional {
			t.Errorf("email %v missing category (got %q, ok=%v)", emailIDs[i], cat, ok)
		}
	}

	mockDB.AssertExpectations(t)
	mockCls.AssertExpectations(t)
}
