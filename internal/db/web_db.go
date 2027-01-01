package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// EmailFilter specifies criteria for SearchEmails. Zero values mean no constraint for that field.
type EmailFilter struct {
	View        string // mailbox view: "mail", "unread", "read", "starred", "quarantined", "deleted", "sent", "all"
	From        string // case-insensitive substring match on from_address
	To          string // case-insensitive substring match on to_address
	Participant string // case-insensitive substring match on from_address OR to_address
	Subject     string // case-insensitive substring match on subject
	Text        string // full-text search (tsvector on Postgres, FTS5 on SQLite)
	Category    string // exact match on category
}

type UserAuthStore interface {
	GetUserByUsername(ctx context.Context, username string) (*models.User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error)
	CreateWebmailSession(ctx context.Context, userID uuid.UUID, token string, remoteIP, userAgent string, expires time.Time) error
	GetWebmailSession(ctx context.Context, token string) (*models.WebmailSession, error)
	ExpireWebmailSession(ctx context.Context, token string) error
	ExpireAllWebmailSessionsForUser(ctx context.Context, userID uuid.UUID, exceptToken string) error
	ListActiveSessions(ctx context.Context, userID uuid.UUID) ([]models.WebmailSession, error)
	ExpireWebmailSessionByID(ctx context.Context, sessionID, userID uuid.UUID) error
	CreatePasswordReset(ctx context.Context, userID uuid.UUID, token string, expires time.Time) error
	GetPasswordResetByToken(ctx context.Context, token string) (*models.PasswordReset, error)
	DeletePasswordReset(ctx context.Context, token string) error
	DeletePasswordResetsForUser(ctx context.Context, userID uuid.UUID) error
	UpdateUserPassword(ctx context.Context, userID uuid.UUID, passwordHash string) error
	UpdateUserRecoveryEmail(ctx context.Context, userID uuid.UUID, email string) error
	CreateTOTPPending(ctx context.Context, userID uuid.UUID, token string, expires time.Time) error
	GetTOTPPendingByToken(ctx context.Context, token string) (*models.TOTPPending, error)
	ConsumeTOTPPending(ctx context.Context, token string) (*models.TOTPPending, error)
	IncrementTOTPPendingFailure(ctx context.Context, token string, maxAttempts int) (bool, error)
	DeleteTOTPPending(ctx context.Context, token string) error
	DeleteTOTPPendingForUser(ctx context.Context, userID uuid.UUID) error
	SaveTOTPSetup(ctx context.Context, userID uuid.UUID, secret string, hashedCodes []string) error
	DisableTOTP(ctx context.Context, userID uuid.UUID) error
	RecordTOTPStep(ctx context.Context, userID uuid.UUID, step int64) (bool, error)
	RemoveTOTPBackupCode(ctx context.Context, userID uuid.UUID, index int) error
	ConsumeTOTPBackupCode(ctx context.Context, userID uuid.UUID, matchedHash string) (bool, error)
	RegenerateTOTPBackupCodes(ctx context.Context, userID uuid.UUID, hashedCodes []string) error
	UpdateUserCustomCSS(ctx context.Context, userID uuid.UUID, css string) error
}

type MailboxStore interface {
	GetMailboxesByUserID(ctx context.Context, userID uuid.UUID) ([]models.Mailbox, error)
	GetMailboxUsers(ctx context.Context, mailboxID uuid.UUID) ([]models.User, error)
	CountEmailsByMailboxID(ctx context.Context, mailboxID uuid.UUID, filter string) (int, error)
	CountEmailsByCategory(ctx context.Context, mailboxID, userID uuid.UUID, view string) (map[string]int, error)
}

type EmailStore interface {
	SearchEmails(ctx context.Context, mailboxID, userID uuid.UUID, f EmailFilter, limit int, cursorTime *time.Time, cursorID *uuid.UUID) ([]models.Email, error)
	GetEmailByID(ctx context.Context, emailID uuid.UUID) (*models.Email, error)
	GetEmailByIDForUser(ctx context.Context, emailID, userID uuid.UUID) (*models.Email, error)
	GetAttachmentsByEmailID(ctx context.Context, emailID uuid.UUID) ([]models.EmailAttachment, error)
	GetAttachmentByIDForUser(ctx context.Context, attachmentID, userID uuid.UUID) (*models.EmailAttachment, error)
	GetIngestionStepsByEmailID(ctx context.Context, emailID, userID uuid.UUID) ([]models.IngestionStep, error)
	MarkEmailRead(ctx context.Context, emailID, userID uuid.UUID, read bool) error
	MarkEmailStarred(ctx context.Context, emailID, userID uuid.UUID, starred bool) error
	UpdateEmailStatus(ctx context.Context, emailID, userID uuid.UUID, status models.EmailStatus) error
	UpdateEmailCategory(ctx context.Context, emailID, userID uuid.UUID, category string) error
	BulkMarkEmailRead(ctx context.Context, ids []uuid.UUID, userID uuid.UUID, read bool) error
	BulkUpdateEmailStatus(ctx context.Context, ids []uuid.UUID, userID uuid.UUID, status models.EmailStatus) error
	BulkPermanentlyDeleteEmails(ctx context.Context, ids []uuid.UUID, mailboxID, userID uuid.UUID) ([]string, error)
	EmptyTrash(ctx context.Context, mailboxID, userID uuid.UUID) ([]string, error)
}

type SendingAddressStore interface {
	GetActiveSendingAddresses(ctx context.Context, userID uuid.UUID) ([]models.SendingAddress, error)
	IsAuthorizedSendingAddress(ctx context.Context, userID uuid.UUID, address string) (bool, error)
	GetSendingAddressByID(ctx context.Context, id, userID uuid.UUID) (*models.SendingAddress, error)
	UpdateSendingAddressDisplayName(ctx context.Context, id, userID uuid.UUID, displayName string) error
	GetSendingAddressesByMailboxID(ctx context.Context, mailboxID uuid.UUID) ([]models.SendingAddress, error)
}

type OutboundStore interface {
	InsertOutboundJob(ctx context.Context, emailID *uuid.UUID, fromAddress string, recipients []string, rawMessage []byte) (*models.OutboundJob, error)
	GetOutboundJobsByEmailID(ctx context.Context, emailID uuid.UUID) ([]models.OutboundJob, error)
	GetOutboundJobAttemptsByJobID(ctx context.Context, jobID uuid.UUID) ([]models.OutboundJobAttempt, error)
}

type DraftStore interface {
	CreateDraft(ctx context.Context, draft models.Draft) (*models.Draft, error)
	UpdateDraft(ctx context.Context, draft models.Draft) error
	GetDraftByIDForUser(ctx context.Context, draftID, userID uuid.UUID) (*models.Draft, error)
	DeleteDraft(ctx context.Context, draftID, userID uuid.UUID) error
	GetDraftsByMailboxID(ctx context.Context, mailboxID, userID uuid.UUID) ([]models.Draft, error)
	CountDraftsByMailboxID(ctx context.Context, mailboxID, userID uuid.UUID) (int, error)
}

type ContactStore interface {
	ListContacts(ctx context.Context, mailboxID uuid.UUID) ([]models.Contact, error)
	SearchContacts(ctx context.Context, mailboxID uuid.UUID, query string) ([]models.Contact, error)
	SearchContactsForUser(ctx context.Context, userID uuid.UUID, query string) ([]models.Contact, error)
	GetContactByID(ctx context.Context, contactID, mailboxID uuid.UUID) (*models.Contact, error)
	GetContactByEmail(ctx context.Context, mailboxID uuid.UUID, email string) (*models.Contact, error)
	CreateContact(ctx context.Context, c models.Contact) (*models.Contact, error)
	UpdateContact(ctx context.Context, c models.Contact) error
	DeleteContact(ctx context.Context, contactID, mailboxID uuid.UUID) error
	ToggleContactFavorite(ctx context.Context, contactID, mailboxID uuid.UUID) error
	UpsertContactFromEmail(ctx context.Context, mailboxID uuid.UUID, email, firstName, lastName string) error
}

type FilterStore interface {
	CreateBlockRule(ctx context.Context, mailboxID uuid.UUID, userID uuid.UUID, addressPattern string) error
	ListBlockRules(ctx context.Context, mailboxID uuid.UUID) ([]*models.MailboxBlockRule, error)
	DeleteBlockRule(ctx context.Context, ruleID, mailboxID uuid.UUID) error
	IsBlockedByMailboxRules(ctx context.Context, mailboxID uuid.UUID, fromAddress string) (*models.MailboxBlockRule, error)
	ListFilterRules(ctx context.Context, mailboxID uuid.UUID) ([]*models.FilterRule, error)
	GetFilterRuleByID(ctx context.Context, ruleID, mailboxID uuid.UUID) (*models.FilterRule, error)
	CreateFilterRule(ctx context.Context, rule *models.FilterRule) error
	UpdateFilterRule(ctx context.Context, rule *models.FilterRule) error
	DeleteFilterRule(ctx context.Context, ruleID, mailboxID uuid.UUID) error
	ReorderFilterRules(ctx context.Context, mailboxID uuid.UUID, orderedIDs []uuid.UUID) error
}

type WebDB interface {
	UserAuthStore
	MailboxStore
	EmailStore
	SendingAddressStore
	OutboundStore
	DraftStore
	ContactStore
	FilterStore
}

func (db *DB) CreateWebmailSession(ctx context.Context, userID uuid.UUID, token string, remoteIP, userAgent string, expires time.Time) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO webmail_session (id, user_id, token, remote_ip, user_agent, expires_datetime, create_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`), uuid.Must(uuid.NewV7()), userID, token, remoteIP, userAgent, expires.UTC(), time.Now().UTC())
	return err
}

func (db *DB) GetWebmailSession(ctx context.Context, token string) (*models.WebmailSession, error) {
	var session models.WebmailSession
	err := db.GetContext(ctx, &session, db.Rebind(`SELECT id, user_id, token, remote_ip, user_agent, expires_datetime, create_datetime FROM webmail_session WHERE token = ?`), token)
	return &session, err
}

func (db *DB) ExpireWebmailSession(ctx context.Context, token string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`UPDATE webmail_session SET expires_datetime = ? WHERE token = ?`), time.Now().UTC(), token)
	return err
}

func (db *DB) ExpireAllWebmailSessionsForUser(ctx context.Context, userID uuid.UUID, exceptToken string) error {
	now := time.Now().UTC()
	if exceptToken != "" {
		_, err := db.ExecContext(ctx, db.Rebind(`
			UPDATE webmail_session
			SET expires_datetime = ?
			WHERE user_id = ? AND token <> ? AND expires_datetime > ?
		`), now, userID, exceptToken, now)
		return err
	}
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE webmail_session
		SET expires_datetime = ?
		WHERE user_id = ? AND expires_datetime > ?
	`), now, userID, now)
	return err
}

func (db *DB) ListActiveSessions(ctx context.Context, userID uuid.UUID) ([]models.WebmailSession, error) {
	var sessions []models.WebmailSession
	err := db.SelectContext(ctx, &sessions, db.Rebind(`
		SELECT id, user_id, token, remote_ip, user_agent, expires_datetime, create_datetime
		FROM webmail_session
		WHERE user_id = ? AND expires_datetime > ?
		ORDER BY create_datetime DESC
	`), userID, time.Now().UTC())
	return sessions, err
}

func (db *DB) ExpireWebmailSessionByID(ctx context.Context, sessionID, userID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`UPDATE webmail_session SET expires_datetime = ? WHERE id = ? AND user_id = ?`), time.Now().UTC(), sessionID, userID)
	return err
}

func (db *DB) GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	var user models.User
	err := db.GetContext(ctx, &user, db.Rebind(`SELECT id, username, password_hash, recovery_email, is_active, is_admin, totp_enabled, totp_secret, totp_backup_codes, last_totp_step, custom_css FROM "user" WHERE id = ?`), id)
	return &user, err
}

func (db *DB) GetMailboxesByUserID(ctx context.Context, userID uuid.UUID) ([]models.Mailbox, error) {
	var mailboxes []models.Mailbox
	err := db.SelectContext(ctx, &mailboxes, db.Rebind(`
		SELECT m.id, m.name FROM mailbox m
		JOIN mailbox_user mu ON mu.mailbox_id = m.id
		WHERE mu.user_id = ? AND mu.is_active = TRUE
		ORDER BY m.name ASC
	`), userID)
	return mailboxes, err
}

func viewConditions(view string) []string {
	switch view {
	case "unread":
		return []string{"e.is_read = FALSE", "e.status = 'INBOX'", "e.direction = 'INBOUND'"}
	case "read":
		return []string{"e.is_read = TRUE", "e.status = 'INBOX'", "e.direction = 'INBOUND'"}
	case "starred":
		return []string{"e.is_star = TRUE", "e.status != 'DELETED'"}
	case "quarantined":
		return []string{"e.status = 'QUARANTINED'"}
	case "deleted":
		return []string{"e.status = 'DELETED'"}
	case "archived":
		return []string{"e.status = 'ARCHIVED'"}
	case "sent":
		return []string{"e.direction = 'OUTBOUND'", "e.status != 'DELETED'"}
	case "all":
		return []string{"e.status = 'INBOX'"}
	case "mail":
		return []string{"e.status = 'INBOX'", "e.direction = 'INBOUND'"}
	default:
		return []string{"e.status != 'DELETED'"}
	}
}

// buildFTS5Query safely quotes whitespace-delimited search terms so user input
// containing punctuation or FTS5 operators behaves like Postgres plainto_tsquery.
func buildFTS5Query(input string) string {
	terms := strings.Fields(input)
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		escaped := strings.ReplaceAll(t, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " ")
}

func (db *DB) SearchEmails(ctx context.Context, mailboxID, userID uuid.UUID, f EmailFilter, limit int, cursorTime *time.Time, cursorID *uuid.UUID) ([]models.Email, error) {
	args := []interface{}{mailboxID, userID}
	conditions := []string{
		"e.mailbox_id = ?",
		"mu.user_id = ?",
		"mu.is_active = TRUE",
	}

	conditions = append(conditions, viewConditions(f.View)...)

	if f.From != "" {
		conditions = append(conditions, "lower(e.from_address) LIKE lower(?)")
		args = append(args, "%"+f.From+"%")
	}
	if f.To != "" {
		conditions = append(conditions, "lower(e.to_address) LIKE lower(?)")
		args = append(args, "%"+f.To+"%")
	}
	if f.Participant != "" {
		conditions = append(conditions, "(lower(e.from_address) LIKE lower(?) OR lower(e.to_address) LIKE lower(?))")
		pat := "%" + f.Participant + "%"
		args = append(args, pat, pat)
	}
	if f.Subject != "" {
		conditions = append(conditions, "lower(e.subject) LIKE lower(?)")
		args = append(args, "%"+f.Subject+"%")
	}
	if f.Category != "" {
		if f.Category == "none" {
			conditions = append(conditions, "(e.category IS NULL OR e.category = '')")
		} else {
			conditions = append(conditions, "e.category = ?")
			args = append(args, f.Category)
		}
	}
	if f.Text != "" {
		if db.IsSQLite() {
			if ftsQuery := buildFTS5Query(f.Text); ftsQuery != "" {
				conditions = append(conditions, "e.rowid IN (SELECT rowid FROM email_fts WHERE email_fts MATCH ?)")
				args = append(args, ftsQuery)
			}
		} else {
			conditions = append(conditions, "e.search_vector @@ plainto_tsquery('english', ?)")
			args = append(args, f.Text)
		}
	}

	where := strings.Join(conditions, "\n  AND ")

	var cursorClause string
	if cursorTime != nil && cursorID != nil {
		cursorClause = "AND (e.receive_datetime, e.id) < (?, ?)"
		args = append(args, cursorTime.UTC(), *cursorID)
	}

	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT
			e.id, e.mailbox_id, e.thread_id, e.address_mapping_id, e.ingestion_id, e.message_id,
			e.in_reply_to, e."references", e.subject, e.from_address, e.to_address,
			e.reply_to_address, e.storage_key, e.size, e.receive_datetime, e.is_read, e.is_star,
			e.direction, e.status, e.sending_address_id, e.user_id, e.body_plain, e.category
		FROM email e
		JOIN mailbox_user mu ON e.mailbox_id = mu.mailbox_id
		WHERE %s
		%s
		ORDER BY e.receive_datetime DESC, e.id DESC
		LIMIT ?
	`, where, cursorClause)

	var emails []models.Email
	err := db.SelectContext(ctx, &emails, db.Rebind(query), args...)
	return emails, err
}

func (db *DB) CountEmailsByCategory(ctx context.Context, mailboxID, userID uuid.UUID, view string) (map[string]int, error) {
	args := []interface{}{mailboxID, userID}
	conditions := []string{
		"e.mailbox_id = ?",
		"mu.user_id = ?",
		"mu.is_active = TRUE",
	}

	conditions = append(conditions, viewConditions(view)...)

	where := strings.Join(conditions, "\n  AND ")

	query := fmt.Sprintf(`
		SELECT COALESCE(NULLIF(e.category, ''), 'none') AS cat, COUNT(*) AS cnt
		FROM email e
		JOIN mailbox_user mu ON e.mailbox_id = mu.mailbox_id
		WHERE %s
		GROUP BY cat
	`, where)

	type row struct {
		Cat string `db:"cat"`
		Cnt int    `db:"cnt"`
	}
	var rows []row
	err := db.SelectContext(ctx, &rows, db.Rebind(query), args...)
	if err != nil {
		return nil, err
	}

	counts := make(map[string]int, len(rows))
	for _, r := range rows {
		counts[r.Cat] = r.Cnt
	}
	return counts, nil
}

func (db *DB) CountEmailsByMailboxID(ctx context.Context, mailboxID uuid.UUID, filter string) (int, error) {
	var count int
	whereClause := "mailbox_id = ? AND status = 'INBOX' AND direction = 'INBOUND'"

	switch filter {
	case "unread":
		whereClause = "mailbox_id = ? AND is_read = FALSE AND status = 'INBOX' AND direction = 'INBOUND'"
	case "read":
		whereClause = "mailbox_id = ? AND is_read = TRUE AND status = 'INBOX' AND direction = 'INBOUND'"
	case "starred":
		whereClause = "mailbox_id = ? AND is_star = TRUE AND status != 'DELETED'"
	case "quarantined":
		whereClause = "mailbox_id = ? AND status = 'QUARANTINED'"
	case "deleted":
		whereClause = "mailbox_id = ? AND status = 'DELETED'"
	case "archived":
		whereClause = "mailbox_id = ? AND status = 'ARCHIVED'"
	case "sent":
		whereClause = "mailbox_id = ? AND direction = 'OUTBOUND' AND status != 'DELETED'"
	case "all":
		whereClause = "mailbox_id = ? AND status = 'INBOX'"
	}

	query := fmt.Sprintf("SELECT COUNT(*) FROM email WHERE %s", whereClause)
	err := db.GetContext(ctx, &count, db.Rebind(query), mailboxID)
	return count, err
}

func (db *DB) GetEmailByID(ctx context.Context, emailID uuid.UUID) (*models.Email, error) {
	var email models.Email
	err := db.GetContext(ctx, &email, db.Rebind(`
		SELECT
			id, mailbox_id, thread_id, address_mapping_id, ingestion_id, message_id,
			in_reply_to, "references", subject, from_address, to_address,
			reply_to_address, storage_key, size, receive_datetime, is_read, is_star, direction, status, sending_address_id, user_id, body_plain
		FROM email
		WHERE id = ?
	`), emailID)
	return &email, err
}

func (db *DB) GetEmailByIDForUser(ctx context.Context, emailID, userID uuid.UUID) (*models.Email, error) {
	var email models.Email
	err := db.GetContext(ctx, &email, db.Rebind(`
		SELECT
			e.id, e.mailbox_id, e.thread_id, e.address_mapping_id, e.ingestion_id, e.message_id,
			e.in_reply_to, e."references", e.subject, e.from_address, e.to_address,
			e.reply_to_address, e.storage_key, e.size, e.receive_datetime, e.is_read, e.is_star, e.direction, e.status, e.sending_address_id, e.user_id, e.body_plain, e.category
		FROM email e
		JOIN mailbox_user mu ON e.mailbox_id = mu.mailbox_id
		WHERE e.id = ? AND mu.user_id = ? AND mu.is_active = TRUE
	`), emailID, userID)
	return &email, err
}

func (db *DB) GetAttachmentsByEmailID(ctx context.Context, emailID uuid.UUID) ([]models.EmailAttachment, error) {
	var attachments []models.EmailAttachment
	err := db.SelectContext(ctx, &attachments, db.Rebind("SELECT id, email_id, filename, content_type, size, storage_key FROM email_attachment WHERE email_id = ?"), emailID)
	return attachments, err
}

func (db *DB) GetAttachmentByIDForUser(ctx context.Context, attachmentID, userID uuid.UUID) (*models.EmailAttachment, error) {
	var att models.EmailAttachment
	err := db.GetContext(ctx, &att, db.Rebind(`
		SELECT
			a.id, a.email_id, a.filename, a.content_type, a.size, a.storage_key
		FROM email_attachment a
		JOIN email e ON a.email_id = e.id
		JOIN mailbox_user mu ON e.mailbox_id = mu.mailbox_id
		WHERE a.id = ? AND mu.user_id = ? AND mu.is_active = TRUE
	`), attachmentID, userID)
	return &att, err
}

func (db *DB) GetIngestionStepsByEmailID(ctx context.Context, emailID, userID uuid.UUID) ([]models.IngestionStep, error) {
	type stepRow struct {
		ID          uuid.UUID `db:"id"`
		IngestionID uuid.UUID `db:"ingestion_id"`
		StepName    string    `db:"step_name"`
		Status      string    `db:"status"`
		Details     []byte    `db:"details"`
		DurationMS  int       `db:"duration_ms"`
	}

	var rows []stepRow
	err := db.SelectContext(ctx, &rows, db.Rebind(`
		SELECT
			s.id, s.ingestion_id, s.step_name, s.status, s.details, s.duration_ms
		FROM ingestion_step s
		JOIN email e ON s.ingestion_id = e.ingestion_id
		JOIN mailbox_user mu ON e.mailbox_id = mu.mailbox_id
		WHERE e.id = ? AND mu.user_id = ? AND mu.is_active = TRUE
		ORDER BY s.create_datetime ASC
	`), emailID, userID)
	if err != nil {
		return nil, err
	}

	steps := make([]models.IngestionStep, len(rows))
	for i, r := range rows {
		steps[i] = models.IngestionStep{
			ID:          r.ID,
			IngestionID: r.IngestionID,
			StepName:    r.StepName,
			Status:      r.Status,
			Details:     r.Details,
			DurationMS:  r.DurationMS,
		}
	}
	return steps, nil
}

func (db *DB) MarkEmailRead(ctx context.Context, emailID, userID uuid.UUID, read bool) error {
	var readTime *time.Time
	if read {
		now := time.Now().UTC()
		readTime = &now
	}
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email
		SET is_read = ?, read_datetime = ?
		WHERE id = ?
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`), read, readTime, emailID, userID)
	return err
}

func (db *DB) MarkEmailStarred(ctx context.Context, emailID, userID uuid.UUID, starred bool) error {
	var starTime *time.Time
	if starred {
		now := time.Now().UTC()
		starTime = &now
	}
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email
		SET is_star = ?, star_datetime = ?
		WHERE id = ?
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`), starred, starTime, emailID, userID)
	return err
}

func (db *DB) UpdateEmailStatus(ctx context.Context, emailID, userID uuid.UUID, status models.EmailStatus) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email
		SET status = ?, update_datetime = ?
		WHERE id = ?
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`), status, time.Now().UTC(), emailID, userID)
	return err
}

func (db *DB) UpdateEmailCategory(ctx context.Context, emailID, userID uuid.UUID, category string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE email
		SET category = ?
		WHERE id = ?
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`), category, emailID, userID)
	return err
}

func (db *DB) BulkMarkEmailRead(ctx context.Context, ids []uuid.UUID, userID uuid.UUID, read bool) error {
	if len(ids) == 0 {
		return nil
	}
	var readTime *time.Time
	if read {
		now := time.Now().UTC()
		readTime = &now
	}
	query, args, err := sqlx.In(`
		UPDATE email
		SET is_read = ?, read_datetime = ?
		WHERE id IN (?)
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`, read, readTime, ids, userID)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(query), args...)
	return err
}

func (db *DB) BulkUpdateEmailStatus(ctx context.Context, ids []uuid.UUID, userID uuid.UUID, status models.EmailStatus) error {
	if len(ids) == 0 {
		return nil
	}
	query, args, err := sqlx.In(`
		UPDATE email
		SET status = ?, update_datetime = ?
		WHERE id IN (?)
		  AND EXISTS (
		      SELECT 1 FROM mailbox_user mu
		      WHERE mu.mailbox_id = email.mailbox_id
		        AND mu.user_id = ?
		        AND mu.is_active = TRUE
		  )
	`, status, time.Now().UTC(), ids, userID)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(query), args...)
	return err
}

func (db *DB) BulkPermanentlyDeleteEmails(ctx context.Context, ids []uuid.UUID, mailboxID, userID uuid.UUID) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	var storageKeys []string
	err := db.WithTx(ctx, func(tx *sqlx.Tx) error {
		type emailRow struct {
			ID         uuid.UUID `db:"id"`
			StorageKey string    `db:"storage_key"`
		}
		selectQuery, selectArgs, err := sqlx.In(`
			SELECT e.id, e.storage_key
			FROM email e
			WHERE e.id IN (?)
			  AND e.mailbox_id = ?
			  AND e.status = 'DELETED'
			  AND EXISTS (
			      SELECT 1 FROM mailbox_user mu
			      WHERE mu.mailbox_id = e.mailbox_id
			        AND mu.user_id = ?
			        AND mu.is_active = TRUE
			  )
		`, ids, mailboxID, userID)
		if err != nil {
			return err
		}

		var rows []emailRow
		if err := tx.SelectContext(ctx, &rows, tx.Rebind(selectQuery), selectArgs...); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}

		matchedIDs := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			matchedIDs = append(matchedIDs, r.ID)
			if r.StorageKey != "" {
				storageKeys = append(storageKeys, r.StorageKey)
			}
		}

		attQuery, attArgs, err := sqlx.In(`
			SELECT storage_key FROM email_attachment WHERE email_id IN (?)
		`, matchedIDs)
		if err != nil {
			return err
		}
		var attKeys []string
		if err := tx.SelectContext(ctx, &attKeys, tx.Rebind(attQuery), attArgs...); err != nil {
			return err
		}
		for _, k := range attKeys {
			if k != "" {
				storageKeys = append(storageKeys, k)
			}
		}

		delQuery, delArgs, err := sqlx.In(`DELETE FROM email WHERE id IN (?)`, matchedIDs)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, tx.Rebind(delQuery), delArgs...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return storageKeys, nil
}

func (db *DB) EmptyTrash(ctx context.Context, mailboxID, userID uuid.UUID) ([]string, error) {
	var storageKeys []string
	err := db.WithTx(ctx, func(tx *sqlx.Tx) error {
		var emailKeys []string
		if err := tx.SelectContext(ctx, &emailKeys, tx.Rebind(`
			SELECT e.storage_key
			FROM email e
			WHERE e.mailbox_id = ?
			  AND e.status = 'DELETED'
			  AND EXISTS (
			      SELECT 1 FROM mailbox_user mu
			      WHERE mu.mailbox_id = e.mailbox_id
			        AND mu.user_id = ?
			        AND mu.is_active = TRUE
			  )
		`), mailboxID, userID); err != nil {
			return err
		}
		if len(emailKeys) == 0 {
			return nil
		}
		for _, k := range emailKeys {
			if k != "" {
				storageKeys = append(storageKeys, k)
			}
		}

		var attKeys []string
		if err := tx.SelectContext(ctx, &attKeys, tx.Rebind(`
			SELECT a.storage_key
			FROM email_attachment a
			JOIN email e ON a.email_id = e.id
			WHERE e.mailbox_id = ?
			  AND e.status = 'DELETED'
			  AND EXISTS (
			      SELECT 1 FROM mailbox_user mu
			      WHERE mu.mailbox_id = e.mailbox_id
			        AND mu.user_id = ?
			        AND mu.is_active = TRUE
			  )
		`), mailboxID, userID); err != nil {
			return err
		}
		for _, k := range attKeys {
			if k != "" {
				storageKeys = append(storageKeys, k)
			}
		}

		_, err := tx.ExecContext(ctx, tx.Rebind(`
			DELETE FROM email
			WHERE mailbox_id = ?
			  AND status = 'DELETED'
			  AND EXISTS (
			      SELECT 1 FROM mailbox_user mu
			      WHERE mu.mailbox_id = email.mailbox_id
			        AND mu.user_id = ?
			        AND mu.is_active = TRUE
			  )
		`), mailboxID, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return storageKeys, nil
}

func (db *DB) GetActiveSendingAddresses(ctx context.Context, userID uuid.UUID) ([]models.SendingAddress, error) {
	var addresses []models.SendingAddress
	err := db.SelectContext(ctx, &addresses, db.Rebind("SELECT id, user_id, mailbox_id, address, display_name, is_active FROM sending_address WHERE user_id = ? AND is_active = TRUE ORDER BY address ASC"), userID)
	return addresses, err
}

func (db *DB) IsAuthorizedSendingAddress(ctx context.Context, userID uuid.UUID, address string) (bool, error) {
	var count int
	err := db.GetContext(ctx, &count, db.Rebind("SELECT COUNT(*) FROM sending_address WHERE user_id = ? AND address = ? AND is_active = TRUE"), userID, address)
	return count > 0, err
}

func (db *DB) GetSendingAddressByID(ctx context.Context, id, userID uuid.UUID) (*models.SendingAddress, error) {
	var sa models.SendingAddress
	err := db.GetContext(ctx, &sa, db.Rebind("SELECT id, user_id, mailbox_id, address, display_name, is_active FROM sending_address WHERE id = ? AND user_id = ? AND is_active = TRUE"), id, userID)
	return &sa, err
}

func (db *DB) UpdateSendingAddressDisplayName(ctx context.Context, id, userID uuid.UUID, displayName string) error {
	_, err := db.ExecContext(ctx, db.Rebind("UPDATE sending_address SET display_name = ? WHERE id = ? AND user_id = ?"), displayName, id, userID)
	return err
}

func (db *DB) GetMailboxUsers(ctx context.Context, mailboxID uuid.UUID) ([]models.User, error) {
	var users []models.User
	err := db.SelectContext(ctx, &users, db.Rebind(`
		SELECT u.id, u.username, u.password_hash, u.recovery_email, u.is_active, u.is_admin, u.custom_css
		FROM "user" u
		JOIN mailbox_user mu ON mu.user_id = u.id
		WHERE mu.mailbox_id = ? AND mu.is_active = TRUE
		ORDER BY u.username ASC
	`), mailboxID)
	return users, err
}

func (db *DB) GetSendingAddressesByMailboxID(ctx context.Context, mailboxID uuid.UUID) ([]models.SendingAddress, error) {
	var addresses []models.SendingAddress
	err := db.SelectContext(ctx, &addresses, db.Rebind(`
		SELECT id, user_id, mailbox_id, address, display_name, is_active
		FROM sending_address
		WHERE mailbox_id = ? AND is_active = TRUE
		ORDER BY address ASC
	`), mailboxID)
	return addresses, err
}

func (db *DB) CreatePasswordReset(ctx context.Context, userID uuid.UUID, token string, expires time.Time) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO password_reset (id, user_id, token, expires_datetime, create_datetime)
		VALUES (?, ?, ?, ?, ?)
	`), uuid.Must(uuid.NewV7()), userID, token, expires.UTC(), time.Now().UTC())
	return err
}

func (db *DB) GetPasswordResetByToken(ctx context.Context, token string) (*models.PasswordReset, error) {
	var pr models.PasswordReset
	err := db.GetContext(ctx, &pr, db.Rebind(`
		SELECT id, user_id, token, expires_datetime, create_datetime
		FROM password_reset
		WHERE token = ? AND expires_datetime > ?
	`), token, time.Now().UTC())
	return &pr, err
}

func (db *DB) DeletePasswordReset(ctx context.Context, token string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM password_reset WHERE token = ?`), token)
	return err
}

func (db *DB) DeletePasswordResetsForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM password_reset WHERE user_id = ?`), userID)
	return err
}

func (db *DB) UpdateUserPassword(ctx context.Context, userID uuid.UUID, passwordHash string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE "user"
		SET password_hash = ?, update_datetime = ?
		WHERE id = ?
	`), passwordHash, time.Now().UTC(), userID)
	return err
}

func (db *DB) CreateTOTPPending(ctx context.Context, userID uuid.UUID, token string, expires time.Time) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO totp_pending (id, user_id, token, expires_datetime, create_datetime, failed_attempts)
		VALUES (?, ?, ?, ?, ?, 0)
	`), uuid.Must(uuid.NewV7()), userID, token, expires.UTC(), time.Now().UTC())
	return err
}

func (db *DB) GetTOTPPendingByToken(ctx context.Context, token string) (*models.TOTPPending, error) {
	var p models.TOTPPending
	err := db.GetContext(ctx, &p, db.Rebind(`
		SELECT id, user_id, token, expires_datetime, failed_attempts
		FROM totp_pending
		WHERE token = ? AND expires_datetime > ?
	`), token, time.Now().UTC())
	return &p, err
}

// ConsumeTOTPPending atomically verifies and deletes a pending TOTP login token
// so concurrent requests cannot mint multiple sessions from one token.
func (db *DB) ConsumeTOTPPending(ctx context.Context, token string) (*models.TOTPPending, error) {
	var p models.TOTPPending
	err := db.WithTx(ctx, func(tx *sqlx.Tx) error {
		selectSQL := `SELECT id, user_id, token, expires_datetime, failed_attempts FROM totp_pending WHERE token = ? AND expires_datetime > ?`
		if !db.IsSQLite() {
			selectSQL += ` FOR UPDATE`
		}
		if err := tx.GetContext(ctx, &p, tx.Rebind(selectSQL), token, time.Now().UTC()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM totp_pending WHERE token = ?`), token)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// IncrementTOTPPendingFailure increments the failed attempt counter for a pending
// TOTP token and deletes it once maxAttempts is reached. Returns revoked=true if
// the token was deleted or no longer exists.
func (db *DB) IncrementTOTPPendingFailure(ctx context.Context, token string, maxAttempts int) (bool, error) {
	var revoked bool
	err := db.WithTx(ctx, func(tx *sqlx.Tx) error {
		var attempts int
		selectSQL := `SELECT failed_attempts FROM totp_pending WHERE token = ?`
		if !db.IsSQLite() {
			selectSQL += ` FOR UPDATE`
		}
		if err := tx.GetContext(ctx, &attempts, tx.Rebind(selectSQL), token); err != nil {
			if err == sql.ErrNoRows {
				revoked = true
				return nil
			}
			return err
		}
		attempts++
		if attempts >= maxAttempts {
			if _, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM totp_pending WHERE token = ?`), token); err != nil {
				return err
			}
			revoked = true
			return nil
		}
		_, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE totp_pending SET failed_attempts = ? WHERE token = ?`), attempts, token)
		return err
	})
	return revoked, err
}

func (db *DB) DeleteTOTPPending(ctx context.Context, token string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM totp_pending WHERE token = ?`), token)
	return err
}

func (db *DB) DeleteTOTPPendingForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM totp_pending WHERE user_id = ?`), userID)
	return err
}

func (db *DB) encodeStringArray(codes []string) (any, error) {
	if db.IsSQLite() {
		if codes == nil {
			codes = []string{}
		}
		b, err := json.Marshal(codes)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	return pq.StringArray(codes), nil
}

func (db *DB) SaveTOTPSetup(ctx context.Context, userID uuid.UUID, secret string, hashedCodes []string) error {
	encoded, err := db.encodeStringArray(hashedCodes)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(`
		UPDATE "user"
		SET totp_enabled = TRUE, totp_secret = ?, totp_backup_codes = ?, last_totp_step = 0
		WHERE id = ?
	`), secret, encoded, userID)
	return err
}

func (db *DB) DisableTOTP(ctx context.Context, userID uuid.UUID) error {
	emptyCodes, err := db.encodeStringArray([]string{})
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(`
		UPDATE "user"
		SET totp_enabled = FALSE, totp_secret = NULL, totp_backup_codes = ?, last_totp_step = 0
		WHERE id = ?
	`), emptyCodes, userID)
	return err
}

// RecordTOTPStep atomically advances last_totp_step if step is strictly greater
// than the previously accepted step, preventing TOTP code replay.
func (db *DB) RecordTOTPStep(ctx context.Context, userID uuid.UUID, step int64) (bool, error) {
	res, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE "user"
		SET last_totp_step = ?
		WHERE id = ? AND last_totp_step < ?
	`), step, userID, step)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (db *DB) RemoveTOTPBackupCode(ctx context.Context, userID uuid.UUID, index int) error {
	return db.WithTx(ctx, func(tx *sqlx.Tx) error {
		var codes models.StringArray
		selectSQL := `SELECT totp_backup_codes FROM "user" WHERE id = ?`
		if !db.IsSQLite() {
			selectSQL += ` FOR UPDATE`
		}
		if err := tx.GetContext(ctx, &codes, tx.Rebind(selectSQL), userID); err != nil {
			return err
		}
		if index >= 0 && index < len(codes) {
			codes = append(codes[:index], codes[index+1:]...)
		}
		encoded, err := db.encodeStringArray(codes)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, tx.Rebind(`UPDATE "user" SET totp_backup_codes = ? WHERE id = ?`), encoded, userID)
		return err
	})
}

// ConsumeTOTPBackupCode atomically removes matchedHash from a user's backup
// codes inside a transaction. Returns consumed=false if the hash was already used.
func (db *DB) ConsumeTOTPBackupCode(ctx context.Context, userID uuid.UUID, matchedHash string) (bool, error) {
	if matchedHash == "" {
		return false, nil
	}
	var consumed bool
	err := db.WithTx(ctx, func(tx *sqlx.Tx) error {
		var codes models.StringArray
		selectSQL := `SELECT totp_backup_codes FROM "user" WHERE id = ?`
		if !db.IsSQLite() {
			selectSQL += ` FOR UPDATE`
		}
		if err := tx.GetContext(ctx, &codes, tx.Rebind(selectSQL), userID); err != nil {
			return err
		}
		idx := -1
		for i, c := range codes {
			if c == matchedHash {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		codes = append(codes[:idx], codes[idx+1:]...)
		encoded, err := db.encodeStringArray(codes)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE "user" SET totp_backup_codes = ? WHERE id = ?`), encoded, userID); err != nil {
			return err
		}
		consumed = true
		return nil
	})
	return consumed, err
}

func (db *DB) RegenerateTOTPBackupCodes(ctx context.Context, userID uuid.UUID, hashedCodes []string) error {
	encoded, err := db.encodeStringArray(hashedCodes)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(`
		UPDATE "user" SET totp_backup_codes = ? WHERE id = ?
	`), encoded, userID)
	return err
}

func (db *DB) UpdateUserCustomCSS(ctx context.Context, userID uuid.UUID, css string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`UPDATE "user" SET custom_css = ? WHERE id = ?`), css, userID)
	return err
}
