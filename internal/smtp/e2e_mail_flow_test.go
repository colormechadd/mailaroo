package smtp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/internal/pipeline"
	"github.com/colormechadd/mailaroo/internal/storage"
	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEndToEndSendAndReceiveMail(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	// 1. Real SQLite DB + migrations + LocalStorage + Mail + Pipeline
	database, err := db.Connect("sqlite://" + filepath.Join(tmpDir, "e2e.db"))
	require.NoError(t, err)
	defer database.Close()
	_, err = database.MigrateUp(ctx)
	require.NoError(t, err)

	store, err := storage.NewLocalStorage(config.LocalStorageConfig{BasePath: filepath.Join(tmpDir, "blobs")})
	require.NoError(t, err)

	mailSvc := mail.NewService(database, store, "zstd", nil)
	var cfg config.Config
	cfg.SMTP.Domain = "example.com"
	cfg.SMTP.AuthEnabled = true
	cfg.SMTP.MaxMessageSize = 10 << 20
	cfg.SMTP.MaxRecipients = 50
	cfg.RateLimit.OutboundPerUserHour = 100

	pipe := pipeline.NewPipeline(&cfg, database, store, nil, mailSvc, nil, nil)
	defer pipe.Close(ctx)

	// 2. Provision sender (alice) and recipient (bob) with mailbox, address mapping, and sending address
	aliceHash, err := auth.HashPassword("alice-secret-pass")
	require.NoError(t, err)
	alice := &models.User{Username: "alice", PasswordHash: aliceHash, IsActive: true}
	require.NoError(t, database.CreateUserNoMailbox(ctx, alice))
	aliceMB := &models.Mailbox{Name: "Alice"}
	require.NoError(t, database.CreateMailbox(ctx, aliceMB, alice.ID))
	require.NoError(t, database.AddSendingAddress(ctx, &models.SendingAddress{
		UserID:    alice.ID,
		MailboxID: aliceMB.ID,
		Address:   "alice@example.com",
		IsActive:  true,
	}))

	bobHash, err := auth.HashPassword("bob-secret-pass")
	require.NoError(t, err)
	bob := &models.User{Username: "bob", PasswordHash: bobHash, IsActive: true}
	require.NoError(t, database.CreateUserNoMailbox(ctx, bob))
	bobMB := &models.Mailbox{Name: "Bob"}
	require.NoError(t, database.CreateMailbox(ctx, bobMB, bob.ID))
	require.NoError(t, database.CreateAddressMapping(ctx, &models.AddressMapping{
		MailboxID:      bobMB.ID,
		AddressPattern: `^bob@example\.com$`,
		Priority:       10,
	}))

	// 3. Start real SMTP server wrapped in limitingListener
	be := &Backend{
		cfg:         cfg.SMTP,
		rateCfg:     cfg.RateLimit,
		db:          database,
		rateLimitDB: database,
		pipeline:    pipe,
		authDB:      database,
		outboundDB:  database,
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	srv := gosmtp.NewServer(be)
	srv.Domain = "example.com"
	srv.AllowInsecureAuth = true

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	limitedLn := newLimitingListener(rawLn, database, be.logger, maxGlobalSMTPConns, maxPerIPSMTPConns)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(limitedLn)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})

	// 4. Send email via webmail path: MTA.BuildMessage -> InsertOutboundJob -> MTA.SendWithResponseContext -> SMTP server
	mta := outbound.NewMTA("mail.example.com", rawLn.Addr().String(), nil, false)
	rawWebmail, fromAddr, rcpts, err := mta.BuildMessage(outbound.Message{
		From:            "alice@example.com",
		FromDisplayName: "Alice",
		To:              []string{"bob@example.com"},
		Subject:         "E2E Webmail Send Test",
		TextBody:        "Hello Bob from webmail!",
		HTMLBody:        "<p>Hello Bob from webmail!</p>",
	})
	require.NoError(t, err)
	job, err := database.InsertOutboundJob(ctx, nil, fromAddr, rcpts, rawWebmail)
	require.NoError(t, err)
	require.NotNil(t, job)

	// Deliver queued job via MTA to our live SMTP server
	resp, err := mta.SendWithResponseContext(ctx, fromAddr, rcpts, rawWebmail)
	require.NoError(t, err)
	assert.Contains(t, resp, "250")

	// 5. Send email via SMTP AUTH relay with ISO-8859-1 encoded display name
	client, err := gosmtp.Dial(rawLn.Addr().String())
	require.NoError(t, err)
	require.NoError(t, client.Hello("mua.example"))
	require.NoError(t, client.Auth(sasl.NewPlainClient("", "alice", "alice-secret-pass")))
	isoMsg := "From: =?ISO-8859-1?Q?Ren=E9?= <alice@example.com>\r\n" +
		"To: bob@example.com\r\n" +
		"Subject: E2E SMTP Relay ISO-8859-1\r\n\r\n" +
		"Bonjour Bob!\r\n"
	require.NoError(t, client.SendMail("alice@example.com", []string{"bob@example.com"}, io.NopCloser(strings.NewReader(isoMsg))))
	require.NoError(t, client.Quit())

	// Claim and deliver the SMTP-AUTH queued job to Bob via MTA
	claimed, err := database.ClaimOutboundJobs(ctx, 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(claimed), 1)
	var relayJob *models.OutboundJob
	for i := range claimed {
		if claimed[i].ID != job.ID {
			relayJob = &claimed[i]
		}
	}
	require.NotNil(t, relayJob, "SMTP AUTH relay should have created an outbound_job")
	resp2, err := mta.SendWithResponseContext(ctx, relayJob.FromAddress, relayJob.Recipients, relayJob.RawMessage)
	require.NoError(t, err)
	assert.Contains(t, resp2, "250")

	// 6. Verify Bob received both emails (quarantined since 127.0.0.1 has no SPF/DKIM for example.com)
	// and can read their decompressed bodies without false invalid_from errors.
	received, err := database.SearchEmails(ctx, bobMB.ID, bob.ID, db.EmailFilter{View: "quarantined"}, 50, nil, nil)
	require.NoError(t, err)
	require.Len(t, received, 2)

	subjects := []string{received[0].Subject, received[1].Subject}
	assert.ElementsMatch(t, []string{"E2E Webmail Send Test", "E2E SMTP Relay ISO-8859-1"}, subjects)

	// Verify neither email failed From-header parsing (ValidateSender must not mark ISO-8859-1 From as invalid_from)
	for _, em := range received {
		steps, err := database.GetIngestionStepsByEmailID(ctx, em.ID, bob.ID)
		require.NoError(t, err)
		for _, st := range steps {
			if st.StepName == "validate_sender" && len(st.Details) > 0 {
				assert.NotContains(t, string(st.Details), "invalid_from", "legitimate email %q should not be flagged as invalid_from", em.Subject)
			}
		}
		emCopy := em
		_, plain, err := mailSvc.FetchBody(ctx, &emCopy)
		require.NoError(t, err)
		assert.NotEmpty(t, plain)
	}
}
