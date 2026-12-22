package db

import (
	"context"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

func (db *DB) CreateDraft(ctx context.Context, draft models.Draft) (*models.Draft, error) {
	id := draft.ID
	if id == uuid.Nil {
		id = uuid.Must(uuid.NewV7())
	}
	now := time.Now().UTC()

	var result models.Draft
	err := db.GetContext(ctx, &result, db.Rebind(`
		INSERT INTO draft (id, mailbox_id, user_id, sending_address_id, to_address, cc_address, bcc_address, subject, body, body_html, in_reply_to, "references", create_datetime, update_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, mailbox_id, user_id, sending_address_id, to_address, cc_address, bcc_address, subject, body, body_html, in_reply_to, "references", create_datetime, update_datetime
	`), id, draft.MailboxID, draft.UserID, draft.SendingAddressID, draft.ToAddress, draft.CcAddress, draft.BccAddress, draft.Subject, draft.Body, draft.BodyHTML, draft.InReplyTo, draft.References, now, now)
	return &result, err
}

func (db *DB) UpdateDraft(ctx context.Context, draft models.Draft) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE draft
		SET sending_address_id = ?, to_address = ?, cc_address = ?, bcc_address = ?,
		    subject = ?, body = ?, body_html = ?, in_reply_to = ?, "references" = ?,
		    update_datetime = ?
		WHERE id = ? AND user_id = ?
	`), draft.SendingAddressID, draft.ToAddress, draft.CcAddress, draft.BccAddress,
		draft.Subject, draft.Body, draft.BodyHTML, draft.InReplyTo, draft.References,
		time.Now().UTC(), draft.ID, draft.UserID)
	return err
}

func (db *DB) GetDraftByIDForUser(ctx context.Context, draftID, userID uuid.UUID) (*models.Draft, error) {
	var draft models.Draft
	err := db.GetContext(ctx, &draft, db.Rebind(`
		SELECT id, mailbox_id, user_id, sending_address_id, to_address, cc_address, bcc_address,
		       subject, body, body_html, in_reply_to, "references", create_datetime, update_datetime
		FROM draft
		WHERE id = ? AND user_id = ?
	`), draftID, userID)
	return &draft, err
}

func (db *DB) DeleteDraft(ctx context.Context, draftID, userID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM draft WHERE id = ? AND user_id = ?`), draftID, userID)
	return err
}

func (db *DB) GetDraftsByMailboxID(ctx context.Context, mailboxID, userID uuid.UUID) ([]models.Draft, error) {
	var drafts []models.Draft
	err := db.SelectContext(ctx, &drafts, db.Rebind(`
		SELECT id, mailbox_id, user_id, sending_address_id, to_address, cc_address, bcc_address,
		       subject, body, body_html, in_reply_to, "references", create_datetime, update_datetime
		FROM draft
		WHERE mailbox_id = ? AND user_id = ?
		ORDER BY update_datetime DESC
	`), mailboxID, userID)
	return drafts, err
}

func (db *DB) CountDraftsByMailboxID(ctx context.Context, mailboxID, userID uuid.UUID) (int, error) {
	var count int
	err := db.GetContext(ctx, &count, db.Rebind(`SELECT COUNT(*) FROM draft WHERE mailbox_id = ? AND user_id = ?`), mailboxID, userID)
	return count, err
}
