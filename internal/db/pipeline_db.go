package db

import (
	"context"
	"database/sql"
	"net"
	"regexp"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type PipelineDB interface {
	CreateIngestion(ctx context.Context, ingestion *models.Ingestion) error
	CreateIngestionStep(ctx context.Context, step *models.IngestionStep) error
	UpdateIngestionStatus(ctx context.Context, id uuid.UUID, status string) error
	IsBlockedByMailboxRules(ctx context.Context, mailboxID uuid.UUID, fromAddress string) (*models.MailboxBlockRule, error)
	CreateEmail(ctx context.Context, email *models.Email) error
	SetEmailStatus(ctx context.Context, id uuid.UUID, status models.EmailStatus) error
	CreateAttachment(ctx context.Context, attachment *models.EmailAttachment) error
	CreateThread(ctx context.Context, thread *models.Thread) error
	FindThreadIDByMessageIDs(ctx context.Context, mailboxID uuid.UUID, messageIDs []string) (uuid.UUID, error)
	UpdateOutboundJobFailed(ctx context.Context, id uuid.UUID, lastError string) error
	GetOutboundJobByID(ctx context.Context, id uuid.UUID) (*models.OutboundJob, error)
	InsertOutboundJobAttempt(ctx context.Context, jobID uuid.UUID, attemptNumber int, outcome string, serverResponse *string) error
	GetMailboxUserIDs(ctx context.Context, mailboxID uuid.UUID) ([]uuid.UUID, error)
	GetActiveFilterRulesForMailbox(ctx context.Context, mailboxID uuid.UUID) ([]*models.FilterRule, error)
	SetEmailFields(ctx context.Context, id uuid.UUID, isRead, isStar bool, status models.EmailStatus) error
	SetEmailCategory(ctx context.Context, id uuid.UUID, category models.Category) error
	IsIPBlocked(ctx context.Context, ip net.IP) (bool, error)
	AddIPBlock(ctx context.Context, ip net.IP, reason string, blockedUntil *time.Time) error
}

func (db *DB) CreateIngestion(ctx context.Context, ingestion *models.Ingestion) error {
	if ingestion.ID == uuid.Nil {
		ingestion.ID = uuid.Must(uuid.NewV7())
	}
	_, err := db.NamedExecContext(ctx, `
		INSERT INTO ingestion (id, message_id, from_address, to_address, status)
		VALUES (:id, :message_id, :from_address, :to_address, :status)
	`, ingestion)
	return err
}

func (db *DB) CreateIngestionStep(ctx context.Context, step *models.IngestionStep) error {
	if step.ID == uuid.Nil {
		step.ID = uuid.Must(uuid.NewV7())
	}
	var details any
	if len(step.Details) > 0 {
		details = string(step.Details)
	}
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO ingestion_step (id, ingestion_id, step_name, status, details, duration_ms, create_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`), step.ID, step.IngestionID, step.StepName, step.Status, details, step.DurationMS, time.Now().UTC())
	return err
}

func (db *DB) UpdateIngestionStatus(ctx context.Context, id uuid.UUID, status string) error {
	_, err := db.ExecContext(ctx, db.Rebind("UPDATE ingestion SET status = ?, update_datetime = ? WHERE id = ?"), status, time.Now().UTC(), id)
	return err
}

func (db *DB) CreateBlockRule(ctx context.Context, mailboxID uuid.UUID, userID uuid.UUID, addressPattern string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO mailbox_block_rule (id, mailbox_id, user_id, address_pattern)
		VALUES (?, ?, ?, ?)
		ON CONFLICT DO NOTHING
	`), uuid.Must(uuid.NewV7()), mailboxID, userID, addressPattern)
	return err
}

func (db *DB) ListBlockRules(ctx context.Context, mailboxID uuid.UUID) ([]*models.MailboxBlockRule, error) {
	var rules []*models.MailboxBlockRule
	err := db.SelectContext(ctx, &rules, db.Rebind(`
		SELECT r.id, r.mailbox_id, r.address_pattern, r.is_active, r.user_id, u.username
		FROM mailbox_block_rule r
		LEFT JOIN "user" u ON u.id = r.user_id
		WHERE r.mailbox_id = ?
		ORDER BY r.create_datetime DESC
	`), mailboxID)
	return rules, err
}

func (db *DB) DeleteBlockRule(ctx context.Context, ruleID, mailboxID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		DELETE FROM mailbox_block_rule WHERE id = ? AND mailbox_id = ?
	`), ruleID, mailboxID)
	return err
}

func (db *DB) IsBlockedByMailboxRules(ctx context.Context, mailboxID uuid.UUID, fromAddress string) (*models.MailboxBlockRule, error) {
	if db.IsSQLite() {
		return db.isBlockedByMailboxRulesSQLite(ctx, mailboxID, fromAddress)
	}

	var rule models.MailboxBlockRule
	err := db.GetContext(ctx, &rule, `
		SELECT id, mailbox_id, address_pattern, is_active, user_id
		FROM mailbox_block_rule
		WHERE mailbox_id = $1
		  AND is_active = TRUE
		  AND $2 ~* address_pattern
		LIMIT 1
	`, mailboxID, fromAddress)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rule, nil
}

func (db *DB) isBlockedByMailboxRulesSQLite(ctx context.Context, mailboxID uuid.UUID, fromAddress string) (*models.MailboxBlockRule, error) {
	var rules []models.MailboxBlockRule
	err := db.SelectContext(ctx, &rules, `
		SELECT id, mailbox_id, address_pattern, is_active, user_id
		FROM mailbox_block_rule
		WHERE mailbox_id = ?
		  AND is_active = TRUE
	`, mailboxID)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		re, err := regexp.Compile("(?i)" + rules[i].AddressPattern)
		if err != nil {
			continue
		}
		if re.MatchString(fromAddress) {
			return &rules[i], nil
		}
	}
	return nil, nil
}

func (db *DB) CreateEmail(ctx context.Context, email *models.Email) error {
	if email.ID == uuid.Nil {
		email.ID = uuid.Must(uuid.NewV7())
	}
	_, err := db.NamedExecContext(ctx, `
		INSERT INTO email (
			id, mailbox_id, thread_id, address_mapping_id, ingestion_id, message_id,
			in_reply_to, "references", subject, from_address, to_address,
			reply_to_address, storage_key, size, stored_size, receive_datetime, is_read, is_star,
			direction, status, sending_address_id, user_id, body_plain
		) VALUES (
			:id, :mailbox_id, :thread_id, :address_mapping_id, :ingestion_id, :message_id,
			:in_reply_to, :references, :subject, :from_address, :to_address,
			:reply_to_address, :storage_key, :size, :stored_size, :receive_datetime, :is_read, :is_star,
			:direction, :status, :sending_address_id, :user_id, :body_plain
		)
	`, email)
	return err
}

func (db *DB) SetEmailStatus(ctx context.Context, id uuid.UUID, status models.EmailStatus) error {
	_, err := db.ExecContext(ctx, db.Rebind("UPDATE email SET status = ?, update_datetime = ? WHERE id = ?"), status, time.Now().UTC(), id)
	return err
}

func (db *DB) CreateAttachment(ctx context.Context, attachment *models.EmailAttachment) error {
	if attachment.ID == uuid.Nil {
		attachment.ID = uuid.Must(uuid.NewV7())
	}
	_, err := db.NamedExecContext(ctx, `
		INSERT INTO email_attachment (
			id, email_id, filename, content_type, size, storage_key
		) VALUES (
			:id, :email_id, :filename, :content_type, :size, :storage_key
		)
	`, attachment)
	return err
}

func (db *DB) CreateThread(ctx context.Context, thread *models.Thread) error {
	if thread.ID == uuid.Nil {
		thread.ID = uuid.Must(uuid.NewV7())
	}
	_, err := db.NamedExecContext(ctx, `
		INSERT INTO thread (id, mailbox_id, subject)
		VALUES (:id, :mailbox_id, :subject)
	`, thread)
	return err
}

func (db *DB) FindThreadIDByMessageIDs(ctx context.Context, mailboxID uuid.UUID, messageIDs []string) (uuid.UUID, error) {
	if len(messageIDs) == 0 {
		return uuid.Nil, sql.ErrNoRows
	}

	var threadID uuid.UUID
	query, args, err := sqlx.In(`
		SELECT thread_id
		FROM email
		WHERE mailbox_id = ? AND message_id IN (?) AND thread_id IS NOT NULL
		LIMIT 1
	`, mailboxID, messageIDs)
	if err != nil {
		return uuid.Nil, err
	}

	query = db.Rebind(query)
	err = db.GetContext(ctx, &threadID, query, args...)
	return threadID, err
}

func (db *DB) GetMailboxUserIDs(ctx context.Context, mailboxID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := db.SelectContext(ctx, &ids, db.Rebind(`
		SELECT user_id FROM mailbox_user WHERE mailbox_id = ? AND is_active = TRUE
	`), mailboxID)
	return ids, err
}

func (db *DB) SetEmailCategory(ctx context.Context, id uuid.UUID, category models.Category) error {
	_, err := db.ExecContext(ctx, db.Rebind("UPDATE email SET category = ?, update_datetime = ? WHERE id = ?"), string(category), time.Now().UTC(), id)
	return err
}

func (db *DB) SetEmailFields(ctx context.Context, id uuid.UUID, isRead, isStar bool, status models.EmailStatus) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email SET is_read = ?, is_star = ?, status = ?, update_datetime = ?
		WHERE id = ?
	`), isRead, isStar, status, time.Now().UTC(), id)
	return err
}
