package db

import (
	"context"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

type PurgeDB interface {
	GetEmailsForPurge(ctx context.Context, deletedBefore time.Time) ([]models.Email, error)
	GetAttachmentStorageKeysByEmailID(ctx context.Context, emailID uuid.UUID) ([]string, error)
	MarkEmailPurged(ctx context.Context, emailID uuid.UUID) error
}

func (db *DB) GetEmailsForPurge(ctx context.Context, deletedBefore time.Time) ([]models.Email, error) {
	var emails []models.Email
	err := db.SelectContext(ctx, &emails, db.Rebind(`
		SELECT id, mailbox_id, storage_key
		FROM email
		WHERE status = 'DELETED'
		  AND purged_datetime IS NULL
		  AND update_datetime < ?
	`), deletedBefore.UTC())
	return emails, err
}

func (db *DB) GetAttachmentStorageKeysByEmailID(ctx context.Context, emailID uuid.UUID) ([]string, error) {
	var keys []string
	err := db.SelectContext(ctx, &keys, db.Rebind(`
		SELECT storage_key FROM email_attachment WHERE email_id = ?
	`), emailID)
	return keys, err
}

func (db *DB) MarkEmailPurged(ctx context.Context, emailID uuid.UUID) error {
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email SET purged_datetime = ?, update_datetime = ? WHERE id = ?
	`), now, now, emailID)
	return err
}
