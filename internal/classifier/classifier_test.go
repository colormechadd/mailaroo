package classifier

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/colormechadd/mailaroo/internal/config"
)

func TestNewOpenAI_PreservesDisableThinking(t *testing.T) {
	var receivedBody map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		if err := json.Unmarshal(body, &receivedBody); err != nil {
			t.Fatalf("failed to unmarshal request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"personal"}}]}`))
	}))
	defer srv.Close()

	c := NewOpenAI(OpenAIConfig{
		APIKey:          "test-key",
		Model:           "test-model",
		URL:             srv.URL,
		DisableThinking: true,
	})

	cat, err := c.Classify(context.Background(), ClassifyInput{
		From:    "alice@example.com",
		To:      "bob@example.com",
		Subject: "Hi",
		Body:    "Hello",
	})
	if err != nil {
		t.Fatalf("Classify returned error: %v", err)
	}
	if cat != "personal" {
		t.Fatalf("expected category personal, got %q", cat)
	}

	thinking, ok := receivedBody["thinking"]
	if !ok {
		t.Fatalf("expected thinking field in outgoing request body, got: %v", receivedBody)
	}
	if string(thinking) != `{"type":"disabled"}` {
		t.Fatalf("expected thinking={\"type\":\"disabled\"}, got %s", string(thinking))
	}
}

func TestClassifiers_ConfigureTimeout(t *testing.T) {
	oai, ok := NewOpenAI(OpenAIConfig{APIKey: "k"}).(*openAIProvider)
	if !ok {
		t.Fatal("expected *openAIProvider")
	}
	if oai.client.Timeout != 15*time.Second {
		t.Errorf("expected OpenAI client timeout 15s, got %v", oai.client.Timeout)
	}

	cl, ok := NewClaude(ClaudeConfig{APIKey: "k"}).(*claudeProvider)
	if !ok {
		t.Fatal("expected *claudeProvider")
	}
	if cl.client.Timeout != 15*time.Second {
		t.Errorf("expected Claude client timeout 15s, got %v", cl.client.Timeout)
	}
}

func TestTruncateUTF8(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		maxBytes int
		want     string
	}{
		{
			name:     "shorter than limit",
			input:    "hello 🌍",
			maxBytes: 20,
			want:     "hello 🌍",
		},
		{
			name:     "emoji boundary",
			input:    "a🎉b",
			maxBytes: 3, // splits 4-byte emoji starting at index 1
			want:     "a",
		},
		{
			name:     "exact emoji end",
			input:    "a🎉b",
			maxBytes: 5,
			want:     "a🎉",
		},
		{
			name:     "CJK boundary",
			input:    "你好世界",
			maxBytes: 5, // each rune is 3 bytes
			want:     "你",
		},
		{
			name:     "zero limit",
			input:    "🎉",
			maxBytes: 0,
			want:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateUTF8(tc.input, tc.maxBytes)
			if !utf8.ValidString(got) {
				t.Errorf("truncateUTF8(%q, %d) produced invalid UTF-8: %q", tc.input, tc.maxBytes, got)
			}
			if len(got) > tc.maxBytes {
				t.Errorf("truncateUTF8(%q, %d) exceeded maxBytes: len=%d", tc.input, tc.maxBytes, len(got))
			}
			if got != tc.want {
				t.Errorf("truncateUTF8(%q, %d) = %q, want %q", tc.input, tc.maxBytes, got, tc.want)
			}
		})
	}

	// Verify truncating a long multi-byte string at 4096 bytes stays valid UTF-8.
	longEmoji := strings.Repeat("🔥", 2000)
	got := truncateUTF8(longEmoji, 4096)
	if !utf8.ValidString(got) {
		t.Errorf("long emoji truncation produced invalid UTF-8")
	}
	if len(got) > 4096 {
		t.Errorf("long emoji truncation exceeded 4096 bytes: len=%d", len(got))
	}

	longCJK := strings.Repeat("漢", 2000)
	gotCJK := truncateUTF8(longCJK, 4096)
	if !utf8.ValidString(gotCJK) {
		t.Errorf("long CJK truncation produced invalid UTF-8")
	}
	if len(gotCJK) != 4095 {
		t.Errorf("expected 4095 bytes (1365 * 3) for CJK string, got %d", len(gotCJK))
	}
}

func TestParseCategoryResponse(t *testing.T) {
	validCases := []struct {
		raw  string
		want Category
	}{
		{"personal", Personal},
		{"  NEWSLETTER  ", Newsletter},
		{"needs_response.", NeedsResponse},
		{"`transactional`", Transactional},
		{"**marketing**", Marketing},
		{"_notification_", Notification},
		{`"spam"`, Spam},
	}

	for _, tc := range validCases {
		got, err := parseCategoryResponse(tc.raw)
		if err != nil {
			t.Errorf("parseCategoryResponse(%q) returned unexpected error: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseCategoryResponse(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	unrecCases := []struct {
		raw     string
		wantRaw string
	}{
		{"none", "none"},
		{"  other  ", "other"},
		{"", ""},
		{"   ", ""},
	}

	for _, tc := range unrecCases {
		got, err := parseCategoryResponse(tc.raw)
		if got != "" {
			t.Errorf("parseCategoryResponse(%q) = %q, want empty", tc.raw, got)
		}
		var unrec *UnrecognizedCategoryError
		if !errors.As(err, &unrec) {
			t.Errorf("parseCategoryResponse(%q) error = %T (%v), want *UnrecognizedCategoryError", tc.raw, err, err)
			continue
		}
		if unrec.Raw != tc.wantRaw {
			t.Errorf("parseCategoryResponse(%q) raw = %q, want %q", tc.raw, unrec.Raw, tc.wantRaw)
		}
	}
}

func TestJevClassifier(t *testing.T) {
	t.Run("sends systemone choice request and parses category with confidence", func(t *testing.T) {
		var gotPath string
		var gotAuth string
		var gotReq jevRequest

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if err := json.Unmarshal(body, &gotReq); err != nil {
				t.Fatalf("unmarshal body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"model": "jev-1.16.0",
				"answers": {
					"category": {
						"type": "choice",
						"choice": "transactional",
						"confidence": 0.92,
						"probabilities": {"transactional": 0.94, "notification": 0.04}
					}
				}
			}`))
		}))
		defer srv.Close()

		c := NewJev(JevConfig{
			APIKey: "jev-secret",
			URL:    srv.URL + "/v1",
		})
		dc, ok := c.(DetailedClassifier)
		if !ok {
			t.Fatal("expected Jev classifier to implement DetailedClassifier")
		}

		res, err := dc.ClassifyDetailed(context.Background(), ClassifyInput{
			From:    "orders@shop.example",
			To:      "me@example.com",
			Subject: "Your receipt",
			Body:    "Thanks for your order #1234.",
		})
		if err != nil {
			t.Fatalf("ClassifyDetailed failed: %v", err)
		}
		if gotPath != "/v1/systemone" {
			t.Errorf("expected path /v1/systemone, got %q", gotPath)
		}
		if gotAuth != "Bearer jev-secret" {
			t.Errorf("expected Bearer auth header, got %q", gotAuth)
		}
		if gotReq.Model != defaultJevModel {
			t.Errorf("expected default model %q, got %q", defaultJevModel, gotReq.Model)
		}
		q, exists := gotReq.Questions["category"]
		if !exists {
			t.Fatalf("expected 'category' question in request, got %+v", gotReq.Questions)
		}
		if q.Type != "choice" {
			t.Errorf("expected question type 'choice', got %q", q.Type)
		}
		if len(q.Criteria) != len(validCategories) {
			t.Errorf("expected %d criteria entries, got %d", len(validCategories), len(q.Criteria))
		}
		if res.Category != Transactional {
			t.Errorf("expected category transactional, got %q", res.Category)
		}
		if res.Confidence == nil || *res.Confidence != 0.92 {
			t.Errorf("expected confidence 0.92, got %v", res.Confidence)
		}
		if res.Probabilities["transactional"] != 0.94 {
			t.Errorf("expected transactional probability 0.94, got %v", res.Probabilities)
		}
	})

	t.Run("does not duplicate /systemone suffix when URL already includes it", func(t *testing.T) {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"answers":{"category":{"type":"choice","choice":"newsletter"}}}`))
		}))
		defer srv.Close()

		c := NewJev(JevConfig{
			URL:   srv.URL + "/v1/systemone",
			Model: "jev-1.16.0",
		})
		cat, err := c.Classify(context.Background(), ClassifyInput{Subject: "Weekly digest"})
		if err != nil {
			t.Fatalf("Classify failed: %v", err)
		}
		if gotPath != "/v1/systemone" {
			t.Errorf("expected path /v1/systemone, got %q", gotPath)
		}
		if cat != Newsletter {
			t.Errorf("expected newsletter, got %q", cat)
		}
	})

	t.Run("returns error on non-200 status and missing answer", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}))
		defer srv.Close()

		c := NewJev(JevConfig{URL: srv.URL})
		if _, err := c.Classify(context.Background(), ClassifyInput{Subject: "Hi"}); err == nil {
			t.Fatal("expected error for 401 response")
		}

		srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"answers":{}}`))
		}))
		defer srv2.Close()

		c2 := NewJev(JevConfig{URL: srv2.URL})
		if _, err := c2.Classify(context.Background(), ClassifyInput{Subject: "Hi"}); err == nil {
			t.Fatal("expected error when category answer is missing")
		}
	})

	t.Run("configures timeout and factory wiring", func(t *testing.T) {
		jp, ok := NewJev(JevConfig{}).(*jevProvider)
		if !ok {
			t.Fatal("expected *jevProvider")
		}
		if jp.client.Timeout != 15*time.Second {
			t.Errorf("expected Jev client timeout 15s, got %v", jp.client.Timeout)
		}
		if jp.config.URL != defaultJevURL {
			t.Errorf("expected default URL %q, got %q", defaultJevURL, jp.config.URL)
		}

		c, err := New(config.ClassifierConfig{Type: "jev", APIKey: "k"})
		if err != nil {
			t.Fatalf("New(jev) returned error: %v", err)
		}
		if _, ok := c.(*jevProvider); !ok {
			t.Fatalf("expected *jevProvider from New(jev), got %T", c)
		}
	})
}
