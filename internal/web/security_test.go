package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPrivateIP(t *testing.T) {
	tests := []struct {
		name    string
		ip      string
		private bool
	}{
		{name: "IPv4 loopback", ip: "127.0.0.1", private: true},
		{name: "RFC1918 10/8", ip: "10.0.0.1", private: true},
		{name: "RFC1918 172.16/12", ip: "172.16.0.1", private: true},
		{name: "RFC1918 192.168/16", ip: "192.168.1.1", private: true},
		{name: "AWS metadata link-local", ip: "169.254.169.254", private: true},
		{name: "CGNAT 100.64/10", ip: "100.64.0.1", private: true},
		{name: "unspecified 0.0.0.0", ip: "0.0.0.0", private: true},
		{name: "IPv6 loopback", ip: "::1", private: true},
		{name: "IPv6 link-local", ip: "fe80::1", private: true},
		{name: "IPv4-mapped IPv6 loopback", ip: "::ffff:127.0.0.1", private: true},
		{name: "IPv4-mapped IPv6 metadata", ip: "::ffff:169.254.169.254", private: true},
		{name: "multicast", ip: "224.0.0.1", private: true},
		{name: "public IPv4", ip: "93.184.216.34", private: false},
		{name: "public IPv6", ip: "2606:2800:220:1:248:1893:25c8:1946", private: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ip := net.ParseIP(tc.ip)
			require.NotNil(t, ip)
			assert.Equal(t, tc.private, isPrivateIP(ip), "ip=%s", tc.ip)
		})
	}

	assert.True(t, isPrivateIP(nil), "nil IP should fail closed")
}

func makeFileHeader(t *testing.T, filename string, content []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("attachments", filename)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, w.Close())

	r := multipart.NewReader(&body, w.Boundary())
	form, err := r.ReadForm(10 << 20)
	require.NoError(t, err)
	t.Cleanup(func() { _ = form.RemoveAll() })
	require.Len(t, form.File["attachments"], 1)
	return form.File["attachments"][0]
}

func TestValidateAttachment(t *testing.T) {
	pngHeader := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")
	pdfHeader := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
	zipHeader := []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00test-docx-content")
	binHeader := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1, 0x00, 0x00, 0x00}

	accepted := []struct {
		name     string
		filename string
		content  []byte
	}{
		{name: "UTF-8 txt", filename: "notes.txt", content: []byte("Hello, world! UTF-8 café\n")},
		{name: "CSV file", filename: "report.csv", content: []byte("col1,col2\n1,2\n")},
		{name: "PDF file", filename: "doc.pdf", content: pdfHeader},
		{name: "PNG image", filename: "pic.png", content: pngHeader},
		{name: "DOCX zip", filename: "letter.docx", content: zipHeader},
		{name: "DOC binary", filename: "legacy.doc", content: binHeader},
	}

	for _, tc := range accepted {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			fh := makeFileHeader(t, tc.filename, tc.content)
			vf, err := validateAttachment(fh)
			require.NoError(t, err)
			require.NotNil(t, vf)
			defer vf.content.Close()
			got, err := io.ReadAll(vf.content)
			require.NoError(t, err)
			assert.Equal(t, tc.content, got)
		})
	}

	rejected := []struct {
		name     string
		filename string
		content  []byte
	}{
		{name: "EXE binary", filename: "malware.exe", content: []byte("MZ\x90\x00\x03\x00")},
		{name: "HTML page", filename: "phish.html", content: []byte("<html><body><script>alert(1)</script></body></html>")},
		{name: "SVG script", filename: "xss.svg", content: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`)},
		{name: "JS script", filename: "evil.js", content: []byte("console.log('hi')")},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			fh := makeFileHeader(t, tc.filename, tc.content)
			vf, err := validateAttachment(fh)
			assert.Error(t, err)
			assert.Nil(t, vf)
		})
	}
}

func TestPublicURL(t *testing.T) {
	t.Run("uses configured BaseURL and ignores hostile Host header", func(t *testing.T) {
		var cfg config.Config
		cfg.Web.BaseURL = "https://mail.example.com/"
		s := &Server{ServerConfig: ServerConfig{Config: cfg}}

		req := httptest.NewRequest(http.MethodPost, "/forgot-password", nil)
		req.Host = "evil.attacker.test"

		assert.Equal(t, "https://mail.example.com", s.publicURL(req))
	})

	t.Run("falls back to request host when BaseURL is empty", func(t *testing.T) {
		s := &Server{secureCookies: true}
		req := httptest.NewRequest(http.MethodPost, "/forgot-password", nil)
		req.Host = "mail.local:8080"

		assert.Equal(t, "https://mail.local:8080", s.publicURL(req))
	})
}

func TestGetLogoutMethodNotAllowed(t *testing.T) {
	csrfKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
	var cfg config.Config
	cfg.Web.CSRFAuthKey = csrfKey

	s := NewServer(ServerConfig{Config: cfg})
	defer s.Close()
	routes := s.Routes()

	req := httptest.NewRequest(http.MethodGet, "/logout", nil)
	rr := httptest.NewRecorder()
	routes.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rr.Code)
}

func TestSafeAttachmentDisposition(t *testing.T) {
	tests := []struct {
		name         string
		contentType  string
		filename     string
		wantMedia    string
		wantDispPref string
	}{
		{
			name:         "PNG inline",
			contentType:  "image/png",
			filename:     "photo.png",
			wantMedia:    "image/png",
			wantDispPref: "inline;",
		},
		{
			name:         "PDF inline",
			contentType:  "application/pdf; charset=binary",
			filename:     "invoice.pdf",
			wantMedia:    "application/pdf",
			wantDispPref: "inline;",
		},
		{
			name:         "HTML forced attachment",
			contentType:  "text/html; charset=utf-8",
			filename:     "page.html",
			wantMedia:    "text/html",
			wantDispPref: "attachment;",
		},
		{
			name:         "SVG forced attachment",
			contentType:  "image/svg+xml",
			filename:     "vector.svg",
			wantMedia:    "image/svg+xml",
			wantDispPref: "attachment;",
		},
		{
			name:         "invalid content type falls back to octet-stream attachment",
			contentType:  "not/a/valid;type=",
			filename:     "weird.bin",
			wantMedia:    "application/octet-stream",
			wantDispPref: "attachment;",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			media, disp := safeAttachmentDisposition(tc.contentType, tc.filename)
			assert.Equal(t, tc.wantMedia, media)
			assert.True(t, strings.HasPrefix(disp, tc.wantDispPref), "got disposition %q", disp)
		})
	}
}

type stubAttachmentDB struct {
	db.WebDB
	att *models.EmailAttachment
}

func (s *stubAttachmentDB) GetAttachmentByIDForUser(_ context.Context, _, _ uuid.UUID) (*models.EmailAttachment, error) {
	return s.att, nil
}

type stubAttachmentStorage struct {
	data []byte
}

func (s *stubAttachmentStorage) Save(_ context.Context, _ string, _ io.Reader) error { return nil }
func (s *stubAttachmentStorage) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.data)), nil
}
func (s *stubAttachmentStorage) Delete(_ context.Context, _ string) error         { return nil }
func (s *stubAttachmentStorage) Exists(_ context.Context, _ string) (bool, error) { return true, nil }

func TestHandleAttachmentDownloadHeaders(t *testing.T) {
	user := &models.User{ID: uuid.Must(uuid.NewV7()), Username: "alice", IsActive: true}

	tests := []struct {
		name         string
		contentType  string
		filename     string
		wantMedia    string
		wantDispPref string
	}{
		{
			name:         "image/png served inline with sandbox CSP and nosniff",
			contentType:  "image/png",
			filename:     "cat.png",
			wantMedia:    "image/png",
			wantDispPref: "inline;",
		},
		{
			name:         "text/html forced to attachment with sandbox CSP and nosniff",
			contentType:  "text/html; charset=utf-8",
			filename:     "xss.html",
			wantMedia:    "text/html",
			wantDispPref: "attachment;",
		},
		{
			name:         "image/svg+xml forced to attachment with sandbox CSP and nosniff",
			contentType:  "image/svg+xml",
			filename:     "xss.svg",
			wantMedia:    "image/svg+xml",
			wantDispPref: "attachment;",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			attID := uuid.Must(uuid.NewV7())
			s := &Server{
				ServerConfig: ServerConfig{
					DB: &stubAttachmentDB{
						att: &models.EmailAttachment{
							ID:          attID,
							Filename:    tc.filename,
							ContentType: tc.contentType,
							StorageKey:  "attachments/test.bin",
						},
					},
					Storage: &stubAttachmentStorage{data: []byte("payload")},
					Mail:    mail.NewService(nil, nil, "none", nil),
				},
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			}

			req := httptest.NewRequest(http.MethodGet, "/attachment/"+attID.String(), nil)
			req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, user))
			req = withChiParams(req, map[string]string{"attachmentID": attID.String()})

			rr := httptest.NewRecorder()
			s.handleAttachmentDownload(rr, req)

			assert.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, tc.wantMedia, rr.Header().Get("Content-Type"))
			assert.True(t, strings.HasPrefix(rr.Header().Get("Content-Disposition"), tc.wantDispPref), "got Content-Disposition %q", rr.Header().Get("Content-Disposition"))
			assert.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, "default-src 'none'; sandbox", rr.Header().Get("Content-Security-Policy"))
			assert.Equal(t, "payload", rr.Body.String())
		})
	}
}
