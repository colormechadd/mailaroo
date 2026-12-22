package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubAdminDB struct {
	db.AdminDB
	createdMappings []models.AddressMapping
	deletedMappings [][2]uuid.UUID
}

func (s *stubAdminDB) CreateAddressMapping(_ context.Context, am *models.AddressMapping) error {
	s.createdMappings = append(s.createdMappings, *am)
	return nil
}

func (s *stubAdminDB) DeleteAddressMapping(_ context.Context, mailboxID, mappingID uuid.UUID) error {
	s.deletedMappings = append(s.deletedMappings, [2]uuid.UUID{mailboxID, mappingID})
	return nil
}

func TestBuildAddressMappingPattern(t *testing.T) {
	tests := []struct {
		name        string
		local       string
		domain      string
		wantPattern string
		matches     []string
		noMatches   []string
	}{
		{
			name:        "catch-all",
			local:       ".*",
			domain:      "23andmeow.app",
			wantPattern: `^.*@23andmeow\.app$`,
			matches:     []string{"anything@23andmeow.app", "a.b+c@23andmeow.app"},
			noMatches:   []string{"anything@23andmeowXapp", "anything@other.app"},
		},
		{
			name:        "exact local part",
			local:       "alice",
			domain:      "23andmeow.app",
			wantPattern: `^alice@23andmeow\.app$`,
			matches:     []string{"alice@23andmeow.app"},
			noMatches:   []string{"alice2@23andmeow.app", "xalice@23andmeow.app"},
		},
		{
			name:        "plus addressing",
			local:       `alice(\+.*)?`,
			domain:      "23andmeow.app",
			wantPattern: `^alice(\+.*)?@23andmeow\.app$`,
			matches:     []string{"alice@23andmeow.app", "alice+news@23andmeow.app"},
			noMatches:   []string{"alice2@23andmeow.app", "bob+news@23andmeow.app"},
		},
		{
			name:        "top-level alternation is grouped",
			local:       "support|billing",
			domain:      "23andmeow.app",
			wantPattern: `^(?:support|billing)@23andmeow\.app$`,
			matches:     []string{"support@23andmeow.app", "billing@23andmeow.app"},
			noMatches:   []string{"support@evil.com", "evil@billing@23andmeow.app", "mysupport@23andmeow.app"},
		},
		{
			name:        "short alternation is grouped",
			local:       "a|b",
			domain:      "example.com",
			wantPattern: `^(?:a|b)@example\.com$`,
			matches:     []string{"a@example.com", "b@example.com"},
			noMatches:   []string{"a@evil.com", "c@example.com"},
		},
		{
			name:        "already grouped alternation",
			local:       "(support|billing)",
			domain:      "23andmeow.app",
			wantPattern: `^(support|billing)@23andmeow\.app$`,
			matches:     []string{"support@23andmeow.app", "billing@23andmeow.app"},
			noMatches:   []string{"support@evil.com"},
		},
		{
			name:        "pipe inside character class is not top-level alternation",
			local:       `[a|b]+`,
			domain:      "example.com",
			wantPattern: `^[a|b]+@example\.com$`,
			matches:     []string{"ab@example.com", "a|b@example.com"},
			noMatches:   []string{"ab@evil.com"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildAddressMappingPattern(tc.local, tc.domain)
			require.NoError(t, err)
			assert.Equal(t, tc.wantPattern, got)

			re, err := regexp.Compile("(?i)" + got)
			require.NoError(t, err)
			for _, addr := range tc.matches {
				assert.True(t, re.MatchString(addr), "expected %q to match %q", got, addr)
			}
			for _, addr := range tc.noMatches {
				assert.False(t, re.MatchString(addr), "expected %q NOT to match %q", got, addr)
			}
		})
	}
}

func TestBuildAddressMappingPattern_Invalid(t *testing.T) {
	for _, invalid := range []string{"[unclosed", "(unclosed", `trailing\`} {
		_, err := buildAddressMappingPattern(invalid, "23andmeow.app")
		assert.Error(t, err, "expected invalid pattern %q to fail", invalid)
	}
}

func newAdminTestServer(adminDB db.AdminDB) *Server {
	return &Server{
		ServerConfig: ServerConfig{
			AdminDB: adminDB,
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func withChiParams(r *http.Request, params map[string]string) *http.Request {
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func TestHandleAdminMailboxAddMapping(t *testing.T) {
	mailboxID := uuid.Must(uuid.NewV7())

	t.Run("catch-all regex with custom priority", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		vals := url.Values{
			"local":    {".*"},
			"domain":   {"23andmeow.app"},
			"priority": {"0"},
		}
		req := httptest.NewRequest(http.MethodPost, "/admin/mailboxes/"+mailboxID.String()+"/add-mapping", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		req = withChiParams(req, map[string]string{"mailboxID": mailboxID.String()})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxAddMapping(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "/admin/mailboxes/"+mailboxID.String(), rr.Header().Get("HX-Redirect"))
		require.Len(t, adminDB.createdMappings, 1)
		assert.Equal(t, `^.*@23andmeow\.app$`, adminDB.createdMappings[0].AddressPattern)
		assert.Equal(t, 0, adminDB.createdMappings[0].Priority)
		assert.Equal(t, mailboxID, adminDB.createdMappings[0].MailboxID)
	})

	t.Run("default priority when omitted", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		vals := url.Values{
			"local":  {"support|billing"},
			"domain": {"23andmeow.app"},
		}
		req := httptest.NewRequest(http.MethodPost, "/admin/mailboxes/"+mailboxID.String()+"/add-mapping", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = withChiParams(req, map[string]string{"mailboxID": mailboxID.String()})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxAddMapping(rr, req)

		assert.Equal(t, http.StatusSeeOther, rr.Code)
		require.Len(t, adminDB.createdMappings, 1)
		assert.Equal(t, `^(?:support|billing)@23andmeow\.app$`, adminDB.createdMappings[0].AddressPattern)
		assert.Equal(t, 10, adminDB.createdMappings[0].Priority)
	})

	t.Run("rejects invalid regex", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		vals := url.Values{
			"local":  {"[invalid"},
			"domain": {"23andmeow.app"},
		}
		req := httptest.NewRequest(http.MethodPost, "/admin/mailboxes/"+mailboxID.String()+"/add-mapping", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = withChiParams(req, map[string]string{"mailboxID": mailboxID.String()})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxAddMapping(rr, req)

		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Empty(t, adminDB.createdMappings)
	})

	t.Run("rejects invalid priority", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		vals := url.Values{
			"local":    {".*"},
			"domain":   {"23andmeow.app"},
			"priority": {"high"},
		}
		req := httptest.NewRequest(http.MethodPost, "/admin/mailboxes/"+mailboxID.String()+"/add-mapping", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = withChiParams(req, map[string]string{"mailboxID": mailboxID.String()})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxAddMapping(rr, req)

		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Empty(t, adminDB.createdMappings)
	})
}

func TestHandleAdminMailboxRemoveMapping(t *testing.T) {
	mailboxID := uuid.Must(uuid.NewV7())
	mappingID := uuid.Must(uuid.NewV7())

	t.Run("deletes mapping and redirects", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		req := httptest.NewRequest(http.MethodDelete, "/admin/mailboxes/"+mailboxID.String()+"/mappings/"+mappingID.String(), nil)
		req.Header.Set("HX-Request", "true")
		req = withChiParams(req, map[string]string{
			"mailboxID": mailboxID.String(),
			"mappingID": mappingID.String(),
		})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxRemoveMapping(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "/admin/mailboxes/"+mailboxID.String(), rr.Header().Get("HX-Redirect"))
		require.Len(t, adminDB.deletedMappings, 1)
		assert.Equal(t, [2]uuid.UUID{mailboxID, mappingID}, adminDB.deletedMappings[0])
	})

	t.Run("rejects invalid mapping ID", func(t *testing.T) {
		adminDB := &stubAdminDB{}
		s := newAdminTestServer(adminDB)

		req := httptest.NewRequest(http.MethodDelete, "/admin/mailboxes/"+mailboxID.String()+"/mappings/not-a-uuid", nil)
		req = withChiParams(req, map[string]string{
			"mailboxID": mailboxID.String(),
			"mappingID": "not-a-uuid",
		})

		rr := httptest.NewRecorder()
		s.handleAdminMailboxRemoveMapping(rr, req)

		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Empty(t, adminDB.deletedMappings)
	})
}

func TestRedactDatabaseURL(t *testing.T) {
	assert.Equal(t, "sqlite://./data/mailaroo.db", redactDatabaseURL("sqlite://./data/mailaroo.db"))
	assert.Equal(t, "postgres://mailaroo:***@db:5432/mailaroo?sslmode=disable", redactDatabaseURL("postgres://mailaroo:super_secret_pw@db:5432/mailaroo?sslmode=disable"))
	assert.Equal(t, "postgres://mailaroo@db:5432/mailaroo", redactDatabaseURL("postgres://mailaroo@db:5432/mailaroo"))
	assert.Equal(t, "(not configured)", redactDatabaseURL(""))
}

func TestHandleAdminConfiguration(t *testing.T) {
	adminUser := &models.User{
		ID:       uuid.Must(uuid.NewV7()),
		Username: "admin",
		IsAdmin:  true,
		IsActive: true,
	}

	t.Run("sqlite and local storage defaults", func(t *testing.T) {
		var cfg config.Config
		cfg.DatabaseURL = "sqlite://./data/mailaroo.db"
		cfg.StorageType = "local"
		cfg.LocalStorage.BasePath = "./data/emails"
		cfg.Compression = "none"
		cfg.WebPort = 8080
		cfg.Web.CSRFAuthKeyFile = "./data/csrf.key"
		cfg.SMTP.Domain = "localhost"
		cfg.SMTP.Ports = []int{25}

		s := &Server{
			ServerConfig: ServerConfig{Config: cfg},
			logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		req := httptest.NewRequest(http.MethodGet, "/admin/configuration", nil)
		req.Header.Set("HX-Request", "true")
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, adminUser))

		rr := httptest.NewRecorder()
		s.handleAdminConfiguration(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "SQLite (Embedded)")
		assert.Contains(t, body, "sqlite://./data/mailaroo.db")
		assert.Contains(t, body, "PostgreSQL 18")
		assert.Contains(t, body, "Local Disk")
		assert.Contains(t, body, "Amazon S3 / MinIO")
		assert.Contains(t, body, "Google Cloud Storage")
		assert.Contains(t, body, "Zstandard")
		assert.Contains(t, body, "Direct MX")
		assert.Contains(t, body, "Smarthost Relay")
	})

	t.Run("postgres s3 zstd claude redacts all secrets", func(t *testing.T) {
		var cfg config.Config
		cfg.DatabaseURL = "postgres://mailaroo:TOP_SECRET_DB_PASS@pg.internal:5432/mailaroo?sslmode=require"
		cfg.StorageType = "s3"
		cfg.S3Storage.Bucket = "my-mail-bucket"
		cfg.S3Storage.Region = "us-west-2"
		cfg.Compression = "zstd"
		cfg.WebPort = 8443
		cfg.Web.CSRFAuthKey = "SUPER_SECRET_CSRF_KEY_VALUE_1234567890"
		cfg.DKIM.EncryptionKey = "SUPER_SECRET_DKIM_KEY_VALUE_1234567890"
		cfg.SMTP.Relay = "smtp.relay.example:587"
		cfg.Spam.RspamdURL = "http://user:SUPER_SECRET_RSPAMD_PASS@rspamd:11333"
		cfg.Classifier.Type = "claude"
		cfg.Classifier.APIKey = "sk-ant-SUPER_SECRET_API_KEY"

		s := &Server{
			ServerConfig: ServerConfig{Config: cfg},
			logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		req := httptest.NewRequest(http.MethodGet, "/admin/configuration", nil)
		req.Header.Set("HX-Request", "true")
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, adminUser))

		rr := httptest.NewRecorder()
		s.handleAdminConfiguration(rr, req)

		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, "PostgreSQL")
		assert.Contains(t, body, "postgres://mailaroo:***@pg.internal:5432/mailaroo?sslmode=require")
		assert.Contains(t, body, "Amazon S3 / Compatible")
		assert.Contains(t, body, "my-mail-bucket")
		assert.Contains(t, body, "Zstandard (zstd)")
		assert.Contains(t, body, "Smarthost Relay")
		assert.Contains(t, body, "rspamd Enabled")
		assert.Contains(t, body, "Claude (Anthropic)")

		// Never leak secrets into HTML!
		assert.NotContains(t, body, "TOP_SECRET_DB_PASS")
		assert.NotContains(t, body, "SUPER_SECRET_CSRF_KEY_VALUE_1234567890")
		assert.NotContains(t, body, "SUPER_SECRET_DKIM_KEY_VALUE_1234567890")
		assert.NotContains(t, body, "SUPER_SECRET_RSPAMD_PASS")
		assert.NotContains(t, body, "sk-ant-SUPER_SECRET_API_KEY")
	})
}
