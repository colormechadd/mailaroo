package web

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBulkWebDB struct {
	db.WebDB
	session          *models.WebmailSession
	user             *models.User
	mailbox          models.Mailbox
	emails           []models.Email
	statusCalls      []models.EmailStatus
	permIDs          []uuid.UUID
	permKeys         []string
	emptyTrashCalled int
	emptyTrashKeys   []string
}

func (s *stubBulkWebDB) GetWebmailSession(_ context.Context, token string) (*models.WebmailSession, error) {
	if s.session != nil && s.session.Token == token {
		return s.session, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubBulkWebDB) GetUserByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	if s.user != nil && s.user.ID == id {
		return s.user, nil
	}
	return nil, http.ErrNoCookie
}

func (s *stubBulkWebDB) GetMailboxesByUserID(_ context.Context, _ uuid.UUID) ([]models.Mailbox, error) {
	return []models.Mailbox{s.mailbox}, nil
}

func (s *stubBulkWebDB) CountEmailsByMailboxID(_ context.Context, _ uuid.UUID, _ string) (int, error) {
	return 0, nil
}

func (s *stubBulkWebDB) CountDraftsByMailboxID(_ context.Context, _, _ uuid.UUID) (int, error) {
	return 0, nil
}

func (s *stubBulkWebDB) BulkUpdateEmailStatus(_ context.Context, _ []uuid.UUID, _ uuid.UUID, status models.EmailStatus) error {
	s.statusCalls = append(s.statusCalls, status)
	return nil
}

func (s *stubBulkWebDB) BulkPermanentlyDeleteEmails(_ context.Context, ids []uuid.UUID, _, _ uuid.UUID) ([]string, error) {
	s.permIDs = append(s.permIDs, ids...)
	return s.permKeys, nil
}

func (s *stubBulkWebDB) EmptyTrash(_ context.Context, _, _ uuid.UUID) ([]string, error) {
	s.emptyTrashCalled++
	s.emails = nil
	return s.emptyTrashKeys, nil
}

func (s *stubBulkWebDB) SearchEmails(_ context.Context, _, _ uuid.UUID, _ db.EmailFilter, _ int, _ *time.Time, _ *uuid.UUID) ([]models.Email, error) {
	return s.emails, nil
}

func (s *stubBulkWebDB) ListContacts(_ context.Context, _ uuid.UUID) ([]models.Contact, error) {
	return nil, nil
}

func (s *stubBulkWebDB) CountEmailsByCategory(_ context.Context, _, _ uuid.UUID, _ string) (map[string]int, error) {
	return map[string]int{}, nil
}

type trackingMemStorage struct {
	blobs   map[string]bool
	deleted []string
}

func (m *trackingMemStorage) Save(_ context.Context, key string, r io.Reader) error {
	_, _ = io.Copy(io.Discard, r)
	m.blobs[key] = true
	return nil
}

func (m *trackingMemStorage) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func (m *trackingMemStorage) Delete(_ context.Context, key string) error {
	delete(m.blobs, key)
	m.deleted = append(m.deleted, key)
	return nil
}

func (m *trackingMemStorage) Exists(_ context.Context, key string) (bool, error) {
	return m.blobs[key], nil
}

func newBulkTestServer(t *testing.T, permKeys []string, existingBlobs map[string]bool) (*Server, *stubBulkWebDB, *trackingMemStorage, *http.Cookie) {
	t.Helper()
	userID := uuid.New()
	mbID := uuid.New()
	token := "bulk-test-session"

	stubDB := &stubBulkWebDB{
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
		permKeys: permKeys,
	}

	store := &trackingMemStorage{blobs: existingBlobs}
	csrfKey := base64.StdEncoding.EncodeToString([]byte("01234567890123456789012345678901"))
	var cfg config.Config
	cfg.Web.CSRFAuthKey = csrfKey
	srv := NewServer(ServerConfig{
		Config:  cfg,
		DB:      stubDB,
		Storage: store,
	})
	t.Cleanup(srv.Close)

	cookie := &http.Cookie{Name: "mailaroo_session", Value: token}
	return srv, stubDB, store, cookie
}

func TestBulkDeleteInTrashPermanentlyDeletes(t *testing.T) {
	emailID := uuid.New()
	processedKey := "mb/e1/processed.eml.zst"
	originalKey := "mb/e1/original.eml.zst"
	attKey := "mb/e1/att1.zst"

	for _, action := range []string{"permanent-delete", "delete"} {
		t.Run("action="+action, func(t *testing.T) {
			blobs := map[string]bool{
				processedKey: true,
				originalKey:  true,
				attKey:       true,
			}
			srv, stubDB, store, cookie := newBulkTestServer(t, []string{processedKey, attKey}, blobs)
			handler := srv.Routes()

			// Grab CSRF cookie/token via GET /mailbox/{id}?filter=deleted
			getReq := httptest.NewRequest(http.MethodGet, "/mailbox/"+stubDB.mailbox.ID.String()+"?filter=deleted", nil)
			getReq.AddCookie(cookie)
			getRec := httptest.NewRecorder()
			handler.ServeHTTP(getRec, getReq)
			require.Equal(t, http.StatusOK, getRec.Code)
			assert.Contains(t, getRec.Body.String(), "Delete Permanently")
			assert.Contains(t, getRec.Body.String(), "permanent-delete")

			var csrfCookie *http.Cookie
			for _, c := range getRec.Result().Cookies() {
				if strings.Contains(c.Name, "csrf") {
					csrfCookie = c
				}
			}
			require.NotNil(t, csrfCookie)
			csrfToken := extractMetaCSRF(t, getRec.Body.String())

			form := url.Values{
				"ids":    {emailID.String()},
				"action": {action},
			}
			postReq := httptest.NewRequest(http.MethodPost, "/mailbox/"+stubDB.mailbox.ID.String()+"/bulk?filter=deleted", strings.NewReader(form.Encode()))
			postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			postReq.Header.Set("HX-Request", "true")
			postReq.Header.Set("X-CSRF-Token", csrfToken)
			postReq.Header.Set("Referer", "https://example.com/")
			postReq.AddCookie(cookie)
			postReq.AddCookie(csrfCookie)

			postRec := httptest.NewRecorder()
			handler.ServeHTTP(postRec, postReq)

			require.Equal(t, http.StatusOK, postRec.Code)
			assert.Equal(t, []uuid.UUID{emailID}, stubDB.permIDs)
			assert.Empty(t, stubDB.statusCalls)
			assert.ElementsMatch(t, []string{processedKey, originalKey, attKey}, store.deleted)
			assert.Contains(t, postRec.Header().Get("HX-Trigger"), "Permanently deleted")
		})
	}
}

func TestBulkDeleteInInboxSoftDeletes(t *testing.T) {
	emailID := uuid.New()
	srv, stubDB, store, cookie := newBulkTestServer(t, nil, map[string]bool{})
	handler := srv.Routes()

	getReq := httptest.NewRequest(http.MethodGet, "/mailbox/"+stubDB.mailbox.ID.String()+"?filter=mail", nil)
	getReq.AddCookie(cookie)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.NotContains(t, getRec.Body.String(), "Delete Permanently")

	var csrfCookie *http.Cookie
	for _, c := range getRec.Result().Cookies() {
		if strings.Contains(c.Name, "csrf") {
			csrfCookie = c
		}
	}
	require.NotNil(t, csrfCookie)
	csrfToken := extractMetaCSRF(t, getRec.Body.String())

	form := url.Values{
		"ids":    {emailID.String()},
		"action": {"delete"},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/mailbox/"+stubDB.mailbox.ID.String()+"/bulk?filter=mail", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.Header.Set("HX-Request", "true")
	postReq.Header.Set("X-CSRF-Token", csrfToken)
	postReq.Header.Set("Referer", "https://example.com/")
	postReq.AddCookie(cookie)
	postReq.AddCookie(csrfCookie)

	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)

	require.Equal(t, http.StatusOK, postRec.Code)
	assert.Equal(t, []models.EmailStatus{models.StatusDeleted}, stubDB.statusCalls)
	assert.Empty(t, stubDB.permIDs)
	assert.Empty(t, store.deleted)
}

func TestEmptyTrashHandlerAndButton(t *testing.T) {
	processedKey := "mb/t1/processed.eml.zst"
	originalKey := "mb/t1/original.eml.zst"
	attKey := "mb/t1/att1.zst"

	blobs := map[string]bool{
		processedKey: true,
		originalKey:  true,
		attKey:       true,
	}
	srv, stubDB, store, cookie := newBulkTestServer(t, nil, blobs)
	stubDB.emptyTrashKeys = []string{processedKey, attKey}
	stubDB.emails = []models.Email{
		{
			ID:              uuid.New(),
			MailboxID:       stubDB.mailbox.ID,
			Subject:         "Old spam",
			FromAddress:     "spam@example.com",
			ToAddress:       "alice@example.com",
			ReceiveDatetime: time.Now().UTC(),
			Status:          models.StatusDeleted,
		},
	}
	handler := srv.Routes()

	// Trash with emails shows Empty Trash button and loading indicator wiring
	getReq := httptest.NewRequest(http.MethodGet, "/mailbox/"+stubDB.mailbox.ID.String()+"?filter=deleted", nil)
	getReq.AddCookie(cookie)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), "Empty Trash")
	assert.Contains(t, getRec.Body.String(), "/empty-trash")
	assert.Contains(t, getRec.Body.String(), `hx-indicator="#empty-trash-btn, #empty-trash-overlay"`)
	assert.Contains(t, getRec.Body.String(), `hx-disabled-elt="this"`)
	assert.Contains(t, getRec.Body.String(), `id="empty-trash-overlay"`)
	assert.Contains(t, getRec.Body.String(), "Emptying...")

	var csrfCookie *http.Cookie
	for _, c := range getRec.Result().Cookies() {
		if strings.Contains(c.Name, "csrf") {
			csrfCookie = c
		}
	}
	require.NotNil(t, csrfCookie)
	csrfToken := extractMetaCSRF(t, getRec.Body.String())

	// POST /mailbox/{id}/empty-trash empties trash, deletes blobs, hides button & renders empty Trash state
	postReq := httptest.NewRequest(http.MethodPost, "/mailbox/"+stubDB.mailbox.ID.String()+"/empty-trash", nil)
	postReq.Header.Set("HX-Request", "true")
	postReq.Header.Set("X-CSRF-Token", csrfToken)
	postReq.Header.Set("Referer", "https://example.com/")
	postReq.AddCookie(cookie)
	postReq.AddCookie(csrfCookie)

	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)

	require.Equal(t, http.StatusOK, postRec.Code)
	assert.Equal(t, 1, stubDB.emptyTrashCalled)
	assert.ElementsMatch(t, []string{processedKey, originalKey, attKey}, store.deleted)
	assert.Contains(t, postRec.Header().Get("HX-Trigger"), "Trash emptied")
	assert.Contains(t, postRec.Body.String(), "Trash is empty")
	assert.NotContains(t, postRec.Body.String(), "Empty Trash")
	assert.NotContains(t, postRec.Body.String(), `id="empty-trash-overlay"`)
}

func extractMetaCSRF(t *testing.T, body string) string {
	t.Helper()
	const marker = `<meta name="csrf-token" content="`
	idx := strings.Index(body, marker)
	require.NotEqual(t, -1, idx, "csrf meta tag not found")
	rest := body[idx+len(marker):]
	end := strings.Index(rest, `"`)
	require.NotEqual(t, -1, end)
	return rest[:end]
}
