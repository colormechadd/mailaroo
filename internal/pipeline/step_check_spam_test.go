package pipeline

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/rspamd"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSpam(t *testing.T) {
	ctx := context.Background()

	t.Run("nil rspamd client skips", func(t *testing.T) {
		p := &Pipeline{
			logger: slog.With("service", "pipeline"),
			cfg:    &config.Config{},
			rspamd: nil,
		}
		ictx := &IngestionContext{ID: uuid.New(), RawMessage: []byte("Subject: Hi\r\n\r\nHello")}
		status, details, err := CheckSpam(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		assert.Nil(t, details)
		assert.False(t, ictx.Quarantined)
	})

	t.Run("ham passes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rspamd.CheckResult{
				Score:         1.2,
				RequiredScore: 15.0,
				Action:        "no action",
				Symbols: map[string]rspamd.Symbol{
					"R_SPF_ALLOW": {Score: -0.2, Description: "SPF pass"},
				},
			})
		}))
		defer srv.Close()

		cfg := &config.Config{}
		cfg.Spam.QuarantineThreshold = 6.0
		p := &Pipeline{
			logger: slog.With("service", "pipeline"),
			cfg:    cfg,
			rspamd: rspamd.NewClient(srv.URL),
		}
		ictx := &IngestionContext{ID: uuid.New(), RawMessage: []byte("Subject: Hi\r\n\r\nHello")}

		status, details, err := CheckSpam(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.False(t, ictx.Quarantined)
		m := details.(map[string]any)
		assert.Equal(t, 1.2, m["score"])
		assert.Equal(t, "no action", m["action"])
	})

	t.Run("spam score meets threshold quarantines", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rspamd.CheckResult{
				Score:         8.5,
				RequiredScore: 15.0,
				Action:        "add header",
				Symbols: map[string]rspamd.Symbol{
					"BAYES_SPAM": {Score: 5.0, Description: "Bayes spam"},
				},
			})
		}))
		defer srv.Close()

		cfg := &config.Config{}
		cfg.Spam.QuarantineThreshold = 6.0
		p := &Pipeline{
			logger: slog.With("service", "pipeline"),
			cfg:    cfg,
			rspamd: rspamd.NewClient(srv.URL),
		}
		ictx := &IngestionContext{ID: uuid.New(), RawMessage: []byte("Subject: Buy now\r\n\r\nSpam")}

		status, details, err := CheckSpam(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusQuarantined, status)
		assert.True(t, ictx.Quarantined)
		m := details.(map[string]any)
		assert.Equal(t, 8.5, m["score"])
	})

	t.Run("action reject quarantines even below score threshold", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rspamd.CheckResult{
				Score:         2.0,
				RequiredScore: 15.0,
				Action:        "reject",
			})
		}))
		defer srv.Close()

		cfg := &config.Config{}
		cfg.Spam.QuarantineThreshold = 6.0
		p := &Pipeline{
			logger: slog.With("service", "pipeline"),
			cfg:    cfg,
			rspamd: rspamd.NewClient(srv.URL),
		}
		ictx := &IngestionContext{ID: uuid.New(), RawMessage: []byte("Subject: Reject\r\n\r\nSpam")}

		status, _, err := CheckSpam(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusQuarantined, status)
		assert.True(t, ictx.Quarantined)
	})

	t.Run("rspamd error fails open with neutral status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("service unavailable"))
		}))
		defer srv.Close()

		cfg := &config.Config{}
		cfg.Spam.QuarantineThreshold = 6.0
		p := &Pipeline{
			logger: slog.With("service", "pipeline"),
			cfg:    cfg,
			rspamd: rspamd.NewClient(srv.URL),
		}
		ictx := &IngestionContext{ID: uuid.New(), RawMessage: []byte("Subject: Hi\r\n\r\nHello")}

		status, details, err := CheckSpam(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusNeutral, status)
		assert.False(t, ictx.Quarantined)
		m := details.(map[string]any)
		assert.NotEmpty(t, m["error"])
	})
}
