package smtp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockAuthDB struct {
	mock.Mock
}

func (m *mockAuthDB) GetUserByUsername(ctx context.Context, username string) (*models.User, error) {
	args := m.Called(ctx, username)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.User), args.Error(1)
}

func (m *mockAuthDB) IsAuthorizedSendingAddress(ctx context.Context, userID uuid.UUID, address string) (bool, error) {
	args := m.Called(ctx, userID, address)
	return args.Bool(0), args.Error(1)
}

type mockOutboundDB struct {
	mock.Mock
}

func (m *mockOutboundDB) InsertOutboundJob(ctx context.Context, emailID *uuid.UUID, fromAddress string, recipients []string, rawMessage []byte) (*models.OutboundJob, error) {
	args := m.Called(ctx, emailID, fromAddress, recipients, rawMessage)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.OutboundJob), args.Error(1)
}

func TestRelayRejectsSpoofedFromHeader(t *testing.T) {
	userID := uuid.Must(uuid.NewV7())
	authDB := new(mockAuthDB)
	outDB := new(mockOutboundDB)

	be := &Backend{
		cfg:        config.SMTPConfig{AuthEnabled: true},
		authDB:     authDB,
		outboundDB: outDB,
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	t.Run("rejects unauthorized From header mismatching envelope sender", func(t *testing.T) {
		authDB.On("IsAuthorizedSendingAddress", mock.Anything, userID, "ceo@example.com").Return(false, nil).Once()

		s := &Session{
			backend:       be,
			authenticated: true,
			userID:        userID,
			from:          "alice@example.com",
			to:            []RecipientInfo{{Address: "victim@outside.example"}},
		}

		err := s.Data(strings.NewReader("From: CEO <ceo@example.com>\r\nSubject: Wire\r\n\r\nSend money"))
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 550, smtpErr.Code)
		outDB.AssertNotCalled(t, "InsertOutboundJob", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("rejects multi-address From header", func(t *testing.T) {
		s := &Session{
			backend:       be,
			authenticated: true,
			userID:        userID,
			from:          "alice@example.com",
			to:            []RecipientInfo{{Address: "victim@outside.example"}},
		}
		err := s.Data(strings.NewReader("From: alice@example.com, ceo@example.com\r\nSubject: Hi\r\n\r\nBody"))
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 550, smtpErr.Code)
	})

	t.Run("accepts authorized matching From header", func(t *testing.T) {
		outDB.On("InsertOutboundJob", mock.Anything, (*uuid.UUID)(nil), "alice@example.com", []string{"bob@outside.example"}, mock.Anything).Return(&models.OutboundJob{}, nil).Once()
		s := &Session{
			backend:       be,
			authenticated: true,
			userID:        userID,
			from:          "alice@example.com",
			to:            []RecipientInfo{{Address: "bob@outside.example"}},
		}
		err := s.Data(strings.NewReader("From: Alice <alice@example.com>\r\nSubject: Hello\r\n\r\nBody"))
		require.NoError(t, err)
		outDB.AssertExpectations(t)
	})
}

func TestSMTPAuthRejects2FAUnknownMechAndFailureBurst(t *testing.T) {
	hash, err := auth.HashPassword("correct-password-123")
	require.NoError(t, err)

	userID := uuid.Must(uuid.NewV7())
	authDB := new(mockAuthDB)
	authDB.On("GetUserByUsername", mock.Anything, "totpuser").Return(&models.User{
		ID:           userID,
		Username:     "totpuser",
		PasswordHash: hash,
		IsActive:     true,
		TOTPEnabled:  true,
	}, nil)

	be := &Backend{
		cfg:    config.SMTPConfig{AuthEnabled: true},
		authDB: authDB,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	t.Run("rejects unknown SASL mechanism", func(t *testing.T) {
		s := &Session{backend: be, remoteIP: net.ParseIP("198.51.100.10")}
		_, err := s.Auth("LOGIN")
		assert.ErrorIs(t, err, gosmtp.ErrAuthUnknownMechanism)
	})

	t.Run("rejects primary password auth when 2FA is enabled with generic error", func(t *testing.T) {
		s := &Session{backend: be, remoteIP: net.ParseIP("198.51.100.11")}
		srv, err := s.Auth(sasl.Plain)
		require.NoError(t, err)
		_, _, err = srv.Next([]byte("\x00totpuser\x00correct-password-123"))
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 535, smtpErr.Code)
		assert.Equal(t, "Authentication failed", smtpErr.Message, "must not leak 2FA/password validity oracle")
		assert.False(t, s.authenticated)
	})

	t.Run("acquireDataSlot times out cleanly instead of blocking forever", func(t *testing.T) {
		busyBe := &Backend{
			dataSem: make(chan struct{}, 1),
			logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		release, ok := busyBe.acquireDataSlot(50 * time.Millisecond)
		require.True(t, ok)
		defer release()

		_, ok = busyBe.acquireDataSlot(20 * time.Millisecond)
		assert.False(t, ok)
	})

	t.Run("enforces per-connection failure cap", func(t *testing.T) {
		s := &Session{backend: be, remoteIP: net.ParseIP("198.51.100.12"), authFailures: maxAuthFailuresPerConn}
		_, err := s.Auth(sasl.Plain)
		require.Error(t, err)
		var smtpErr *gosmtp.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		assert.Equal(t, 421, smtpErr.Code)
	})
}

func TestLimitingListenerEnforcesGlobalCap(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer inner.Close()

	limited := newLimitingListener(inner, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), 1, 1)

	c1Client, err := net.Dial("tcp", inner.Addr().String())
	require.NoError(t, err)
	defer c1Client.Close()

	c1Server, err := limited.Accept()
	require.NoError(t, err)

	// Second connection while cap=1 is full should be immediately closed by limitingListener
	c2Client, err := net.Dial("tcp", inner.Addr().String())
	require.NoError(t, err)
	defer c2Client.Close()

	acceptedCh := make(chan net.Conn, 1)
	go func() {
		conn, err := limited.Accept()
		if err == nil {
			acceptedCh <- conn
		}
	}()

	buf := make([]byte, 1)
	_, readErr := c2Client.Read(buf)
	assert.Error(t, readErr, "second connection over global limit should be closed")

	// Closing first connection frees the slot
	require.NoError(t, c1Server.Close())

	c3Client, err := net.Dial("tcp", inner.Addr().String())
	require.NoError(t, err)
	defer c3Client.Close()

	c3Server := <-acceptedCh
	require.NoError(t, c3Server.Close())
}

func TestImplicitTLSWithLimitingListenerExposesTLSAndAuth(t *testing.T) {
	// Generate an ephemeral self-signed certificate for localhost
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	require.NoError(t, err)
	cert := tls.Certificate{Certificate: [][]byte{derBytes}, PrivateKey: priv}
	tlsCfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}

	pdb := new(mockPipelineDB)
	mdb := new(mockMailDB)
	store := new(mockStorage)
	hub := new(mockHub)
	p := newTestPipeline(t, pdb, store, hub)

	be := &Backend{
		cfg:      config.SMTPConfig{AuthEnabled: true},
		db:       mdb,
		pipeline: p,
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	srv := gosmtp.NewServer(be)
	srv.Domain = "localhost"
	srv.TLSConfig = tlsCfg
	srv.AllowInsecureAuth = false // AUTH must only work when go-smtp recognizes *tls.Conn

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	limitedLn := newLimitingListener(rawLn, nil, be.logger, 10, 6)
	tlsLn := tls.NewListener(limitedLn, tlsCfg)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(tlsLn)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})

	client, err := gosmtp.DialTLS(rawLn.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	require.NoError(t, err)
	require.NoError(t, client.Hello("client.example"))

	authExt, authParams := client.Extension("AUTH")
	assert.True(t, authExt, "AUTH must be advertised over implicit TLS")
	assert.Contains(t, authParams, "PLAIN")

	starttlsExt, _ := client.Extension("STARTTLS")
	assert.False(t, starttlsExt, "STARTTLS must not be advertised on an implicit TLS connection")

	require.NoError(t, client.Quit())

	// Ensure trackedConn released its active count on close
	require.Eventually(t, func() bool {
		limitedLn.mu.Lock()
		defer limitedLn.mu.Unlock()
		return limitedLn.active == 0
	}, 2*time.Second, 10*time.Millisecond)
}
