package trashpurge

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

type mockPurgeDB struct {
	emails      []models.Email
	attachments map[uuid.UUID][]string
	purged      []uuid.UUID
}

func (m *mockPurgeDB) GetEmailsForPurge(_ context.Context, _ time.Time) ([]models.Email, error) {
	return m.emails, nil
}

func (m *mockPurgeDB) GetAttachmentStorageKeysByEmailID(_ context.Context, emailID uuid.UUID) ([]string, error) {
	return m.attachments[emailID], nil
}

func (m *mockPurgeDB) MarkEmailPurged(_ context.Context, emailID uuid.UUID) error {
	m.purged = append(m.purged, emailID)
	return nil
}

type mockStorage struct {
	existing map[string]bool
	deleted  []string
}

func (s *mockStorage) Save(_ context.Context, _ string, _ io.Reader) error {
	return nil
}

func (s *mockStorage) Get(_ context.Context, _ string) (io.ReadCloser, error) {
	return nil, nil
}

func (s *mockStorage) Delete(_ context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	delete(s.existing, key)
	return nil
}

func (s *mockStorage) Exists(_ context.Context, key string) (bool, error) {
	return s.existing[key], nil
}

func TestRun_DeletesProcessedOriginalAndAttachments(t *testing.T) {
	emailID := uuid.New()
	processedKey := "mail/user/msg1/processed.eml.zst"
	originalKey := "mail/user/msg1/original.eml.zst"
	attKey := "mail/user/msg1/attachments/file.pdf.zst"

	mockDB := &mockPurgeDB{
		emails: []models.Email{
			{ID: emailID, StorageKey: processedKey},
		},
		attachments: map[uuid.UUID][]string{
			emailID: {attKey},
		},
	}
	store := &mockStorage{
		existing: map[string]bool{
			processedKey: true,
			originalKey:  true,
			attKey:       true,
		},
	}

	Run(mockDB, store)

	wantDeleted := []string{processedKey, originalKey, attKey}
	if !slices.Equal(store.deleted, wantDeleted) {
		t.Fatalf("deleted keys = %v, want %v", store.deleted, wantDeleted)
	}
	if !slices.Equal(mockDB.purged, []uuid.UUID{emailID}) {
		t.Fatalf("purged IDs = %v, want [%v]", mockDB.purged, emailID)
	}
}

func TestRun_MissingOriginalDoesNotFailPurge(t *testing.T) {
	emailID := uuid.New()
	processedKey := "mail/user/msg2/processed.eml.zst"
	attKey := "mail/user/msg2/attachments/doc.txt.zst"

	mockDB := &mockPurgeDB{
		emails: []models.Email{
			{ID: emailID, StorageKey: processedKey},
		},
		attachments: map[uuid.UUID][]string{
			emailID: {attKey},
		},
	}
	store := &mockStorage{
		existing: map[string]bool{
			processedKey: true,
			attKey:       true,
		},
	}

	Run(mockDB, store)

	wantDeleted := []string{processedKey, attKey}
	if !slices.Equal(store.deleted, wantDeleted) {
		t.Fatalf("deleted keys = %v, want %v", store.deleted, wantDeleted)
	}
	if !slices.Equal(mockDB.purged, []uuid.UUID{emailID}) {
		t.Fatalf("purged IDs = %v, want [%v]", mockDB.purged, emailID)
	}
}
