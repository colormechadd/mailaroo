package web

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/internal/proxy"
	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxyImageRequiresAuthAndRejectsSVG(t *testing.T) {
	csrfKey := bytes.Repeat([]byte("s"), 32)
	proxyKey, err := proxy.DeriveKey(csrfKey)
	require.NoError(t, err)

	t.Run("unauthenticated request redirects to login", func(t *testing.T) {
		var cfg config.Config
		cfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(csrfKey)
		srv := NewServer(ServerConfig{Config: cfg})
		defer srv.Close()

		signed := proxy.SignURL(proxyKey, "https://example.com/a.png")
		req := httptest.NewRequest(http.MethodGet, signed, nil)
		rr := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rr, req)

		assert.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/login", rr.Header().Get("Location"))
	})

	// Test handler directly against an httptest upstream server by temporarily overriding transport
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/evil.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgBytes)
		case "/disguised.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(svgBytes)
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=999999")
			w.Header().Set("Content-Length", "999999")
			_, _ = w.Write(pngBytes)
		}
	}))
	defer upstream.Close()

	origTransport := proxyHTTPClient.Transport
	proxyHTTPClient.Transport = upstream.Client().Transport
	t.Cleanup(func() { proxyHTTPClient.Transport = origTransport })

	s := &Server{
		proxyKey: proxyKey,
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	t.Run("rejects image/svg+xml", func(t *testing.T) {
		signed := proxy.SignURL(proxyKey, upstream.URL+"/evil.svg")
		req := httptest.NewRequest(http.MethodGet, signed, nil)
		rr := httptest.NewRecorder()
		s.handleProxyImage(rr, req)
		assert.Equal(t, http.StatusUnsupportedMediaType, rr.Code)
	})

	t.Run("rejects SVG disguised as image/png via content sniffing", func(t *testing.T) {
		signed := proxy.SignURL(proxyKey, upstream.URL+"/disguised.png")
		req := httptest.NewRequest(http.MethodGet, signed, nil)
		rr := httptest.NewRecorder()
		s.handleProxyImage(rr, req)
		assert.Equal(t, http.StatusUnsupportedMediaType, rr.Code)
	})

	t.Run("serves real PNG with sandbox CSP and safe headers", func(t *testing.T) {
		signed := proxy.SignURL(proxyKey, upstream.URL+"/ok.png")
		req := httptest.NewRequest(http.MethodGet, signed, nil)
		rr := httptest.NewRecorder()
		s.handleProxyImage(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "image/png", rr.Header().Get("Content-Type"))
		assert.Equal(t, "default-src 'none'; sandbox", rr.Header().Get("Content-Security-Policy"))
		assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "private, max-age=3600", rr.Header().Get("Cache-Control"))
		assert.Empty(t, rr.Header().Get("Content-Length"))
		assert.Equal(t, pngBytes, rr.Body.Bytes())
	})
}

func TestNormalizeMailboxFilterAndTemplateNoJSInterpolation(t *testing.T) {
	assert.Equal(t, "mail", normalizeMailboxFilter("',alert(1),'", "mail"))
	assert.Equal(t, "deleted", normalizeMailboxFilter("deleted", "mail"))
	assert.Equal(t, "all", normalizeMailboxFilter("bogus", "all"))

	var buf bytes.Buffer
	err := templates.MailboxContent(uuid.Must(uuid.NewV7()), "',alert(1),'", []models.Email{}, "", false, nil, nil, "").Render(context.Background(), &buf)
	require.NoError(t, err)
	rendered := buf.String()
	// Filter must never appear inside x-data JS expressions; it lives in data-* attributes only.
	assert.NotContains(t, rendered, "scrollKey:")
	assert.Contains(t, rendered, "data-scroll-key=")
	assert.Contains(t, rendered, "data-bulk-url=")
}

func TestTrustedProxyRealIPAndForwardedHost(t *testing.T) {
	trusted, invalid := parseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1"})
	require.Empty(t, invalid)

	t.Run("ignores True-Client-IP, leftmost spoofed XFF, and reads multi-header XFF right-to-left", func(t *testing.T) {
		s := &Server{}
		var gotIP string
		h := s.trustedProxyRealIP(trusted, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotIP = r.RemoteAddr
		}))

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.1.2.3:4567"
		req.Header.Set("True-Client-IP", "1.2.3.4")
		req.Header.Add("X-Forwarded-For", "5.6.7.8")
		req.Header.Add("X-Forwarded-For", "198.51.100.42, 10.2.3.4")
		h.ServeHTTP(httptest.NewRecorder(), req)

		assert.Equal(t, "198.51.100.42", gotIP)
	})

	t.Run("ignores forwarding headers from untrusted peer", func(t *testing.T) {
		s := &Server{}
		var gotIP string
		h := s.trustedProxyRealIP(trusted, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotIP = r.RemoteAddr
		}))

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		req.Header.Set("X-Forwarded-For", "198.51.100.42")
		req.Header.Set("X-Real-IP", "198.51.100.42")
		h.ServeHTTP(httptest.NewRecorder(), req)

		assert.Equal(t, "203.0.113.9:1234", gotIP)
	})

	t.Run("fails closed when all configured trusted proxies are malformed", func(t *testing.T) {
		badNets, bad := parseTrustedProxies([]string{"10.0.0.1/99", "not-an-ip"})
		assert.Empty(t, badNets)
		assert.Len(t, bad, 2)

		s := &Server{}
		var gotIP string
		h := s.trustedProxyRealIP(badNets, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotIP = r.RemoteAddr
		}))

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.1:443"
		req.Header.Set("X-Forwarded-For", "198.51.100.42")
		h.ServeHTTP(httptest.NewRecorder(), req)

		assert.Equal(t, "10.0.0.1:443", gotIP)
	})

	t.Run("forwardedHostMiddleware blocks hostile host when BaseURL is set and reads rightmost host", func(t *testing.T) {
		var cfg config.Config
		cfg.Web.BaseURL = "https://mail.example.com"
		s := &Server{ServerConfig: ServerConfig{Config: cfg}}

		var gotHost string
		h := s.forwardedHostMiddleware(trusted, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHost = r.Host
		}))

		req := httptest.NewRequest(http.MethodPost, "/forgot-password", nil)
		req.RemoteAddr = "10.0.0.1:443"
		req.Host = "internal.local"
		req.Header.Add("X-Forwarded-Host", "evil.attacker.example")
		h.ServeHTTP(httptest.NewRecorder(), req)
		assert.Equal(t, "internal.local", gotHost)

		req2 := httptest.NewRequest(http.MethodPost, "/forgot-password", nil)
		req2.RemoteAddr = "10.0.0.1:443"
		req2.Host = "internal.local"
		req2.Header.Add("X-Forwarded-Host", "evil.attacker.example")
		req2.Header.Add("X-Forwarded-Host", "mail.example.com")
		h.ServeHTTP(httptest.NewRecorder(), req2)
		assert.Equal(t, "mail.example.com", gotHost)
	})
}

type stubSender struct {
	sent int
}

func (s *stubSender) Send(_ string, _ []string, _ []byte) error { s.sent++; return nil }
func (s *stubSender) SendMessage(_ outbound.Message) ([]byte, error) {
	s.sent++
	return nil, nil
}
func (s *stubSender) BuildMessage(_ outbound.Message) ([]byte, string, []string, error) {
	return nil, "", nil, nil
}

func newSQLiteWebTestServer(t *testing.T, configure func(*config.Config)) (*Server, *db.DB, *stubSender) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "web_sec.db")
	database, err := db.Connect("sqlite://" + dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { database.Close() })
	_, err = database.MigrateUp(context.Background())
	require.NoError(t, err)

	var cfg config.Config
	cfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("c"), 32))
	cfg.Web.SessionExpirationSeconds = 3600
	cfg.SMTP.Domain = "example.com"
	if configure != nil {
		configure(&cfg)
	}

	sender := &stubSender{}
	srv := NewServer(ServerConfig{
		Config:  cfg,
		DB:      database,
		AdminDB: database,
		Hub:     NewHub(),
		Sender:  sender,
	})
	t.Cleanup(srv.Close)
	return srv, database, sender
}

func TestLoginForgotResetChangePasswordAndTOTPFlows(t *testing.T) {
	ctx := context.Background()
	srv, database, sender := newSQLiteWebTestServer(t, func(cfg *config.Config) {
		cfg.Web.TrustProxy = true
		cfg.Web.BaseURL = "" // specifically exercise TrustProxy=true with empty BaseURL
	})

	hash, err := auth.HashPassword("password1234")
	require.NoError(t, err)
	alice := &models.User{Username: "alice", PasswordHash: hash, RecoveryEmail: "alice@recovery.example", IsActive: true}
	require.NoError(t, database.CreateUserNoMailbox(ctx, alice))

	t.Run("login succeeds behind TrustProxy even when BaseURL is unset", func(t *testing.T) {
		form := url.Values{"username": {"alice"}, "password": {"password1234"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.10:1234"
		rr := httptest.NewRecorder()
		srv.handleLoginPost(rr, req)

		require.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/", rr.Header().Get("Location"))
		var sessionCookie *http.Cookie
		for _, c := range rr.Result().Cookies() {
			if c.Name == "mailaroo_session" {
				sessionCookie = c
			}
		}
		require.NotNil(t, sessionCookie)
		assert.NotEmpty(t, sessionCookie.Value)
	})

	t.Run("forgot-password refuses to send reset email behind TrustProxy when BaseURL is unset", func(t *testing.T) {
		form := url.Values{"username": {"alice"}}
		req := httptest.NewRequest(http.MethodPost, "/forgot-password", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.11:1234"
		rr := httptest.NewRecorder()
		srv.handleForgotPasswordPost(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, 0, sender.sent)
	})

	t.Run("password change rotates current session and revokes other sessions", func(t *testing.T) {
		require.NoError(t, database.CreateWebmailSession(ctx, alice.ID, "old-sess-1", "1.1.1.1", "ua", time.Now().UTC().Add(time.Hour)))
		require.NoError(t, database.CreateWebmailSession(ctx, alice.ID, "old-sess-2", "1.1.1.2", "ua", time.Now().UTC().Add(time.Hour)))

		form := url.Values{
			"current_password": {"password1234"},
			"new_password":     {"newpassword1234"},
			"confirm_password": {"newpassword1234"},
		}
		req := httptest.NewRequest(http.MethodPost, "/user/change-password", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, alice))
		rr := httptest.NewRecorder()
		srv.handleChangePassword(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		active, err := database.ListActiveSessions(ctx, alice.ID)
		require.NoError(t, err)
		require.Len(t, active, 1, "only rotated session should remain active")
		assert.NotEqual(t, "old-sess-1", active[0].Token)
		assert.NotEqual(t, "old-sess-2", active[0].Token)
	})

	t.Run("password reset revokes all sessions and disconnects SSE", func(t *testing.T) {
		sseCh := srv.Hub.Subscribe(alice.ID)
		require.NoError(t, database.CreatePasswordReset(ctx, alice.ID, "reset-token-1", time.Now().UTC().Add(15*time.Minute)))
		require.NoError(t, database.CreatePasswordReset(ctx, alice.ID, "reset-token-2", time.Now().UTC().Add(15*time.Minute)))

		form := url.Values{
			"token":            {"reset-token-1"},
			"password":         {"resetpass1234"},
			"confirm_password": {"resetpass1234"},
		}
		req := httptest.NewRequest(http.MethodPost, "/reset-password", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.12:1234"
		rr := httptest.NewRecorder()
		srv.handleResetPasswordPost(rr, req)

		require.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/login", rr.Header().Get("Location"))

		active, err := database.ListActiveSessions(ctx, alice.ID)
		require.NoError(t, err)
		assert.Empty(t, active)

		_, err = database.GetPasswordResetByToken(ctx, "reset-token-2")
		assert.Error(t, err, "sibling reset tokens should be deleted")

		_, ok := <-sseCh
		assert.False(t, ok, "SSE channel should be closed on password reset")
	})

	t.Run("TOTP login works behind TrustProxy, rejects replay, and locks out after 5 failures", func(t *testing.T) {
		key, err := auth.GenerateTOTPKey("alice", "Mailaroo")
		require.NoError(t, err)
		_, hashedCodes, err := auth.GenerateBackupCodes()
		require.NoError(t, err)
		require.NoError(t, database.SaveTOTPSetup(ctx, alice.ID, key.Secret(), hashedCodes))

		// Step 1: password login creates totp_pending cookie and redirects to /verify-totp
		form := url.Values{"username": {"alice"}, "password": {"resetpass1234"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.13:1234"
		rr := httptest.NewRecorder()
		srv.handleLoginPost(rr, req)

		require.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/verify-totp", rr.Header().Get("Location"))
		var pendingCookie *http.Cookie
		for _, c := range rr.Result().Cookies() {
			if c.Name == "mailaroo_totp_pending" {
				pendingCookie = c
			}
		}
		require.NotNil(t, pendingCookie)

		// Step 2: valid TOTP code succeeds
		code, err := totp.GenerateCode(key.Secret(), time.Now())
		require.NoError(t, err)
		verifyForm := url.Values{"code": {code}}
		vReq := httptest.NewRequest(http.MethodPost, "/verify-totp", strings.NewReader(verifyForm.Encode()))
		vReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		vReq.RemoteAddr = "198.51.100.13:1234"
		vReq.AddCookie(pendingCookie)
		vRR := httptest.NewRecorder()
		srv.handleTOTPVerifyPost(vRR, vReq)
		require.Equal(t, http.StatusSeeOther, vRR.Code)
		assert.Equal(t, "/", vRR.Header().Get("Location"))

		// Step 3: replaying the same TOTP code on a fresh pending token is rejected
		require.NoError(t, database.CreateTOTPPending(ctx, alice.ID, "replay-pend", time.Now().UTC().Add(5*time.Minute)))
		rReq := httptest.NewRequest(http.MethodPost, "/verify-totp", strings.NewReader(verifyForm.Encode()))
		rReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rReq.RemoteAddr = "198.51.100.14:1234"
		rReq.AddCookie(&http.Cookie{Name: "mailaroo_totp_pending", Value: "replay-pend"})
		rRR := httptest.NewRecorder()
		srv.handleTOTPVerifyPost(rRR, rReq)
		assert.Equal(t, http.StatusOK, rRR.Code, "replayed TOTP code must not issue a session")
		assert.Contains(t, rRR.Body.String(), "Invalid code")

		// Step 4: 4 more failures hit maxTOTPPendingFailures (5) and revoke the pending token
		badForm := url.Values{"code": {"000000"}}
		for i := 0; i < 4; i++ {
			bReq := httptest.NewRequest(http.MethodPost, "/verify-totp", strings.NewReader(badForm.Encode()))
			bReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			bReq.RemoteAddr = "198.51.100.14:1234"
			bReq.AddCookie(&http.Cookie{Name: "mailaroo_totp_pending", Value: "replay-pend"})
			bRR := httptest.NewRecorder()
			srv.handleTOTPVerifyPost(bRR, bReq)
			if i == 3 {
				assert.Equal(t, http.StatusSeeOther, bRR.Code)
				assert.Equal(t, "/login", bRR.Header().Get("Location"))
			}
		}
		_, err = database.GetTOTPPendingByToken(ctx, "replay-pend")
		assert.Error(t, err, "pending token should be deleted after 5 failures")
	})
}

func TestIPRateLimiterIPv6NormalizationAndHubDisconnect(t *testing.T) {
	rl := newIPRateLimiter(time.Minute, 2)
	defer rl.Close()

	// Two addresses in the same IPv6 /64 share one bucket
	assert.True(t, rl.Allow("2001:db8:abcd:0012::1"))
	assert.True(t, rl.Allow("2001:db8:abcd:0012::2"))
	assert.False(t, rl.Allow("2001:db8:abcd:0012::3"))

	// Hub.DisconnectUser closes active subscriber channels
	hub := NewHub()
	uid := uuid.Must(uuid.NewV7())
	ch := hub.Subscribe(uid)
	hub.DisconnectUser(uid)
	_, ok := <-ch
	assert.False(t, ok, "channel should be closed by DisconnectUser")
}

func TestWebContentSecurityPolicy(t *testing.T) {
	csrfKey := bytes.Repeat([]byte("p"), 32)
	proxyKey, err := proxy.DeriveKey(csrfKey)
	require.NoError(t, err)

	userID := uuid.Must(uuid.NewV7())
	attID := uuid.Must(uuid.NewV7())
	sessionToken := "csp-test-session"

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer upstream.Close()

	origTransport := proxyHTTPClient.Transport
	proxyHTTPClient.Transport = upstream.Client().Transport
	t.Cleanup(func() { proxyHTTPClient.Transport = origTransport })

	stubDB := &cspTestDB{
		session: &models.WebmailSession{
			ID:              uuid.Must(uuid.NewV7()),
			UserID:          userID,
			Token:           sessionToken,
			ExpiresDatetime: time.Now().Add(time.Hour),
		},
		user: &models.User{
			ID:       userID,
			Username: "alice",
			IsActive: true,
		},
		att: &models.EmailAttachment{
			ID:          attID,
			Filename:    "note.txt",
			ContentType: "text/plain",
			StorageKey:  "attachments/note.txt",
		},
	}

	var cfg config.Config
	cfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(csrfKey)
	srv := NewServer(ServerConfig{
		Config:  cfg,
		DB:      stubDB,
		Storage: &stubAttachmentStorage{data: []byte("hello")},
		Mail:    mail.NewService(nil, nil, "none", nil),
	})
	defer srv.Close()
	routes := srv.Routes()

	t.Run("web routes send full security headers and strict app CSP without script unsafe-inline", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "DENY", rr.Header().Get("X-Frame-Options"))
		assert.Equal(t, "same-origin", rr.Header().Get("Referrer-Policy"))
		assert.Equal(t, webPermissionsPolicy, rr.Header().Get("Permissions-Policy"))
		assert.Equal(t, "same-origin", rr.Header().Get("Cross-Origin-Opener-Policy"))
		assert.Equal(t, "require-corp", rr.Header().Get("Cross-Origin-Embedder-Policy"))
		assert.Equal(t, "same-origin", rr.Header().Get("Cross-Origin-Resource-Policy"))
		assert.Equal(t, "?1", rr.Header().Get("Origin-Agent-Cluster"))
		assert.Equal(t, "none", rr.Header().Get("X-Permitted-Cross-Domain-Policies"))
		assert.Equal(t, "off", rr.Header().Get("X-DNS-Prefetch-Control"))
		assert.Empty(t, rr.Header().Get("Strict-Transport-Security"), "HSTS should not be sent over plain HTTP")

		cspHeaders := rr.Header().Values("Content-Security-Policy")
		require.Len(t, cspHeaders, 1)
		csp := cspHeaders[0]
		assert.Equal(t, webContentSecurityPolicy, csp)
		assert.Contains(t, csp, "default-src 'self'")
		assert.Contains(t, csp, "script-src 'self' 'unsafe-eval'")
		assert.Contains(t, csp, "script-src-attr 'none'")
		assert.Contains(t, csp, "style-src 'self' 'unsafe-inline'")
		assert.Contains(t, csp, "img-src 'self' data: blob:")
		assert.Contains(t, csp, "connect-src 'self'")
		assert.Contains(t, csp, "object-src 'none'")
		assert.Contains(t, csp, "media-src 'none'")
		assert.Contains(t, csp, "frame-src 'none'")
		assert.Contains(t, csp, "frame-ancestors 'none'")
		assert.Contains(t, csp, "base-uri 'self'")
		assert.Contains(t, csp, "form-action 'self'")

		// Ensure script-src never allows 'unsafe-inline'.
		for _, directive := range strings.Split(csp, ";") {
			d := strings.TrimSpace(directive)
			if strings.HasPrefix(d, "script-src ") {
				assert.NotContains(t, d, "'unsafe-inline'")
			}
		}

		// Ensure login page HTML has hardened HTMX config and no inline event handlers.
		body := rr.Body.String()
		assert.Contains(t, body, `"allowEval": false`)
		assert.Contains(t, body, `"allowScriptTags": false`)
		assert.NotContains(t, body, "onclick=")
	})

	t.Run("HSTS is sent when secure cookies are enabled", func(t *testing.T) {
		var tlsCfg config.Config
		tlsCfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(csrfKey)
		tlsCfg.Web.TrustProxy = true
		tlsSrv := NewServer(ServerConfig{Config: tlsCfg, DB: stubDB})
		defer tlsSrv.Close()

		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		rr := httptest.NewRecorder()
		tlsSrv.Routes().ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "max-age=31536000; includeSubDomains", rr.Header().Get("Strict-Transport-Security"))
	})

	t.Run("HSTS is sent when BaseURL is https, X-Forwarded-Proto is https, or request uses TLS", func(t *testing.T) {
		const expectedHSTS = "max-age=31536000; includeSubDomains"

		// HTTPS BaseURL without TrustProxy or CertFile
		var httpsBaseCfg config.Config
		httpsBaseCfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(csrfKey)
		httpsBaseCfg.Web.BaseURL = "https://mail.example.com"
		httpsBaseSrv := NewServer(ServerConfig{Config: httpsBaseCfg, DB: stubDB})
		defer httpsBaseSrv.Close()

		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		rr := httptest.NewRecorder()
		httpsBaseSrv.Routes().ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, expectedHSTS, rr.Header().Get("Strict-Transport-Security"))

		// HTTP BaseURL does not enable HSTS
		var httpBaseCfg config.Config
		httpBaseCfg.Web.CSRFAuthKey = base64.StdEncoding.EncodeToString(csrfKey)
		httpBaseCfg.Web.BaseURL = "http://localhost:8080"
		httpBaseSrv := NewServer(ServerConfig{Config: httpBaseCfg, DB: stubDB})
		defer httpBaseSrv.Close()

		reqHTTPBase := httptest.NewRequest(http.MethodGet, "/login", nil)
		rrHTTPBase := httptest.NewRecorder()
		httpBaseSrv.Routes().ServeHTTP(rrHTTPBase, reqHTTPBase)
		require.Equal(t, http.StatusOK, rrHTTPBase.Code)
		assert.Empty(t, rrHTTPBase.Header().Get("Strict-Transport-Security"))

		// X-Forwarded-Proto: https (single, uppercase, multi-hop rightmost)
		for _, tc := range []struct {
			name     string
			headers  []string
			wantHSTS string
		}{
			{name: "single https", headers: []string{"https"}, wantHSTS: expectedHSTS},
			{name: "uppercase HTTPS", headers: []string{"HTTPS"}, wantHSTS: expectedHSTS},
			{name: "comma-separated rightmost https", headers: []string{"http, https"}, wantHSTS: expectedHSTS},
			{name: "multi-header rightmost https", headers: []string{"http", "https"}, wantHSTS: expectedHSTS},
			{name: "comma-separated rightmost http", headers: []string{"https, http"}, wantHSTS: ""},
			{name: "single http", headers: []string{"http"}, wantHSTS: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/login", nil)
				for _, h := range tc.headers {
					req.Header.Add("X-Forwarded-Proto", h)
				}
				rr := httptest.NewRecorder()
				routes.ServeHTTP(rr, req)
				require.Equal(t, http.StatusOK, rr.Code)
				assert.Equal(t, tc.wantHSTS, rr.Header().Get("Strict-Transport-Security"))
			})
		}

		// Direct TLS connection (r.TLS != nil)
		reqTLS := httptest.NewRequest(http.MethodGet, "/login", nil)
		reqTLS.TLS = &tls.ConnectionState{}
		rrTLS := httptest.NewRecorder()
		routes.ServeHTTP(rrTLS, reqTLS)
		require.Equal(t, http.StatusOK, rrTLS.Code)
		assert.Equal(t, expectedHSTS, rrTLS.Header().Get("Strict-Transport-Security"))
	})

	t.Run("attachment endpoint overrides middleware CSP with sandbox policy and private no-store cache", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/attachment/"+attID.String(), nil)
		req.AddCookie(&http.Cookie{Name: "mailaroo_session", Value: sessionToken})
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, []string{"default-src 'none'; sandbox"}, rr.Header().Values("Content-Security-Policy"))
		assert.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
		assert.Equal(t, "same-origin", rr.Header().Get("Cross-Origin-Resource-Policy"))
	})

	t.Run("image proxy endpoint overrides middleware CSP with sandbox policy", func(t *testing.T) {
		signed := proxy.SignURL(proxyKey, upstream.URL+"/pic.png")
		req := httptest.NewRequest(http.MethodGet, signed, nil)
		req.AddCookie(&http.Cookie{Name: "mailaroo_session", Value: sessionToken})
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, []string{"default-src 'none'; sandbox"}, rr.Header().Values("Content-Security-Policy"))
	})

	t.Run("list and draft templates use data-stop-propagation instead of inline onclick", func(t *testing.T) {
		mbID := uuid.Must(uuid.NewV7())
		emailID := uuid.Must(uuid.NewV7())
		contact := &models.Contact{ID: uuid.Must(uuid.NewV7()), Email: "bob@example.com", FirstName: "Bob"}
		emails := []models.Email{{
			ID:              emailID,
			MailboxID:       mbID,
			FromAddress:     "bob@example.com",
			Subject:         "Hello",
			ReceiveDatetime: time.Now(),
		}}
		var listBuf bytes.Buffer
		require.NoError(t, templates.EmailListRows(emails, "mail", "", false, map[string]*models.Contact{"bob@example.com": contact}).Render(context.Background(), &listBuf))
		listHTML := listBuf.String()
		assert.NotContains(t, listHTML, "onclick=")
		assert.Contains(t, listHTML, "data-stop-propagation")

		drafts := []models.Draft{{
			ID:             uuid.Must(uuid.NewV7()),
			ToAddress:      "bob@example.com",
			Subject:        "Draft",
			UpdateDatetime: time.Now(),
		}}
		var draftsBuf bytes.Buffer
		require.NoError(t, templates.DraftsContent(mbID, drafts).Render(context.Background(), &draftsBuf))
		draftsHTML := draftsBuf.String()
		assert.NotContains(t, draftsHTML, "onclick=")
		assert.Contains(t, draftsHTML, "data-stop-propagation")
	})
}

type cspTestDB struct {
	db.WebDB
	session *models.WebmailSession
	user    *models.User
	att     *models.EmailAttachment
}

func (s *cspTestDB) GetWebmailSession(_ context.Context, token string) (*models.WebmailSession, error) {
	if s.session != nil && s.session.Token == token {
		return s.session, nil
	}
	return nil, http.ErrNoCookie
}

func (s *cspTestDB) GetUserByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	if s.user != nil && s.user.ID == id {
		return s.user, nil
	}
	return nil, http.ErrNoCookie
}

func (s *cspTestDB) GetAttachmentByIDForUser(_ context.Context, id, _ uuid.UUID) (*models.EmailAttachment, error) {
	if s.att != nil && s.att.ID == id {
		return s.att, nil
	}
	return nil, http.ErrNoCookie
}
