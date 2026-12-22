package db

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestLookupMailboxByAddress(t *testing.T) {
	forEachTestDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()

		// 1. Setup seed data
		userID := uuid.Must(uuid.NewV7())
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO "user" (id, username, password_hash) VALUES (?, ?, ?)`), userID, "testuser", "hash")
		assert.NoError(t, err)

		mailboxID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox (id, name) VALUES (?, ?)`), mailboxID, "Inbox")
		assert.NoError(t, err)
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox_user (id, mailbox_id, user_id) VALUES (?, ?, ?)`), uuid.Must(uuid.NewV7()), mailboxID, userID)
		assert.NoError(t, err)

		mappingID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO address_mapping (id, address_pattern, mailbox_id, priority) VALUES (?, ?, ?, ?)`), mappingID, `.*@example.com`, mailboxID, 10)
		assert.NoError(t, err)

		t.Run("successful match", func(t *testing.T) {
			mb, mID, err := db.LookupMailboxByAddress(ctx, "hello@example.com")
			assert.NoError(t, err)
			assert.NotNil(t, mb)
			assert.Equal(t, mailboxID, mb.ID)
			assert.Equal(t, mappingID, mID)
		})

		t.Run("case-insensitive match", func(t *testing.T) {
			mb, mID, err := db.LookupMailboxByAddress(ctx, "Hello@Example.COM")
			assert.NoError(t, err)
			assert.NotNil(t, mb)
			assert.Equal(t, mailboxID, mb.ID)
			assert.Equal(t, mappingID, mID)
		})

		t.Run("higher priority overrides catch-all", func(t *testing.T) {
			specificMailboxID := uuid.Must(uuid.NewV7())
			_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox (id, name) VALUES (?, ?)`), specificMailboxID, "VIP")
			assert.NoError(t, err)

			specificMappingID := uuid.Must(uuid.NewV7())
			_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO address_mapping (id, address_pattern, mailbox_id, priority) VALUES (?, ?, ?, ?)`), specificMappingID, `^vip@example\.com$`, specificMailboxID, 20)
			assert.NoError(t, err)

			mb, mID, err := db.LookupMailboxByAddress(ctx, "VIP@example.com")
			assert.NoError(t, err)
			assert.NotNil(t, mb)
			assert.Equal(t, specificMailboxID, mb.ID)
			assert.Equal(t, specificMappingID, mID)
		})

		t.Run("no match", func(t *testing.T) {
			mb, mID, err := db.LookupMailboxByAddress(ctx, "hello@other.com")
			assert.Error(t, err)
			assert.Nil(t, mb)
			assert.Equal(t, uuid.Nil, mID)
		})

		t.Run("inactive mapping", func(t *testing.T) {
			_, err := db.ExecContext(ctx, db.Rebind(`UPDATE address_mapping SET is_active = FALSE WHERE id = ?`), mappingID)
			assert.NoError(t, err)

			mb, _, err := db.LookupMailboxByAddress(ctx, "hello@example.com")
			assert.Error(t, err)
			assert.Nil(t, mb)
		})
	})
}
