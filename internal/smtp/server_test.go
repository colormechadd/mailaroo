package smtp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/pipeline"
	"github.com/colormechadd/mailaroo/pkg/models"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockPipelineDB struct {
	mock.Mock
}

func (m *mockPipelineDB) CreateIngestion(ctx context.Context, ingestion *models.Ingestion) error {
	return m.Called(ctx, ingestion).Error(0)
}
func (m *mockPipelineDB) CreateIngestionStep(ctx context.Context, step *models.IngestionStep) error {
	return m.Called(ctx, step).Error(0)
}
func (m *mockPipelineDB) UpdateIngestionStatus(ctx context.Context, id uuid.UUID, status string) error {
	return m.Called(ctx, id, status).Error(0)
}
func (m *mockPipelineDB) IsBlockedByMailboxRules(ctx context.Context, mailboxID uuid.UUID, fromAddress string) (*models.MailboxBlockRule, error) {
	args := m.Called(ctx, mailboxID, fromAddress)
	v := args.Get(0)
	if v == nil {
		return nil, args.Error(1)
	}
	return v.(*models.MailboxBlockRule), args.Error(1)
}
func (m *mockPipelineDB) CreateEmail(ctx context.Context, email *models.Email) error {
	return m.Called(ctx, email).Error(0)
}
func (m *mockPipelineDB) SetEmailStatus(ctx context.Context, id uuid.UUID, status models.EmailStatus) error {
	return m.Called(ctx, id, status).Error(0)
}
func (m *mockPipelineDB) CreateAttachment(ctx context.Context, attachment *models.EmailAttachment) error {
	return m.Called(ctx, attachment).Error(0)
}
func (m *mockPipelineDB) CreateThread(ctx context.Context, thread *models.Thread) error {
	return m.Called(ctx, thread).Error(0)
}
func (m *mockPipelineDB) FindThreadIDByMessageIDs(ctx context.Context, mailboxID uuid.UUID, messageIDs []string) (uuid.UUID, error) {
	args := m.Called(ctx, mailboxID, messageIDs)
	return args.Get(0).(uuid.UUID), args.Error(1)
}
func (m *mockPipelineDB) UpdateOutboundJobFailed(ctx context.Context, id uuid.UUID, lastError string) error {
	return m.Called(ctx, id, lastError).Error(0)
}
func (m *mockPipelineDB) GetOutboundJobByID(ctx context.Context, id uuid.UUID) (*models.OutboundJob, error) {
	args := m.Called(ctx, id)
	v := args.Get(0)
	if v == nil {
		return nil, args.Error(1)
	}
	return v.(*models.OutboundJob), args.Error(1)
}
func (m *mockPipelineDB) InsertOutboundJobAttempt(ctx context.Context, jobID uuid.UUID, attemptNumber int, outcome string, serverResponse *string) error {
	return m.Called(ctx, jobID, attemptNumber, outcome, serverResponse).Error(0)
}
func (m *mockPipelineDB) GetMailboxUserIDs(ctx context.Context, mailboxID uuid.UUID) ([]uuid.UUID, error) {
	args := m.Called(ctx, mailboxID)
	return args.Get(0).([]uuid.UUID), args.Error(1)
}
func (m *mockPipelineDB) GetActiveFilterRulesForMailbox(ctx context.Context, mailboxID uuid.UUID) ([]*models.FilterRule, error) {
	args := m.Called(ctx, mailboxID)
	return args.Get(0).([]*models.FilterRule), args.Error(1)
}
func (m *mockPipelineDB) SetEmailFields(ctx context.Context, id uuid.UUID, isRead, isStar bool, status models.EmailStatus) error {
	return m.Called(ctx, id, isRead, isStar, status).Error(0)
}
func (m *mockPipelineDB) SetEmailCategory(ctx context.Context, id uuid.UUID, category models.Category) error {
	return m.Called(ctx, id, category).Error(0)
}
func (m *mockPipelineDB) IsIPBlocked(ctx context.Context, ip net.IP) (bool, error) {
	args := m.Called(ctx, ip)
	return args.Bool(0), args.Error(1)
}
func (m *mockPipelineDB) AddIPBlock(ctx context.Context, ip net.IP, reason string, blockedUntil *time.Time) error {
	return m.Called(ctx, ip, reason, blockedUntil).Error(0)
}

type mockMailDB struct {
	mock.Mock
}

func (m *mockMailDB) LookupMailboxByAddress(ctx context.Context, address string) (*models.Mailbox, uuid.UUID, error) {
	args := m.Called(ctx, address)
	v := args.Get(0)
	if v == nil {
		return nil, args.Get(1).(uuid.UUID), args.Error(2)
	}
	return v.(*models.Mailbox), args.Get(1).(uuid.UUID), args.Error(2)
}

type mockStorage struct {
	mock.Mock
}

func (m *mockStorage) Save(ctx context.Context, key string, reader io.Reader) error {
	return m.Called(ctx, key, reader).Error(0)
}
func (m *mockStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	args := m.Called(ctx, key)
	return args.Get(0).(io.ReadCloser), args.Error(1)
}
func (m *mockStorage) Delete(ctx context.Context, key string) error {
	return m.Called(ctx, key).Error(0)
}
func (m *mockStorage) Exists(ctx context.Context, key string) (bool, error) {
	args := m.Called(ctx, key)
	return args.Bool(0), args.Error(1)
}

type mockHub struct {
	mock.Mock
}

func (m *mockHub) Broadcast(event pipeline.Event) {
	m.Called(event)
}

func newTestPipeline(t *testing.T, pdb *mockPipelineDB, store *mockStorage, hub *mockHub) *pipeline.Pipeline {
	t.Helper()
	cfg := &config.Config{Compression: "none"}
	mailSvc := mail.NewService(pdb, store, "none", nil)
	return pipeline.NewPipeline(cfg, pdb, store, hub, mailSvc, nil, nil)
}

func startTestSMTPServer(t *testing.T, be *Backend) (string, func()) {
	t.Helper()
	srv := gosmtp.NewServer(be)
	srv.Domain = "mailaroo.example"
	srv.ReadTimeout = 5 * time.Second
	srv.WriteTimeout = 5 * time.Second

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	go func() {
		_ = srv.Serve(ln)
	}()

	return ln.Addr().String(), func() {
		_ = srv.Close()
		_ = ln.Close()
	}
}

func TestNewSession_BuffersConnectStepsWithoutCreatingIngestion(t *testing.T) {
	pdb := new(mockPipelineDB)
	mdb := new(mockMailDB)
	store := new(mockStorage)
	hub := new(mockHub)

	p := newTestPipeline(t, pdb, store, hub)
	be := &Backend{
		db:       mdb,
		pipeline: p,
		logger:   slog.With("service", "smtp-test"),
	}

	addr, cleanup := startTestSMTPServer(t, be)
	defer cleanup()

	c, err := gosmtp.Dial(addr)
	require.NoError(t, err)
	require.NoError(t, c.Hello("client.example"))
	require.NoError(t, c.Quit())

	// NewSession must NOT touch the ingestion tables
	pdb.AssertNotCalled(t, "CreateIngestion", mock.Anything, mock.Anything)
	pdb.AssertNotCalled(t, "CreateIngestionStep", mock.Anything, mock.Anything)
	pdb.AssertNotCalled(t, "UpdateIngestionStatus", mock.Anything, mock.Anything, mock.Anything)
}

func TestRcpt_BounceAddressHandling(t *testing.T) {
	t.Run("accepts valid bounce address without mailbox lookup", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		p := newTestPipeline(t, pdb, new(mockStorage), new(mockHub))

		jobID := uuid.Must(uuid.NewV7())
		bounceAddr := fmt.Sprintf("bounces+%s@mailaroo.example", jobID)

		pdb.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:          jobID,
			FromAddress: "alice@mailaroo.example",
		}, nil).Once()

		s := &Session{
			backend: &Backend{
				db:       mdb,
				pipeline: p,
				logger:   slog.With("service", "smtp-test"),
			},
			remoteIP: net.ParseIP("127.0.0.1"),
		}

		err := s.Rcpt(bounceAddr, nil)
		require.NoError(t, err)
		require.Len(t, s.to, 1)
		assert.True(t, s.to[0].IsBounce)
		assert.Equal(t, jobID, s.to[0].BounceJobID)
		assert.Equal(t, bounceAddr, s.to[0].Address)

		mdb.AssertNotCalled(t, "LookupMailboxByAddress", mock.Anything, mock.Anything)
		pdb.AssertExpectations(t)
	})

	t.Run("rejects unknown job ID with 550", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		p := newTestPipeline(t, pdb, new(mockStorage), new(mockHub))

		jobID := uuid.Must(uuid.NewV7())
		bounceAddr := fmt.Sprintf("bounces+%s@mailaroo.example", jobID)

		pdb.On("GetOutboundJobByID", mock.Anything, jobID).Return(nil, errors.New("not found")).Once()
		mdb.On("LookupMailboxByAddress", mock.Anything, bounceAddr).Return(nil, uuid.Nil, errors.New("not found")).Once()

		s := &Session{
			backend: &Backend{
				db:       mdb,
				pipeline: p,
				logger:   slog.With("service", "smtp-test"),
			},
			remoteIP: net.ParseIP("127.0.0.1"),
		}

		err := s.Rcpt(bounceAddr, nil)
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 550, smtpErr.Code)

		pdb.AssertExpectations(t)
		mdb.AssertExpectations(t)
	})

	t.Run("rejects mismatched domain with 550", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		p := newTestPipeline(t, pdb, new(mockStorage), new(mockHub))

		jobID := uuid.Must(uuid.NewV7())
		bounceAddr := fmt.Sprintf("bounces+%s@evil.example", jobID)

		pdb.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:          jobID,
			FromAddress: "alice@mailaroo.example",
		}, nil).Once()
		mdb.On("LookupMailboxByAddress", mock.Anything, bounceAddr).Return(nil, uuid.Nil, errors.New("not found")).Once()

		s := &Session{
			backend: &Backend{
				db:       mdb,
				pipeline: p,
				logger:   slog.With("service", "smtp-test"),
			},
			remoteIP: net.ParseIP("127.0.0.1"),
		}

		err := s.Rcpt(bounceAddr, nil)
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 550, smtpErr.Code)

		pdb.AssertExpectations(t)
		mdb.AssertExpectations(t)
	})
}

func TestHandleInbound_SynchronousDelivery(t *testing.T) {
	t.Run("returns 451 on storage error", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		store := new(mockStorage)
		hub := new(mockHub)
		p := newTestPipeline(t, pdb, store, hub)

		mailboxID := uuid.Must(uuid.NewV7())
		mappingID := uuid.Must(uuid.NewV7())

		pdb.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("CreateIngestionStep", mock.Anything, mock.Anything).Return(nil)
		pdb.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "failed").Return(nil).Once()
		store.On("Save", mock.Anything, mock.Anything, mock.Anything).Return(errors.New("s3 unavailable")).Once()

		s := &Session{
			backend: &Backend{
				db:       mdb,
				pipeline: p,
				logger:   slog.With("service", "smtp-test"),
			},
			remoteIP: net.ParseIP("127.0.0.1"),
			from:     "sender@example.com",
			to: []RecipientInfo{
				{
					Address:   "user@mailaroo.example",
					MailboxID: mailboxID,
					MappingID: mappingID,
				},
			},
		}

		err := s.Data(strings.NewReader("From: sender@example.com\r\nSubject: Hi\r\n\r\nHello"))
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 451, smtpErr.Code)
		assert.Equal(t, gosmtp.EnhancedCode{4, 3, 0}, smtpErr.EnhancedCode)

		pdb.AssertExpectations(t)
		store.AssertExpectations(t)
	})

	t.Run("returns 550 on from_header_block rejection", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		store := new(mockStorage)
		hub := new(mockHub)
		p := newTestPipeline(t, pdb, store, hub)

		mailboxID := uuid.Must(uuid.NewV7())
		mappingID := uuid.Must(uuid.NewV7())

		pdb.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "spoofed@blocked.example").Return(&models.MailboxBlockRule{
			ID:             uuid.Must(uuid.NewV7()),
			MailboxID:      mailboxID,
			AddressPattern: `.*@blocked\.example`,
		}, nil).Once()
		pdb.On("CreateIngestionStep", mock.Anything, mock.Anything).Return(nil)
		pdb.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "rejected").Return(nil).Once()

		s := &Session{
			backend: &Backend{
				db:       mdb,
				pipeline: p,
				logger:   slog.With("service", "smtp-test"),
			},
			remoteIP: net.ParseIP("127.0.0.1"),
			from:     "envelope@allowed.example",
			to: []RecipientInfo{
				{
					Address:   "user@mailaroo.example",
					MailboxID: mailboxID,
					MappingID: mappingID,
				},
			},
		}

		err := s.Data(strings.NewReader("From: Spoofer <spoofed@blocked.example>\r\nSubject: Hi\r\n\r\nHello"))
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 550, smtpErr.Code)

		store.AssertNotCalled(t, "Save", mock.Anything, mock.Anything, mock.Anything)
		pdb.AssertExpectations(t)
	})

	t.Run("returns 250 OK on success and persists unified connect, rcpt, and data steps under one ingestion_id", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		store := new(mockStorage)
		hub := new(mockHub)
		p := newTestPipeline(t, pdb, store, hub)

		mailboxID := uuid.Must(uuid.NewV7())
		mappingID := uuid.Must(uuid.NewV7())

		mdb.On("LookupMailboxByAddress", mock.Anything, "user@mailaroo.example").Return(&models.Mailbox{ID: mailboxID}, mappingID, nil).Once()
		pdb.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "sender@example.com").Return(nil, nil).Once()

		var ingestionCount int
		var ingestionID uuid.UUID
		var ingestionMsgID *string
		var persistedSteps []*models.IngestionStep

		pdb.On("CreateIngestion", mock.Anything, mock.AnythingOfType("*models.Ingestion")).Run(func(args mock.Arguments) {
			ing := args.Get(1).(*models.Ingestion)
			ingestionCount++
			ingestionID = ing.ID
			ingestionMsgID = ing.MessageID
		}).Return(nil).Once()

		pdb.On("CreateIngestionStep", mock.Anything, mock.AnythingOfType("*models.IngestionStep")).Run(func(args mock.Arguments) {
			st := args.Get(1).(*models.IngestionStep)
			cp := *st
			persistedSteps = append(persistedSteps, &cp)
		}).Return(nil)

		store.On("Save", mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("CreateThread", mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("CreateEmail", mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("GetActiveFilterRulesForMailbox", mock.Anything, mailboxID).Return([]*models.FilterRule{}, nil).Once()
		pdb.On("SetEmailFields", mock.Anything, mock.Anything, false, false, models.StatusQuarantined).Return(nil).Once()
		pdb.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "accepted").Return(nil).Once()

		be := &Backend{
			db:       mdb,
			pipeline: p,
			logger:   slog.With("service", "smtp-test"),
		}
		addr, cleanup := startTestSMTPServer(t, be)
		defer cleanup()

		rawMsg := "Message-ID: <unified-test@example.com>\r\n" +
			"From: sender@example.com\r\n" +
			"To: user@mailaroo.example\r\n" +
			"Subject: Unified Test\r\n\r\n" +
			"Hello world\r\n"

		c, err := gosmtp.Dial(addr)
		require.NoError(t, err)
		require.NoError(t, c.Hello("client.example"))
		require.NoError(t, c.SendMail("sender@example.com", []string{"user@mailaroo.example"}, bytes.NewBufferString(rawMsg)))
		require.NoError(t, c.Quit())

		assert.Equal(t, 1, ingestionCount, "expected exactly ONE ingestion record for the entire SMTP transaction")
		assert.Equal(t, uuid.Version(7), ingestionID.Version())
		require.NotNil(t, ingestionMsgID)
		assert.Equal(t, "<unified-test@example.com>", *ingestionMsgID)

		// Verify all steps share the single ingestion_id and pre-DATA steps precede StageData steps
		stepNames := make([]string, 0, len(persistedSteps))
		for _, st := range persistedSteps {
			assert.Equal(t, ingestionID, st.IngestionID)
			stepNames = append(stepNames, st.StepName)
		}

		expectedPrefix := []string{"ip_block", "ip_rate_limit", "rbl", "from_address_block", "validate_sender"}
		require.GreaterOrEqual(t, len(stepNames), len(expectedPrefix))
		assert.Equal(t, expectedPrefix, stepNames[:len(expectedPrefix)])
		assert.Contains(t, stepNames, "deliver")
		assert.Contains(t, stepNames, "finalize")
		assert.Contains(t, stepNames, "notify")

		pdb.AssertExpectations(t)
		mdb.AssertExpectations(t)
		store.AssertExpectations(t)
		hub.AssertExpectations(t)
	})

	t.Run("routes bounce recipient to ProcessBounce without mailbox delivery", func(t *testing.T) {
		pdb := new(mockPipelineDB)
		mdb := new(mockMailDB)
		store := new(mockStorage)
		hub := new(mockHub)
		p := newTestPipeline(t, pdb, store, hub)

		jobID := uuid.Must(uuid.NewV7())
		bounceAddr := fmt.Sprintf("bounces+%s@mailaroo.example", jobID)

		pdb.On("GetOutboundJobByID", mock.Anything, jobID).Return(&models.OutboundJob{
			ID:           jobID,
			FromAddress:  "sender@mailaroo.example",
			AttemptCount: 1,
		}, nil).Times(2) // once in Rcpt LookupBounceJob, once in ProcessBounce

		expectedErr := "bounce: status=5.1.1 diagnostic=smtp; 550 no such user"
		pdb.On("CreateIngestion", mock.Anything, mock.Anything).Return(nil).Once()
		pdb.On("CreateIngestionStep", mock.Anything, mock.Anything).Return(nil)
		pdb.On("UpdateOutboundJobFailed", mock.Anything, jobID, expectedErr).Return(nil).Once()
		pdb.On("InsertOutboundJobAttempt", mock.Anything, jobID, 2, "BOUNCED", mock.MatchedBy(func(resp *string) bool {
			return resp != nil && *resp == expectedErr
		})).Return(nil).Once()
		pdb.On("UpdateIngestionStatus", mock.Anything, mock.Anything, "accepted").Return(nil).Once()

		be := &Backend{
			db:       mdb,
			pipeline: p,
			logger:   slog.With("service", "smtp-test"),
		}
		addr, cleanup := startTestSMTPServer(t, be)
		defer cleanup()

		rawDSN := fmt.Sprintf(
			"From: MAILER-DAEMON@remote.example\r\n"+
				"To: %s\r\n"+
				"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b\"\r\n\r\n"+
				"--b\r\n"+
				"Content-Type: message/delivery-status\r\n\r\n"+
				"Status: 5.1.1\r\n"+
				"Diagnostic-Code: smtp; 550 no such user\r\n"+
				"--b--\r\n",
			bounceAddr,
		)

		c, err := gosmtp.Dial(addr)
		require.NoError(t, err)
		require.NoError(t, c.Hello("mx.remote.example"))
		require.NoError(t, c.SendMail("", []string{bounceAddr}, bytes.NewBufferString(rawDSN)))
		require.NoError(t, c.Quit())

		mdb.AssertNotCalled(t, "LookupMailboxByAddress", mock.Anything, mock.Anything)
		store.AssertNotCalled(t, "Save", mock.Anything, mock.Anything, mock.Anything)
		pdb.AssertExpectations(t)
	})
}
