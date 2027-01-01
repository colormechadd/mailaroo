package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecurityHardeningDB(t *testing.T) {
	forEachTestDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()

		// Create two distinct users & mailboxes
		userA := &models.User{Username: "sec_alice", PasswordHash: "hashA", IsActive: true}
		require.NoError(t, db.CreateUserNoMailbox(ctx, userA))
		userB := &models.User{Username: "sec_bob", PasswordHash: "hashB", IsActive: true}
		require.NoError(t, db.CreateUserNoMailbox(ctx, userB))
		mbA := &models.Mailbox{Name: "Alice Inbox"}
		require.NoError(t, db.CreateMailbox(ctx, mbA, userA.ID))
		mbB := &models.Mailbox{Name: "Bob Inbox"}
		require.NoError(t, db.CreateMailbox(ctx, mbB, userB.ID))

		t.Run("UpdateFilterRule blocks cross-mailbox IDOR", func(t *testing.T) {
			origVal := "spam@bad.example"
			victimRule := &models.FilterRule{
				MailboxID: mbB.ID,
				Name:      "Bob Delete Rule",
				Priority:  1,
				IsActive:  true,
				MatchAll:  true,
				Action:    models.FilterActionDelete,
				Conditions: []models.FilterCondition{
					{Field: models.FilterFieldFrom, Operator: models.FilterOperatorIs, Value: &origVal},
				},
			}
			require.NoError(t, db.CreateFilterRule(ctx, victimRule))

			// Alice attempts to overwrite Bob's rule using Alice's mailbox ID
			hijackVal := "@"
			attackRule := &models.FilterRule{
				ID:        victimRule.ID,
				MailboxID: mbA.ID,
				Name:      "Hijacked",
				Priority:  0,
				IsActive:  true,
				MatchAll:  true,
				Action:    models.FilterActionDelete,
				Conditions: []models.FilterCondition{
					{Field: models.FilterFieldFrom, Operator: models.FilterOperatorContains, Value: &hijackVal},
				},
			}
			err := db.UpdateFilterRule(ctx, attackRule)
			assert.ErrorIs(t, err, sql.ErrNoRows)

			// Victim's rule and original condition must remain intact
			got, err := db.GetFilterRuleByID(ctx, victimRule.ID, mbB.ID)
			require.NoError(t, err)
			require.Len(t, got.Conditions, 1)
			require.NotNil(t, got.Conditions[0].Value)
			assert.Equal(t, "spam@bad.example", *got.Conditions[0].Value)
		})

		t.Run("ExpireAllWebmailSessionsForUser revokes sessions", func(t *testing.T) {
			exp := time.Now().UTC().Add(time.Hour)
			require.NoError(t, db.CreateWebmailSession(ctx, userA.ID, "tok-1", "1.1.1.1", "ua", exp))
			require.NoError(t, db.CreateWebmailSession(ctx, userA.ID, "tok-2", "1.1.1.2", "ua", exp))

			// Keep tok-2, expire tok-1
			require.NoError(t, db.ExpireAllWebmailSessionsForUser(ctx, userA.ID, "tok-2"))
			active, err := db.ListActiveSessions(ctx, userA.ID)
			require.NoError(t, err)
			require.Len(t, active, 1)
			assert.Equal(t, "tok-2", active[0].Token)

			// Expire all sessions
			require.NoError(t, db.ExpireAllWebmailSessionsForUser(ctx, userA.ID, ""))
			active, err = db.ListActiveSessions(ctx, userA.ID)
			require.NoError(t, err)
			assert.Empty(t, active)
		})

		t.Run("TOTP replay protection, atomic pending token, failure lockout, and backup code consumption", func(t *testing.T) {
			require.NoError(t, db.SaveTOTPSetup(ctx, userA.ID, "JBSWY3DPEHPK3PXP", []string{"hash-1", "hash-2"}))

			// Step monotonicity prevents replay
			accepted, err := db.RecordTOTPStep(ctx, userA.ID, 1000)
			require.NoError(t, err)
			assert.True(t, accepted)

			replayed, err := db.RecordTOTPStep(ctx, userA.ID, 1000)
			require.NoError(t, err)
			assert.False(t, replayed)

			older, err := db.RecordTOTPStep(ctx, userA.ID, 999)
			require.NoError(t, err)
			assert.False(t, older)

			newer, err := db.RecordTOTPStep(ctx, userA.ID, 1001)
			require.NoError(t, err)
			assert.True(t, newer)

			// Atomic backup code consumption by hash
			consumed, err := db.ConsumeTOTPBackupCode(ctx, userA.ID, "hash-1")
			require.NoError(t, err)
			assert.True(t, consumed)

			consumedAgain, err := db.ConsumeTOTPBackupCode(ctx, userA.ID, "hash-1")
			require.NoError(t, err)
			assert.False(t, consumedAgain)

			// Pending token failure cap revokes token at maxAttempts
			require.NoError(t, db.CreateTOTPPending(ctx, userA.ID, "pend-fail", time.Now().UTC().Add(5*time.Minute)))
			for i := 1; i < 3; i++ {
				revoked, err := db.IncrementTOTPPendingFailure(ctx, "pend-fail", 3)
				require.NoError(t, err)
				assert.False(t, revoked)
			}
			revoked, err := db.IncrementTOTPPendingFailure(ctx, "pend-fail", 3)
			require.NoError(t, err)
			assert.True(t, revoked)
			_, err = db.GetTOTPPendingByToken(ctx, "pend-fail")
			assert.Error(t, err)

			// Atomic ConsumeTOTPPending succeeds exactly once
			require.NoError(t, db.CreateTOTPPending(ctx, userA.ID, "pend-once", time.Now().UTC().Add(5*time.Minute)))
			p1, err := db.ConsumeTOTPPending(ctx, "pend-once")
			require.NoError(t, err)
			assert.Equal(t, userA.ID, p1.UserID)

			_, err = db.ConsumeTOTPPending(ctx, "pend-once")
			assert.Error(t, err)
		})
	})
}
