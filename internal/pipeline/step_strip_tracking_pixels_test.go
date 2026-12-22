package pipeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/colormechadd/mailaroo/internal/mail"
	gomail "github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// rawHTMLMIME wraps an HTML body in a minimal text/html MIME message.
func rawHTMLMIME(body string) []byte {
	return []byte("MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + body)
}

// rawPlainMIME wraps a plain text body in a minimal text/plain MIME message.
func rawPlainMIME(body string) []byte {
	return []byte("MIME-Version: 1.0\r\nContent-Type: text/plain\r\n\r\n" + body)
}

func newIngestionCtx(raw []byte) *IngestionContext {
	return &IngestionContext{
		ID:              uuid.New(),
		EmailID:         uuid.New(),
		TargetMailboxID: uuid.New(),
		RawMessage:      raw,
	}
}

// pipelineWithStorage returns a Pipeline wired up with a mail.Service backed by
// the given MockStorage (compression "none" so keys have no suffix).
func pipelineWithStorage(s *MockStorage) *Pipeline {
	mailSvc := mail.NewService(nil, s, "none", nil)
	return &Pipeline{logger: slog.With("service", "pipeline"), mail: mailSvc}
}

// originalEmailKey returns the expected storage key for the original email archive.
func originalEmailKey(ictx *IngestionContext) string {
	return fmt.Sprintf("%s/%s/original.eml", ictx.TargetMailboxID, ictx.EmailID)
}

// expectOriginalEmailSave configures mockStorage to expect one Save call for
// the original email archive and return nil (success).
func expectOriginalEmailSave(t *testing.T, s *MockStorage, ictx *IngestionContext) {
	t.Helper()
	s.On("Save", mock.Anything, originalEmailKey(ictx), mock.Anything).Return(nil).Once()
}

func TestStripTrackingPixelsStep_PlainText(t *testing.T) {
	raw := rawPlainMIME("Hello World")
	ictx := newIngestionCtx(raw)

	status, details, err := StripTrackingPixels(context.Background(), &Pipeline{}, ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusSkipped, status)
	assert.Equal(t, raw, ictx.RawMessage, "plain text message should be unchanged")
	assert.Equal(t, 0, details.(map[string]any)["removed"])
}

func TestStripTrackingPixelsStep_HTMLNoPixels(t *testing.T) {
	raw := rawHTMLMIME(`<html><body><img src="https://example.com/banner.png" width="600" height="300"></body></html>`)
	ictx := newIngestionCtx(raw)

	status, details, err := StripTrackingPixels(context.Background(), &Pipeline{}, ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusSkipped, status)
	assert.Equal(t, 0, details.(map[string]any)["removed"])
}

func TestStripTrackingPixelsStep_DimensionPixel(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(`<html><body><img src="https://ex.com/t.gif" width="1" height="1"><p>Hello</p></body></html>`)
	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)
	original := string(ictx.RawMessage)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)
	assert.NotEqual(t, original, string(ictx.RawMessage), "raw message should be rebuilt without the pixel")
	assert.NotContains(t, string(ictx.RawMessage), "ex.com/t.gif")

	m := details.(map[string]any)
	assert.Equal(t, 1, m["removed"])
	assert.Equal(t, originalEmailKey(ictx), m["original_key"])
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_StyleDimensionPixel(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(`<html><body><img src="https://ex.com/t.gif" style="width:1px;height:1px;"></body></html>`)
	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)
	assert.NotContains(t, string(ictx.RawMessage), "ex.com/t.gif")
	m := details.(map[string]any)
	assert.Equal(t, 1, m["removed"])
	assert.NotEmpty(t, m["original_key"])
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_DomainBlocklist(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(`<html><body><img src="https://sendgrid.net/open.gif" width="100" height="100"></body></html>`)
	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)
	assert.NotContains(t, string(ictx.RawMessage), "sendgrid.net")
	assert.Equal(t, 1, details.(map[string]any)["removed"])
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_PreservesNonTrackingContent(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(
		`<html><body>` +
			`<img src="https://ex.com/t.gif" width="1" height="1">` +
			`<p>Important content</p>` +
			`<img src="https://ex.com/banner.png" width="600" height="300">` +
			`</body></html>`,
	)
	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)

	rebuilt := string(ictx.RawMessage)
	assert.NotContains(t, rebuilt, "t.gif", "tracking pixel should be removed")
	assert.Contains(t, rebuilt, "Important content", "body text should be preserved")
	assert.Contains(t, rebuilt, "banner.png", "normal image should be preserved")
	assert.Equal(t, 1, details.(map[string]any)["removed"])
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_MultiplePixels(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(
		`<html><body>` +
			`<img src="https://ex.com/a.gif" width="1" height="1">` +
			`<img src="https://sendgrid.net/b.gif" width="100" height="100">` +
			`<p>Content</p>` +
			`</body></html>`,
	)
	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)

	rebuilt := string(ictx.RawMessage)
	assert.NotContains(t, rebuilt, "a.gif")
	assert.NotContains(t, rebuilt, "sendgrid.net")
	assert.Contains(t, rebuilt, "Content")

	m := details.(map[string]any)
	assert.Equal(t, 2, m["removed"])
	assert.Len(t, m["pixels"], 2)
	assert.NotEmpty(t, m["original_key"])
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_StorageFailureIsNonFatal(t *testing.T) {
	mockStorage := new(MockStorage)
	raw := rawHTMLMIME(`<html><body><img src="https://ex.com/t.gif" width="1" height="1"></body></html>`)
	ictx := newIngestionCtx(raw)
	// Storage fails — the pixel should still be stripped.
	mockStorage.On("Save", mock.Anything, mock.Anything, mock.Anything).
		Return(assert.AnError).Once()

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)

	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)
	assert.NotContains(t, string(ictx.RawMessage), "ex.com/t.gif", "pixel should still be stripped")
	m := details.(map[string]any)
	assert.Equal(t, 1, m["removed"])
	assert.Empty(t, m["original_key"], "key should be empty when storage failed")
	mockStorage.AssertExpectations(t)
}

func TestStripTrackingPixelsStep_MultipartAlternativeBase64HTML(t *testing.T) {
	mockStorage := new(MockStorage)
	htmlBody := `<html><body><p>Hello UTF-8 world — café!</p><img src="https://tracker.example/pixel.gif" width="1" height="1"><img src="https://example.com/photo.jpg" width="400" height="300"></body></html>`
	encodedHTML := base64.StdEncoding.EncodeToString([]byte(htmlBody))

	raw := []byte(
		"From: Sender <sender@example.com>\r\n" +
			"To: Recipient <rcpt@example.com>\r\n" +
			"Subject: Multipart Base64 Test\r\n" +
			"Message-ID: <msg-123@example.com>\r\n" +
			"In-Reply-To: <parent-1@example.com>\r\n" +
			"References: <parent-1@example.com>\r\n" +
			"List-Unsubscribe: <mailto:unsub@example.com>\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: multipart/alternative; boundary=\"alt-boundary\"\r\n\r\n" +
			"--alt-boundary\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
			"Hello plain text world!\r\n" +
			"--alt-boundary\r\n" +
			"Content-Type: text/html; charset=utf-8\r\n" +
			"Content-Transfer-Encoding: base64\r\n\r\n" +
			encodedHTML + "\r\n" +
			"--alt-boundary--\r\n",
	)

	ictx := newIngestionCtx(raw)
	expectOriginalEmailSave(t, mockStorage, ictx)

	status, details, err := StripTrackingPixels(context.Background(), pipelineWithStorage(mockStorage), ictx)
	require.NoError(t, err)
	assert.Equal(t, StatusPass, status)
	assert.Equal(t, 1, details.(map[string]any)["removed"])
	mockStorage.AssertExpectations(t)

	// Re-read the rebuilt message with gomail.CreateReader to verify clean MIME structure.
	mr, err := gomail.CreateReader(bytes.NewReader(ictx.RawMessage))
	require.NoError(t, err)
	defer mr.Close()

	subj, err := mr.Header.Subject()
	require.NoError(t, err)
	assert.Equal(t, "Multipart Base64 Test", subj)
	assert.Equal(t, "<parent-1@example.com>", mr.Header.Get("In-Reply-To"))
	assert.Equal(t, "<parent-1@example.com>", mr.Header.Get("References"))
	assert.Equal(t, "<mailto:unsub@example.com>", mr.Header.Get("List-Unsubscribe"))

	var gotPlain, gotHTML string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(part.Body)
		require.NoError(t, err)

		ih, ok := part.Header.(*gomail.InlineHeader)
		require.True(t, ok, "expected inline part")
		ct, _, err := ih.ContentType()
		require.NoError(t, err)
		switch ct {
		case "text/plain":
			gotPlain = string(b)
		case "text/html":
			gotHTML = string(b)
		}
	}

	assert.Equal(t, "Hello plain text world!", gotPlain)
	assert.Contains(t, gotHTML, "Hello UTF-8 world — café!")
	assert.Contains(t, gotHTML, "https://example.com/photo.jpg")
	assert.NotContains(t, gotHTML, "tracker.example/pixel.gif")
}
