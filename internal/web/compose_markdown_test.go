package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubComposeWebDB struct {
	db.WebDB
	session     *models.WebmailSession
	user        *models.User
	mailbox     models.Mailbox
	sendingAddr models.SendingAddress
	savedDrafts []models.Draft
	draftByID   map[uuid.UUID]*models.Draft
	enqueued    []uuid.UUID
}

func (s *stubComposeWebDB) GetWebmailSession(_ context.Context, token string) (*models.WebmailSession, error) {
	if s.session != nil && s.session.Token == token {
		return s.session, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubComposeWebDB) GetUserByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	if s.user != nil && s.user.ID == id {
		return s.user, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubComposeWebDB) GetActiveSendingAddresses(_ context.Context, _ uuid.UUID) ([]models.SendingAddress, error) {
	return []models.SendingAddress{s.sendingAddr}, nil
}

func (s *stubComposeWebDB) GetSendingAddressByID(_ context.Context, id, _ uuid.UUID) (*models.SendingAddress, error) {
	if id == s.sendingAddr.ID {
		sa := s.sendingAddr
		return &sa, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubComposeWebDB) GetMailboxesByUserID(_ context.Context, _ uuid.UUID) ([]models.Mailbox, error) {
	return []models.Mailbox{s.mailbox}, nil
}

func (s *stubComposeWebDB) CountEmailsByMailboxID(_ context.Context, _ uuid.UUID, _ string) (int, error) {
	return 0, nil
}

func (s *stubComposeWebDB) CountDraftsByMailboxID(_ context.Context, _, _ uuid.UUID) (int, error) {
	return len(s.savedDrafts), nil
}

func (s *stubComposeWebDB) CreateDraft(_ context.Context, d models.Draft) (*models.Draft, error) {
	d.ID = uuid.New()
	s.savedDrafts = append(s.savedDrafts, d)
	if s.draftByID == nil {
		s.draftByID = map[uuid.UUID]*models.Draft{}
	}
	cp := d
	s.draftByID[d.ID] = &cp
	return &cp, nil
}

func (s *stubComposeWebDB) GetDraftByIDForUser(_ context.Context, id, _ uuid.UUID) (*models.Draft, error) {
	if d, ok := s.draftByID[id]; ok {
		return d, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubComposeWebDB) InsertOutboundJob(_ context.Context, emailID *uuid.UUID, _ string, _ []string, _ []byte) (*models.OutboundJob, error) {
	if emailID != nil {
		s.enqueued = append(s.enqueued, *emailID)
	}
	return &models.OutboundJob{ID: uuid.New()}, nil
}

type stubCaptureSender struct {
	lastMsg outbound.Message
}

func (s *stubCaptureSender) Send(_ string, _ []string, _ []byte) error { return nil }
func (s *stubCaptureSender) SendMessage(msg outbound.Message) ([]byte, error) {
	s.lastMsg = msg
	return nil, nil
}
func (s *stubCaptureSender) BuildMessage(msg outbound.Message) ([]byte, string, []string, error) {
	s.lastMsg = msg
	mta := outbound.NewMTA("mail.example.com", "", nil, false)
	return mta.BuildMessage(msg)
}

type stubMailRepo struct{}

func (r *stubMailRepo) FindThreadIDByMessageIDs(_ context.Context, _ uuid.UUID, _ []string) (uuid.UUID, error) {
	return uuid.Nil, nil
}
func (r *stubMailRepo) CreateThread(_ context.Context, _ *models.Thread) error          { return nil }
func (r *stubMailRepo) CreateEmail(_ context.Context, _ *models.Email) error            { return nil }
func (r *stubMailRepo) CreateAttachment(_ context.Context, _ *models.EmailAttachment) error { return nil }

type stubMemStorage struct{}

func (m *stubMemStorage) Save(_ context.Context, _ string, r io.Reader) error {
	_, _ = io.Copy(io.Discard, r)
	return nil
}
func (m *stubMemStorage) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}
func (m *stubMemStorage) Delete(_ context.Context, _ string) error          { return nil }
func (m *stubMemStorage) Exists(_ context.Context, _ string) (bool, error)  { return false, nil }

func newComposeTestServer(t *testing.T) (*Server, *stubComposeWebDB, *stubCaptureSender, *http.Cookie) {
	t.Helper()
	userID := uuid.New()
	mbID := uuid.New()
	saID := uuid.New()
	token := "compose-test-session"

	stubDB := &stubComposeWebDB{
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
		},
		mailbox: models.Mailbox{
			ID:   mbID,
			Name: "Inbox",
		},
		sendingAddr: models.SendingAddress{
			ID:        saID,
			UserID:    userID,
			MailboxID: mbID,
			Address:   "alice@example.com",
			IsActive:  true,
		},
	}

	sender := &stubCaptureSender{}
	mailSvc := mail.NewService(&stubMailRepo{}, &stubMemStorage{}, "none", nil)

	csrfKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("m"), 32))
	var cfg config.Config
	cfg.Web.CSRFAuthKey = csrfKey
	srv := NewServer(ServerConfig{
		Config: cfg,
		DB:     stubDB,
		Sender: sender,
		Mail:   mailSvc,
	})
	t.Cleanup(srv.Close)

	return srv, stubDB, sender, &http.Cookie{Name: "mailaroo_session", Value: token}
}

func TestMarkdownPreviewHandler(t *testing.T) {
	srv, _, _, _ := newComposeTestServer(t)

	form := url.Values{}
	form.Set("markdown", "## Hello\n\n**Bold** and <script>bad()</script>")
	req := httptest.NewRequest(http.MethodPost, "/compose/markdown-preview", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	srv.handleMarkdownPreview(rr, req)
	assert.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, "<h2")
	assert.Contains(t, body, "<strong>Bold</strong>")
	assert.NotContains(t, body, "<script>")
}

func TestMarkdownDraftSaveAndResume(t *testing.T) {
	srv, stubDB, _, _ := newComposeTestServer(t)

	mdSource := "# Weekly Update\n\n- Shipped **Markdown** composer"
	form := url.Values{}
	form.Set("from_id", stubDB.sendingAddr.ID.String())
	form.Set("to", "bob@example.com")
	form.Set("subject", "Update")
	form.Set("body_mode", "markdown")
	form.Set("body_markdown", mdSource)

	saveReq := httptest.NewRequest(http.MethodPost, "/draft", strings.NewReader(form.Encode()))
	saveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	saveReq = saveReq.WithContext(context.WithValue(saveReq.Context(), ctxKeyUser, stubDB.user))
	saveRR := httptest.NewRecorder()

	srv.handleDraftSave(saveRR, saveReq)
	require.Equal(t, http.StatusOK, saveRR.Code)
	require.Len(t, stubDB.savedDrafts, 1)

	saved := stubDB.savedDrafts[0]
	assert.Equal(t, mdSource, saved.Body)
	assert.Contains(t, saved.BodyHTML, "<strong>Markdown</strong>")

	// Resume the draft via GET /compose?draft=<id>
	resumeReq := httptest.NewRequest(http.MethodGet, "/compose?draft="+saved.ID.String(), nil)
	resumeReq = resumeReq.WithContext(context.WithValue(resumeReq.Context(), ctxKeyUser, stubDB.user))
	resumeRR := httptest.NewRecorder()

	srv.handleCompose(resumeRR, resumeReq)
	require.Equal(t, http.StatusOK, resumeRR.Code)
	htmlOut := html.UnescapeString(resumeRR.Body.String())
	assert.Contains(t, htmlOut, `initialMode: "markdown"`)
	assert.Contains(t, htmlOut, "# Weekly Update")
}

func TestMarkdownEmailSendSendsBothPlainAndHTML(t *testing.T) {
	srv, stubDB, sender, _ := newComposeTestServer(t)

	var bodyBuf bytes.Buffer
	writer := multipart.NewWriter(&bodyBuf)
	require.NoError(t, writer.WriteField("from_id", stubDB.sendingAddr.ID.String()))
	require.NoError(t, writer.WriteField("to", "bob@example.com"))
	require.NoError(t, writer.WriteField("subject", "Hello Markdown"))
	require.NoError(t, writer.WriteField("body_mode", "markdown"))
	require.NoError(t, writer.WriteField("body_markdown", "Hi **Bob**,\nCheck [Mailaroo](https://example.com)!"))
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/send", &bodyBuf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, stubDB.user))
	rr := httptest.NewRecorder()

	srv.handleEmailSend(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)

	assert.Equal(t, "Hi **Bob**,\nCheck [Mailaroo](https://example.com)!", sender.lastMsg.TextBody)
	assert.Contains(t, sender.lastMsg.HTMLBody, "<strong>Bob</strong>")
	assert.Contains(t, sender.lastMsg.HTMLBody, `href="https://example.com"`)
	assert.Len(t, stubDB.enqueued, 1)
}

func TestMarkdownEmailSendInlineImages(t *testing.T) {
	// Valid 1x1 transparent PNG
	validPNG, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	require.NoError(t, err)

	t.Run("attaches referenced inline PNG and skips unreferenced image", func(t *testing.T) {
		srv, stubDB, sender, _ := newComposeTestServer(t)

		var bodyBuf bytes.Buffer
		writer := multipart.NewWriter(&bodyBuf)
		require.NoError(t, writer.WriteField("from_id", stubDB.sendingAddr.ID.String()))
		require.NoError(t, writer.WriteField("to", "bob@example.com"))
		require.NoError(t, writer.WriteField("subject", "Photo"))
		require.NoError(t, writer.WriteField("body_mode", "markdown"))
		require.NoError(t, writer.WriteField("body_markdown", "Here is the photo:\n\n![Vacation](cid:img-1)"))

		// Referenced inline image
		require.NoError(t, writer.WriteField("inline_image_cids", "img-1"))
		part1, err := writer.CreateFormFile("inline_images", "vacation.png")
		require.NoError(t, err)
		_, err = part1.Write(validPNG)
		require.NoError(t, err)

		// Unreferenced inline image (user removed it from markdown before sending)
		require.NoError(t, writer.WriteField("inline_image_cids", "img-2"))
		part2, err := writer.CreateFormFile("inline_images", "unused.png")
		require.NoError(t, err)
		_, err = part2.Write(validPNG)
		require.NoError(t, err)

		require.NoError(t, writer.Close())

		req := httptest.NewRequest(http.MethodPost, "/send", &bodyBuf)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, stubDB.user))
		rr := httptest.NewRecorder()

		srv.handleEmailSend(rr, req)
		require.Equal(t, http.StatusSeeOther, rr.Code)

		require.Len(t, sender.lastMsg.InlineImages, 1)
		img := sender.lastMsg.InlineImages[0]
		assert.Equal(t, "vacation.png", img.Filename)
		assert.Equal(t, "image/png", img.ContentType)
		assert.True(t, strings.HasSuffix(img.ContentID, "@example.com"))
		assert.Contains(t, sender.lastMsg.HTMLBody, `src="cid:`+img.ContentID+`"`)
		assert.NotContains(t, sender.lastMsg.HTMLBody, `src="cid:img-1"`)
	})

	t.Run("rejects dangerous SVG uploaded as inline image", func(t *testing.T) {
		srv, stubDB, _, _ := newComposeTestServer(t)

		var bodyBuf bytes.Buffer
		writer := multipart.NewWriter(&bodyBuf)
		require.NoError(t, writer.WriteField("from_id", stubDB.sendingAddr.ID.String()))
		require.NoError(t, writer.WriteField("to", "bob@example.com"))
		require.NoError(t, writer.WriteField("subject", "Bad Image"))
		require.NoError(t, writer.WriteField("body_mode", "markdown"))
		require.NoError(t, writer.WriteField("body_markdown", "![xss](cid:img-1)"))
		require.NoError(t, writer.WriteField("inline_image_cids", "img-1"))
		part, err := writer.CreateFormFile("inline_images", "bad.svg")
		require.NoError(t, err)
		_, err = part.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		req := httptest.NewRequest(http.MethodPost, "/send", &bodyBuf)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, stubDB.user))
		rr := httptest.NewRecorder()

		srv.handleEmailSend(rr, req)
		assert.Equal(t, http.StatusBadRequest, rr.Code)
	})
}
