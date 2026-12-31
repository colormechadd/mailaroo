package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/static"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTMXCacheHeadersMiddleware(t *testing.T) {
	handler := htmxCacheHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	t.Run("dynamic page gets Vary and no-store", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/mailbox/"+uuid.New().String(), nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, "HX-Request", rr.Header().Get("Vary"))
		assert.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
	})

	t.Run("static assets are not marked no-store", func(t *testing.T) {
		for _, p := range []string{"/static/css/output.css", "/proxy/image?url=x", "/attachment/123"} {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			assert.Empty(t, rr.Header().Get("Vary"), "path %s", p)
			assert.Empty(t, rr.Header().Get("Cache-Control"), "path %s", p)
		}
	})
}

func TestEmbeddedStaticAssetsServed(t *testing.T) {
	csrfKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("a"), 32))
	var cfg config.Config
	cfg.Web.CSRFAuthKey = csrfKey
	srv := NewServer(ServerConfig{
		Config: cfg,
	})
	defer srv.Close()
	routes := srv.Routes()

	paths := []string{
		"/static/css/output.css",
		"/static/js/app.js",
		"/static/vendor/htmx.min.js",
		"/static/vendor/htmx-ext-sse.js",
		"/static/vendor/alpine.min.js",
		"/static/vendor/trix.css",
		"/static/vendor/trix.umd.min.js",
		"/static/vendor/codemirror.min.css",
		"/static/vendor/codemirror.min.js",
		"/static/vendor/codemirror-css.min.js",
	}

	for _, p := range paths {
		versioned := static.AssetURL(p)
		assert.Contains(t, versioned, "?v=", "expected cache-busting hash on %s", p)

		req := httptest.NewRequest(http.MethodGet, versioned, nil)
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code, "asset %s", versioned)
		assert.Greater(t, rr.Body.Len(), 0, "asset %s should be non-empty", versioned)
		assert.Contains(t, rr.Header().Get("Cache-Control"), "immutable", "versioned asset %s", versioned)
	}
}

func TestHTMXNavigate(t *testing.T) {
	t.Run("HTMX request uses HX-Location without full reload", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/email/123/delete", nil)
		req.Header.Set("HX-Request", "true")
		rr := httptest.NewRecorder()

		htmxNavigate(rr, req, "/mailbox/abc?filter=mail")

		assert.Equal(t, http.StatusOK, rr.Code)
		var loc map[string]string
		require.NoError(t, json.Unmarshal([]byte(rr.Header().Get("HX-Location")), &loc))
		assert.Equal(t, "/mailbox/abc?filter=mail", loc["path"])
		assert.Equal(t, "#main-content", loc["target"])
		assert.Equal(t, "innerHTML", loc["swap"])
	})

	t.Run("standard request uses 303 redirect", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/email/123/delete", nil)
		rr := httptest.NewRecorder()

		htmxNavigate(rr, req, "/mailbox/abc?filter=mail")

		assert.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/mailbox/abc?filter=mail", rr.Header().Get("Location"))
	})
}

func TestDashboardLayoutVendoredAndSafeInitials(t *testing.T) {
	user := &models.User{
		ID:       uuid.New(),
		Username: "a", // 1-character username must not panic
		IsActive: true,
	}
	mb := models.Mailbox{ID: uuid.New(), Name: "Inbox"}
	counts := map[uuid.UUID]templates.MailboxCounts{
		mb.ID: {Unread: 3, Drafts: 1},
	}

	var buf bytes.Buffer
	err := templates.Dashboard(
		user,
		[]models.Mailbox{mb},
		mb.ID,
		"mail",
		counts,
		templates.MailboxContent(mb.ID, "mail", nil, "", false, nil, nil, ""),
		"test-csrf",
		"Mail",
	).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.NotContains(t, html, "unpkg.com")
	assert.NotContains(t, html, "cdnjs.cloudflare.com")
	assert.Contains(t, html, `historyCacheSize`)
	assert.Contains(t, html, `/static/vendor/htmx.min.js?v=`)
	assert.Contains(t, html, `/static/vendor/alpine.min.js?v=`)
	assert.Contains(t, html, `/static/css/output.css?v=`)
	assert.Contains(t, html, `mailaroo:toast.window`)
}

func TestEmailDetailUsesSandboxedIframe(t *testing.T) {
	email := &models.Email{
		ID:              uuid.New(),
		MailboxID:       uuid.New(),
		Subject:         "Hello",
		FromAddress:     "alice@example.com",
		ToAddress:       "bob@example.com",
		ReceiveDatetime: time.Now(),
		Status:          models.StatusInbox,
	}

	var buf bytes.Buffer
	err := templates.EmailDetail(
		email,
		nil,
		`<div id="main-content" style="position:fixed">Hi</div>`,
		"Hi plain",
		nil,
		nil,
		false,
		`body { color: red; } </style><script>alert(1)</script>`,
		"",
	).Render(context.Background(), &buf)
	require.NoError(t, err)

	out := buf.String()
	assert.Contains(t, out, "<iframe")
	assert.Contains(t, out, `sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"`)
	assert.NotContains(t, out, "allow-scripts")
	assert.NotContains(t, out, "<script>")
	assert.NotContains(t, out, "alpine:init")

	// Ensure srcdoc is rendered as HTML (single-escaped for the attribute),
	// not double-escaped as plain text (&amp;lt;!DOCTYPE html&amp;gt;).
	assert.NotContains(t, out, "&amp;lt;!DOCTYPE html")
	assert.Contains(t, out, `srcdoc="&lt;!DOCTYPE html&gt;`)

	// Ensure parent JS never attaches event listeners onto nodes inside the
	// script-sandboxed about:srcdoc iframe (which triggers Chromium/WebKit
	// "Blocked script execution in 'about:srcdoc'" errors).
	appJS, err := static.FS.ReadFile("js/app.js")
	require.NoError(t, err)
	assert.NotContains(t, string(appJS), "img.addEventListener")
}

func TestAutoMailCheckAndSSEWiring(t *testing.T) {
	user := &models.User{
		ID:       uuid.New(),
		Username: "alice",
		IsActive: true,
	}
	mb1 := models.Mailbox{ID: uuid.New(), Name: "Inbox"}
	mb2 := models.Mailbox{ID: uuid.New(), Name: "Work"}
	counts := map[uuid.UUID]templates.MailboxCounts{
		mb1.ID: {Unread: 3, Drafts: 0},
		mb2.ID: {Unread: 0, Drafts: 0},
	}

	var buf bytes.Buffer
	err := templates.Dashboard(
		user,
		[]models.Mailbox{mb1, mb2},
		mb1.ID,
		"mail",
		counts,
		templates.MailboxContent(mb1.ID, "mail", nil, "", false, nil, nil, ""),
		"test-csrf",
		"Mail",
	).Render(context.Background(), &buf)
	require.NoError(t, err)

	out := buf.String()
	// htmx-ext-sse requires a child element with hx-trigger="sse:<event>" (or sse-swap)
	// in order to subscribe to named SSE events and emit htmx:sseMessage.
	assert.Contains(t, out, `hx-trigger="sse:new-mail"`)
	// Non-current mailbox with 0 unread must still render its badge slot for live updates.
	assert.Contains(t, out, `id="badge-`+mb2.ID.String()+`-mail"`)
	assert.Contains(t, out, `mailaroo:mail-refreshed.window`)

	appJSBytes, err := static.FS.ReadFile("js/app.js")
	require.NoError(t, err)
	appJS := string(appJSBytes)
	assert.Contains(t, appJS, "visibilitychange")
	assert.Contains(t, appJS, "window.addEventListener('focus'")
}
