package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/docs/embedded"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubDocsWebDB struct {
	db.WebDB
	session *models.WebmailSession
	user    *models.User
}

func (s *stubDocsWebDB) GetWebmailSession(_ context.Context, token string) (*models.WebmailSession, error) {
	if s.session != nil && s.session.Token == token {
		return s.session, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubDocsWebDB) GetUserByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	if s.user != nil && s.user.ID == id {
		return s.user, nil
	}
	return nil, http.ErrNoCookie
}

func newDocsTestServer(t *testing.T, isAdmin bool) (http.Handler, *http.Cookie) {
	t.Helper()
	userID := uuid.New()
	token := "test-docs-session"
	stubDB := &stubDocsWebDB{
		session: &models.WebmailSession{
			ID:              uuid.New(),
			UserID:          userID,
			Token:           token,
			ExpiresDatetime: time.Now().Add(time.Hour),
		},
		user: &models.User{
			ID:       userID,
			Username: "alice",
			IsActive: true,
			IsAdmin:  isAdmin,
		},
	}

	csrfKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
	var cfg config.Config
	cfg.Web.CSRFAuthKey = csrfKey
	srv := NewServer(ServerConfig{
		Config: cfg,
		DB:     stubDB,
	})
	t.Cleanup(srv.Close)

	return srv.Routes(), &http.Cookie{Name: "mailaroo_session", Value: token}
}

func TestDocsRoutes(t *testing.T) {
	t.Run("unauthenticated redirects to login", func(t *testing.T) {
		handler, _ := newDocsTestServer(t, false)
		req := httptest.NewRequest(http.MethodGet, "/docs", nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusSeeOther, rr.Code)
		assert.Equal(t, "/login", rr.Header().Get("Location"))
	})

	t.Run("docs index renders overview and admin link for admins", func(t *testing.T) {
		handler, cookie := newDocsTestServer(t, true)
		req := httptest.NewRequest(http.MethodGet, "/docs", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "Welcome to MAILAROO")
		assert.Contains(t, body, "Back to Admin")
		assert.Contains(t, body, "Back to Mail")
	})

	t.Run("non-admin does not see Back to Admin", func(t *testing.T) {
		handler, cookie := newDocsTestServer(t, false)
		req := httptest.NewRequest(http.MethodGet, "/docs", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.NotContains(t, body, "Back to Admin")
		assert.Contains(t, body, "Back to Mail")
	})

	t.Run("specific doc article renders and supports HTMX partial with OOB nav", func(t *testing.T) {
		handler, cookie := newDocsTestServer(t, true)
		req := httptest.NewRequest(http.MethodGet, "/docs/admin/address-mappings", nil)
		req.AddCookie(cookie)
		req.Header.Set("HX-Request", "true")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "Address Mappings")
		assert.Contains(t, body, `id="docs-sidebar-nav"`)
		assert.Contains(t, body, `hx-swap-oob="outerHTML"`)
		assert.NotContains(t, body, "<!doctype html>")
	})

	t.Run("search endpoint returns ranked results with highlighted snippets", func(t *testing.T) {
		handler, cookie := newDocsTestServer(t, true)
		req := httptest.NewRequest(http.MethodGet, "/docs/search?q=dkim", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "Domains, DKIM")
		assert.Contains(t, body, "<mark>")
	})

	t.Run("unknown doc returns 404 with friendly not found view", func(t *testing.T) {
		handler, cookie := newDocsTestServer(t, false)
		req := httptest.NewRequest(http.MethodGet, "/docs/does/not/exist", nil)
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusNotFound, rr.Code)
		assert.Contains(t, rr.Body.String(), "Documentation page not found")
	})
}

func TestAllTemplateHelpLinksResolveInEmbeddedDocs(t *testing.T) {
	idx, err := embedded.Default()
	require.NoError(t, err)

	linkRe := regexp.MustCompile(`"/docs(?:/([a-zA-Z0-9/_-]+))?(?:#([a-zA-Z0-9_-]+))?"`)
	entries, err := filepath.Glob("../../templates/*.templ")
	require.NoError(t, err)
	require.NotEmpty(t, entries)

	checked := 0
	for _, path := range entries {
		if filepath.Base(path) == "docs.templ" {
			continue
		}
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		matches := linkRe.FindAllStringSubmatch(string(raw), -1)
		for _, m := range matches {
			checked++
			slug := strings.Trim(m[1], "/")
			anchor := m[2]
			if slug == "" {
				continue // links to /docs overview
			}
			doc := idx.Get(slug)
			require.NotNil(t, doc, "%s references missing doc slug %q", filepath.Base(path), slug)
			if anchor != "" {
				foundAnchor := false
				for _, h := range doc.Headings {
					if h.ID == anchor {
						foundAnchor = true
						break
					}
				}
				assert.True(t, foundAnchor, "%s references missing anchor #%s in doc %q", filepath.Base(path), anchor, slug)
			}
		}
	}
	assert.GreaterOrEqual(t, checked, 15, "expected contextual help links across admin and webmail templates")
}
