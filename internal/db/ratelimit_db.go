package db

import (
	"context"
	"net"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

type RateLimitDB interface {
	IsIPBlocked(ctx context.Context, ip net.IP) (bool, error)
	AddIPBlock(ctx context.Context, ip net.IP, reason string, blockedUntil *time.Time) error
	ListIPBlocks(ctx context.Context) ([]models.IPBlock, error)
	RemoveIPBlock(ctx context.Context, id uuid.UUID) error
	CheckAndUpdateGreylist(ctx context.Context, ip net.IP, from, to string, delay time.Duration) (pass bool, err error)
	CountOutboundByUserHour(ctx context.Context, userID uuid.UUID) (int, error)
	PurgeExpiredRateLimitData(ctx context.Context) error
}

func (db *DB) IsIPBlocked(ctx context.Context, ip net.IP) (bool, error) {
	var blocked bool
	err := db.GetContext(ctx, &blocked, db.Rebind(`
		SELECT EXISTS(
			SELECT 1 FROM ip_block
			WHERE ip_address = ?
			  AND (is_permanent = TRUE OR blocked_until > ?)
		)
	`), ip.String(), time.Now().UTC())
	return blocked, err
}

func (db *DB) AddIPBlock(ctx context.Context, ip net.IP, reason string, blockedUntil *time.Time) error {
	isPermanent := blockedUntil == nil
	var untilUTC *time.Time
	if blockedUntil != nil {
		u := blockedUntil.UTC()
		untilUTC = &u
	}
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO ip_block (id, ip_address, reason, blocked_until, is_permanent, create_datetime)
		VALUES (?, ?, ?, ?, ?, ?)
	`), uuid.Must(uuid.NewV7()), ip.String(), reason, untilUTC, isPermanent, time.Now().UTC())
	return err
}

func (db *DB) ListIPBlocks(ctx context.Context) ([]models.IPBlock, error) {
	var blocks []models.IPBlock
	err := db.SelectContext(ctx, &blocks, db.Rebind(`
		SELECT id, ip_address, reason, blocked_until, is_permanent, create_datetime
		FROM ip_block
		WHERE is_permanent = TRUE OR blocked_until > ?
		ORDER BY create_datetime DESC
	`), time.Now().UTC())
	return blocks, err
}

func (db *DB) RemoveIPBlock(ctx context.Context, id uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM ip_block WHERE id = ?`), id)
	return err
}

func (db *DB) CheckAndUpdateGreylist(ctx context.Context, ip net.IP, from, to string, delay time.Duration) (bool, error) {
	var firstSeen time.Time
	var passCount int
	now := time.Now().UTC()

	err := db.QueryRowContext(ctx, db.Rebind(`
		INSERT INTO greylist_entry (id, ip_address, from_address, to_address, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (ip_address, from_address, to_address)
		DO UPDATE SET last_seen = ?
		RETURNING first_seen, pass_count
	`), uuid.Must(uuid.NewV7()), ip.String(), from, to, now, now, now).Scan(&firstSeen, &passCount)
	if err != nil {
		return false, err
	}

	if time.Since(firstSeen) < delay {
		return false, nil
	}

	_, err = db.ExecContext(ctx, db.Rebind(`
		UPDATE greylist_entry SET pass_count = pass_count + 1
		WHERE ip_address = ? AND from_address = ? AND to_address = ?
	`), ip.String(), from, to)
	return true, err
}

func (db *DB) CountOutboundByUserHour(ctx context.Context, userID uuid.UUID) (int, error) {
	var count int
	hourStart := time.Now().UTC().Truncate(time.Hour)
	err := db.GetContext(ctx, &count, db.Rebind(`
		SELECT COUNT(*) FROM email
		WHERE user_id = ?
		  AND direction = 'OUTBOUND'
		  AND receive_datetime >= ?
	`), userID, hourStart)
	return count, err
}

func (db *DB) PurgeExpiredRateLimitData(ctx context.Context) error {
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM ip_block WHERE is_permanent = FALSE AND blocked_until < ?`), now)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(`DELETE FROM greylist_entry WHERE last_seen < ?`), now.AddDate(0, 0, -30))
	return err
}
