package models

import (
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID              uuid.UUID   `db:"id" json:"id"`
	Username        string      `db:"username" json:"username"`
	PasswordHash    string      `db:"password_hash" json:"-"`
	RecoveryEmail   string      `db:"recovery_email" json:"recovery_email"`
	IsActive        bool        `db:"is_active" json:"is_active"`
	IsAdmin         bool        `db:"is_admin" json:"is_admin"`
	TOTPEnabled     bool        `db:"totp_enabled" json:"totp_enabled"`
	TOTPSecret      *string     `db:"totp_secret" json:"-"`
	TOTPBackupCodes StringArray `db:"totp_backup_codes" json:"-"`
	LastTOTPStep    int64       `db:"last_totp_step" json:"-"`
	CustomCSS       string      `db:"custom_css" json:"custom_css"`
}

type WebmailSession struct {
	ID              uuid.UUID `db:"id" json:"id"`
	UserID          uuid.UUID `db:"user_id" json:"user_id"`
	Token           string    `db:"token" json:"token"`
	RemoteIP        *string   `db:"remote_ip" json:"remote_ip"`
	UserAgent       *string   `db:"user_agent" json:"user_agent"`
	ExpiresDatetime time.Time `db:"expires_datetime" json:"expires_datetime"`
	CreateDatetime  time.Time `db:"create_datetime" json:"create_datetime"`
}

type TOTPPending struct {
	ID              uuid.UUID `db:"id"`
	UserID          uuid.UUID `db:"user_id"`
	Token           string    `db:"token"`
	ExpiresDatetime time.Time `db:"expires_datetime"`
	FailedAttempts  int       `db:"failed_attempts"`
}

type PasswordReset struct {
	ID              uuid.UUID `db:"id"`
	UserID          uuid.UUID `db:"user_id"`
	Token           string    `db:"token"`
	ExpiresDatetime time.Time `db:"expires_datetime"`
	CreateDatetime  time.Time `db:"create_datetime"`
}
