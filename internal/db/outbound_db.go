package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// InsertOutboundJob enqueues a new outbound delivery job and returns it.
func (db *DB) InsertOutboundJob(ctx context.Context, emailID *uuid.UUID, fromAddress string, recipients []string, rawMessage []byte) (*models.OutboundJob, error) {
	recipientsJSON, err := json.Marshal(recipients)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal recipients: %w", err)
	}

	id := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()

	var job models.OutboundJob
	var recipientsRaw []byte
	err = db.QueryRowContext(ctx, db.Rebind(`
		INSERT INTO outbound_job (id, email_id, from_address, recipients, raw_message, next_attempt_datetime, create_datetime, update_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, email_id, from_address, recipients, raw_message, status, attempt_count, max_attempts, last_error, next_attempt_datetime, delivery_datetime
	`), id, emailID, fromAddress, string(recipientsJSON), rawMessage, now, now, now).Scan(
		&job.ID, &job.EmailID, &job.FromAddress, &recipientsRaw, &job.RawMessage,
		&job.Status, &job.AttemptCount, &job.MaxAttempts, &job.LastError,
		&job.NextAttemptDatetime, &job.DeliveryDatetime,
	)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(recipientsRaw, &job.Recipients); err != nil {
		return nil, fmt.Errorf("failed to unmarshal recipients: %w", err)
	}
	return &job, nil
}

// outboundJobRow is a scan target that handles the JSON/JSONB recipients column.
type outboundJobRow struct {
	ID                  uuid.UUID             `db:"id"`
	EmailID             *uuid.UUID            `db:"email_id"`
	FromAddress         string                `db:"from_address"`
	Recipients          []byte                `db:"recipients"`
	RawMessage          []byte                `db:"raw_message"`
	Status              models.OutboundStatus `db:"status"`
	AttemptCount        int                   `db:"attempt_count"`
	MaxAttempts         int                   `db:"max_attempts"`
	LastError           *string               `db:"last_error"`
	NextAttemptDatetime time.Time             `db:"next_attempt_datetime"`
	DeliveryDatetime    *time.Time            `db:"delivery_datetime"`
}

func (r *outboundJobRow) toModel() (models.OutboundJob, error) {
	job := models.OutboundJob{
		ID:                  r.ID,
		EmailID:             r.EmailID,
		FromAddress:         r.FromAddress,
		RawMessage:          r.RawMessage,
		Status:              r.Status,
		AttemptCount:        r.AttemptCount,
		MaxAttempts:         r.MaxAttempts,
		LastError:           r.LastError,
		NextAttemptDatetime: r.NextAttemptDatetime,
		DeliveryDatetime:    r.DeliveryDatetime,
	}
	if err := json.Unmarshal(r.Recipients, &job.Recipients); err != nil {
		return job, fmt.Errorf("failed to unmarshal recipients: %w", err)
	}
	return job, nil
}

// ClaimOutboundJobs atomically selects up to limit ready jobs, marks them SENDING, and returns them.
func (db *DB) ClaimOutboundJobs(ctx context.Context, limit int) ([]models.OutboundJob, error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	selectQuery := `
		SELECT id, email_id, from_address, recipients, raw_message, status, attempt_count, max_attempts, last_error, next_attempt_datetime, delivery_datetime
		FROM outbound_job
		WHERE status IN ('QUEUED', 'DEFERRED') AND next_attempt_datetime <= ?
		ORDER BY next_attempt_datetime ASC
		LIMIT ?
	`
	if db.IsPostgres() {
		selectQuery += " FOR UPDATE SKIP LOCKED"
	}

	var rows []outboundJobRow
	err = tx.SelectContext(ctx, &rows, tx.Rebind(selectQuery), now, limit)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, tx.Commit()
	}

	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}

	updateQuery, updateArgs, err := sqlx.In(
		`UPDATE outbound_job SET status = 'SENDING', update_datetime = ? WHERE id IN (?)`,
		now, ids,
	)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(updateQuery), updateArgs...); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	jobs := make([]models.OutboundJob, 0, len(rows))
	for i := range rows {
		job, err := rows[i].toModel()
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (db *DB) UpdateOutboundJobDelivered(ctx context.Context, id uuid.UUID) error {
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE outbound_job
		SET status = 'DELIVERED', delivery_datetime = ?, update_datetime = ?
		WHERE id = ?
	`), now, now, id)
	return err
}

func (db *DB) UpdateOutboundJobFailed(ctx context.Context, id uuid.UUID, lastError string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE outbound_job
		SET status = 'FAILED', last_error = ?, update_datetime = ?
		WHERE id = ?
	`), lastError, time.Now().UTC(), id)
	return err
}

func (db *DB) InsertOutboundJobAttempt(ctx context.Context, jobID uuid.UUID, attemptNumber int, outcome string, serverResponse *string) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO outbound_job_attempt (id, job_id, attempt_number, outcome, server_response, attempt_datetime)
		VALUES (?, ?, ?, ?, ?, ?)
	`), uuid.Must(uuid.NewV7()), jobID, attemptNumber, outcome, serverResponse, time.Now().UTC())
	return err
}

func (db *DB) UpdateOutboundJobDeferred(ctx context.Context, id uuid.UUID, lastError string, attemptCount int, nextAttemptAt time.Time) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE outbound_job
		SET status = 'DEFERRED', last_error = ?, attempt_count = ?, next_attempt_datetime = ?, update_datetime = ?
		WHERE id = ?
	`), lastError, attemptCount, nextAttemptAt.UTC(), time.Now().UTC(), id)
	return err
}

func (db *DB) GetOutboundJobByID(ctx context.Context, id uuid.UUID) (*models.OutboundJob, error) {
	var row outboundJobRow
	err := db.GetContext(ctx, &row, db.Rebind(`
		SELECT id, email_id, from_address, recipients, raw_message, status, attempt_count, max_attempts, last_error, next_attempt_datetime, delivery_datetime
		FROM outbound_job
		WHERE id = ?
	`), id)
	if err != nil {
		return nil, err
	}
	job, err := row.toModel()
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (db *DB) GetOutboundJobsByEmailID(ctx context.Context, emailID uuid.UUID) ([]models.OutboundJob, error) {
	var rows []outboundJobRow
	err := db.SelectContext(ctx, &rows, db.Rebind(`
		SELECT id, email_id, from_address, recipients, raw_message, status, attempt_count, max_attempts, last_error, next_attempt_datetime, delivery_datetime
		FROM outbound_job
		WHERE email_id = ?
		ORDER BY id ASC
	`), emailID)
	if err != nil {
		return nil, err
	}
	jobs := make([]models.OutboundJob, 0, len(rows))
	for i := range rows {
		job, err := rows[i].toModel()
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

type outboundJobAttemptRow struct {
	ID              uuid.UUID      `db:"id"`
	JobID           uuid.UUID      `db:"job_id"`
	AttemptNumber   int            `db:"attempt_number"`
	Outcome         string         `db:"outcome"`
	ServerResponse  sql.NullString `db:"server_response"`
	AttemptDatetime time.Time      `db:"attempt_datetime"`
}

func (r *outboundJobAttemptRow) toModel() models.OutboundJobAttempt {
	a := models.OutboundJobAttempt{
		ID:              r.ID,
		JobID:           r.JobID,
		AttemptNumber:   r.AttemptNumber,
		Outcome:         r.Outcome,
		AttemptDatetime: r.AttemptDatetime,
	}
	if r.ServerResponse.Valid {
		a.ServerResponse = &r.ServerResponse.String
	}
	return a
}

func (db *DB) GetOutboundJobAttemptsByJobID(ctx context.Context, jobID uuid.UUID) ([]models.OutboundJobAttempt, error) {
	var rows []outboundJobAttemptRow
	err := db.SelectContext(ctx, &rows, db.Rebind(`
		SELECT id, job_id, attempt_number, outcome, server_response, attempt_datetime
		FROM outbound_job_attempt
		WHERE job_id = ?
		ORDER BY attempt_number ASC
	`), jobID)
	if err != nil {
		return nil, err
	}
	attempts := make([]models.OutboundJobAttempt, len(rows))
	for i := range rows {
		attempts[i] = rows[i].toModel()
	}
	return attempts, nil
}
