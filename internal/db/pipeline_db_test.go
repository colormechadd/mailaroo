package db

import (
	"context"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineDB(t *testing.T) {
	forEachTestDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()

		// Seed user and mailbox
		userID := uuid.Must(uuid.NewV7())
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO "user" (id, username, password_hash) VALUES (?, ?, ?)`), userID, "puser", "hash")
		require.NoError(t, err)
		mailboxID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox (id, name) VALUES (?, ?)`), mailboxID, "PBox")
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox_user (id, mailbox_id, user_id) VALUES (?, ?, ?)`), uuid.Must(uuid.NewV7()), mailboxID, userID)
		require.NoError(t, err)

		t.Run("CreateIngestion and UpdateStatus", func(t *testing.T) {
			ingestionID := uuid.Must(uuid.NewV7())
			from := "sender@test.com"
			ing := &models.Ingestion{
				ID:          ingestionID,
				FromAddress: &from,
				Status:      "processing",
			}
			err := db.CreateIngestion(ctx, ing)
			assert.NoError(t, err)

			err = db.UpdateIngestionStatus(ctx, ingestionID, "accepted")
			assert.NoError(t, err)

			var status string
			err = db.GetContext(ctx, &status, db.Rebind("SELECT status FROM ingestion WHERE id = ?"), ingestionID)
			assert.NoError(t, err)
			assert.Equal(t, "accepted", status)
		})

		t.Run("CreateEmail and Threading", func(t *testing.T) {
			threadID := uuid.Must(uuid.NewV7())
			err := db.CreateThread(ctx, &models.Thread{ID: threadID, MailboxID: mailboxID, Subject: "Thread 1"})
			assert.NoError(t, err)

			msgID := "msg-123"
			email := &models.Email{
				ID:              uuid.Must(uuid.NewV7()),
				MailboxID:       mailboxID,
				ThreadID:        &threadID,
				MessageID:       msgID,
				FromAddress:     "a@b.com",
				ToAddress:       "c@d.com",
				StorageKey:      "key",
				Size:            100,
				ReceiveDatetime: time.Now().UTC(),
				Direction:       models.DirectionInbound,
				Status:          models.StatusInbox,
			}
			err = db.CreateEmail(ctx, email)
			assert.NoError(t, err)

			// Test FindThreadIDByMessageIDs
			foundThreadID, err := db.FindThreadIDByMessageIDs(ctx, mailboxID, []string{msgID, "other"})
			assert.NoError(t, err)
			assert.Equal(t, threadID, foundThreadID)
		})

		t.Run("IsBlockedByMailboxRules", func(t *testing.T) {
			err := db.CreateBlockRule(ctx, mailboxID, userID, `.*@spam.com`)
			assert.NoError(t, err)

			rule, err := db.IsBlockedByMailboxRules(ctx, mailboxID, "bad@spam.com")
			assert.NoError(t, err)
			assert.NotNil(t, rule)

			rule, err = db.IsBlockedByMailboxRules(ctx, mailboxID, "good@friend.com")
			assert.NoError(t, err)
			assert.Nil(t, rule)
		})
	})
}
