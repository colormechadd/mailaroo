package mail

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

type stubRepo struct {
	threads     []*models.Thread
	emails      []*models.Email
	attachments []*models.EmailAttachment
}

func (r *stubRepo) FindThreadIDByMessageIDs(ctx context.Context, mailboxID uuid.UUID, messageIDs []string) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func (r *stubRepo) CreateThread(ctx context.Context, thread *models.Thread) error {
	r.threads = append(r.threads, thread)
	return nil
}

func (r *stubRepo) CreateEmail(ctx context.Context, email *models.Email) error {
	r.emails = append(r.emails, email)
	return nil
}

func (r *stubRepo) CreateAttachment(ctx context.Context, att *models.EmailAttachment) error {
	r.attachments = append(r.attachments, att)
	return nil
}

type memStorage struct {
	files map[string][]byte
}

func newMemStorage() *memStorage {
	return &memStorage{files: make(map[string][]byte)}
}

func (s *memStorage) Save(ctx context.Context, key string, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.files[key] = b
	return nil
}

func (s *memStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	b, ok := s.files[key]
	if !ok {
		return nil, fmt.Errorf("not found: %s", key)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (s *memStorage) Delete(ctx context.Context, key string) error {
	delete(s.files, key)
	return nil
}

func (s *memStorage) Exists(ctx context.Context, key string) (bool, error) {
	_, ok := s.files[key]
	return ok, nil
}

func TestEmailPolicy_StripsDataSchemeLinksAllowsDataURIImages(t *testing.T) {
	p := newEmailPolicy()

	// Valid 1x1 transparent PNG in base64.
	pngDataURI := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="

	input := fmt.Sprintf(
		`<p><a href="data:text/html,<script>alert(1)</script>">Click me</a>`+
			`<a href="https://example.com/ok">Safe link</a>`+
			`<a href="mailto:user@example.com">Mail</a>`+
			`<img src="%s" alt="inline">`+
			`<img src="cid:part1@example.com" alt="cid">`+
			`<img src="https://example.com/pic.png" alt="http"></p>`,
		pngDataURI,
	)

	got := p.Sanitize(input)

	if strings.Contains(got, "data:text/html") {
		t.Fatalf("expected data:text/html link to be stripped, got: %s", got)
	}
	if !strings.Contains(got, `href="https://example.com/ok"`) {
		t.Errorf("expected https link to be preserved, got: %s", got)
	}
	if !strings.Contains(got, `href="mailto:user@example.com"`) {
		t.Errorf("expected mailto link to be preserved, got: %s", got)
	}
	if !strings.Contains(got, `src="`+pngDataURI+`"`) {
		t.Errorf("expected inline data-URI image to be preserved, got: %s", got)
	}
	if !strings.Contains(got, `src="cid:part1@example.com"`) {
		t.Errorf("expected cid image to be preserved, got: %s", got)
	}
	if !strings.Contains(got, `src="https://example.com/pic.png"`) {
		t.Errorf("expected https image to be preserved, got: %s", got)
	}
}

func TestPersist_AttachmentKeyExcludesFilenameAndTraversal(t *testing.T) {
	repo := &stubRepo{}
	store := newMemStorage()
	svc := NewService(repo, store, "none", nil)

	mailboxID := uuid.New()
	emailID := uuid.New()

	rawMsg := strings.Join([]string{
		"From: sender@example.com",
		"To: rcpt@example.com",
		"Subject: Attachment test",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="BOUND"`,
		"",
		"--BOUND",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello body",
		"--BOUND",
		"Content-Type: application/octet-stream",
		`Content-Disposition: attachment; filename="../../etc/passwd"`,
		"",
		"fake-attachment-bytes",
		"--BOUND--",
		"",
	}, "\r\n")

	_, err := svc.Persist(context.Background(), PersistOptions{
		EmailID:    emailID,
		MailboxID:  mailboxID,
		RawMessage: []byte(rawMsg),
	})
	if err != nil {
		t.Fatalf("Persist failed: %v", err)
	}

	if len(repo.attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(repo.attachments))
	}

	att := repo.attachments[0]
	expectedKey := fmt.Sprintf("%s/%s/attachments/%s", mailboxID, emailID, att.ID)
	if att.StorageKey != expectedKey {
		t.Errorf("expected attachment storage key %q, got %q", expectedKey, att.StorageKey)
	}
	if strings.Contains(att.StorageKey, "..") {
		t.Errorf("attachment storage key must not contain '..': %q", att.StorageKey)
	}
	if strings.Contains(att.StorageKey, "passwd") || strings.Contains(att.StorageKey, "etc") {
		t.Errorf("attachment storage key must not contain raw filename: %q", att.StorageKey)
	}
	if att.Filename != "../../etc/passwd" {
		t.Errorf("expected original filename preserved in metadata, got %q", att.Filename)
	}

	for key := range store.files {
		if strings.Contains(key, "..") || strings.Contains(key, "passwd") {
			t.Errorf("stored object key contains unsafe filename/traversal: %q", key)
		}
	}
	if _, ok := store.files[expectedKey]; !ok {
		t.Errorf("expected attachment to be stored at %q", expectedKey)
	}
}
