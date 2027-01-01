package db

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebDB(t *testing.T) {
	forEachTestDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()

		// Seed: two users, one mailbox owned by userID
		userID := uuid.Must(uuid.NewV7())
		otherUserID := uuid.Must(uuid.NewV7())
		_, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO "user" (id, username, password_hash) VALUES (?, ?, ?)`), userID, "webuser", "hash")
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO "user" (id, username, password_hash) VALUES (?, ?, ?)`), otherUserID, "other", "hash2")
		require.NoError(t, err)

		mailboxID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox (id, name) VALUES (?, ?)`), mailboxID, "Inbox")
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO mailbox_user (id, mailbox_id, user_id) VALUES (?, ?, ?)`), uuid.Must(uuid.NewV7()), mailboxID, userID)
		require.NoError(t, err)

		threadID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO thread (id, mailbox_id, subject) VALUES (?, ?, ?)`), threadID, mailboxID, "Test Thread")
		require.NoError(t, err)

		// Sending address
		saID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO sending_address (id, user_id, mailbox_id, address) VALUES (?, ?, ?, ?)`),
			saID, userID, mailboxID, "me@example.com")
		require.NoError(t, err)

		// Seed emails covering all filter cases with distinct timestamps for deterministic cursor pagination
		baseTime := time.Now().UTC().Add(-10 * time.Minute)
		seedIdx := 0
		seedEmail := func(msgID, from, direction, status string, isRead, isStar bool, bodyPlain string) uuid.UUID {
			seedIdx++
			id := uuid.Must(uuid.NewV7())
			_, err := db.ExecContext(ctx, db.Rebind(`
				INSERT INTO email (id, mailbox_id, thread_id, message_id, subject, from_address, to_address, storage_key, size, receive_datetime, direction, status, is_read, is_star, body_plain)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`), id, mailboxID, threadID, msgID, "Subject: "+msgID, from, "to@example.com", "key/"+msgID+".eml", 1024,
				baseTime.Add(time.Duration(seedIdx)*time.Second), direction, status, isRead, isStar, bodyPlain)
			require.NoError(t, err)
			return id
		}

		inboxEmailID := seedEmail("msg-inbox", "alice@example.com", "INBOUND", "INBOX", false, false, "unique searchable body content for test")
		readEmailID := seedEmail("msg-read", "bob@example.com", "INBOUND", "INBOX", true, false, "")
		starredEmailID := seedEmail("msg-starred", "carol@example.com", "INBOUND", "INBOX", false, true, "")
		quarantinedEmailID := seedEmail("msg-quar", "spammer@bad.com", "INBOUND", "QUARANTINED", false, false, "")
		deletedEmailID := seedEmail("msg-del", "gone@example.com", "INBOUND", "DELETED", false, false, "")
		sentEmailID := seedEmail("msg-sent", "me@example.com", "OUTBOUND", "INBOX", true, false, "")

		// Attachment on inboxEmail
		attID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO email_attachment (id, email_id, filename, content_type, size, storage_key) VALUES (?, ?, ?, ?, ?, ?)`),
			attID, inboxEmailID, "report.pdf", "application/pdf", 512, "key/report.pdf")
		require.NoError(t, err)

		// Ingestion + step linked to inboxEmail
		ingestionID := uuid.Must(uuid.NewV7())
		_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO ingestion (id, status) VALUES (?, ?)`), ingestionID, "accepted")
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, db.Rebind(`UPDATE email SET ingestion_id = ? WHERE id = ?`), ingestionID, inboxEmailID)
		require.NoError(t, err)
		stepID := uuid.Must(uuid.NewV7())
		err = db.CreateIngestionStep(ctx, &models.IngestionStep{
			ID:          stepID,
			IngestionID: ingestionID,
			StepName:    "ValidateSPF",
			Status:      "PASS",
			Details:     []byte(`{"result":"pass"}`),
			DurationMS:  12,
		})
		require.NoError(t, err)

		t.Run("GetUserByUsername", func(t *testing.T) {
			user, err := db.GetUserByUsername(ctx, "webuser")
			assert.NoError(t, err)
			assert.Equal(t, userID, user.ID)
			assert.Equal(t, "webuser", user.Username)

			_, err = db.GetUserByUsername(ctx, "nobody")
			assert.Error(t, err)
		})

		t.Run("GetUserByID", func(t *testing.T) {
			user, err := db.GetUserByID(ctx, userID)
			assert.NoError(t, err)
			assert.Equal(t, userID, user.ID)
			assert.Equal(t, "webuser", user.Username)

			_, err = db.GetUserByID(ctx, uuid.New())
			assert.Error(t, err)
		})

		t.Run("WebmailSession", func(t *testing.T) {
			token := "test-token-abc"
			remoteIP := "127.0.0.1"
			userAgent := "Mozilla/5.0"
			expires := time.Now().UTC().Add(1 * time.Hour).Round(time.Microsecond)

			err := db.CreateWebmailSession(ctx, userID, token, remoteIP, userAgent, expires)
			assert.NoError(t, err)

			session, err := db.GetWebmailSession(ctx, token)
			assert.NoError(t, err)
			assert.Equal(t, userID, session.UserID)
			assert.Equal(t, token, session.Token)
			assert.Equal(t, remoteIP, *session.RemoteIP)
			assert.Equal(t, userAgent, *session.UserAgent)
			assert.True(t, expires.Equal(session.ExpiresDatetime))

			active, err := db.ListActiveSessions(ctx, userID)
			assert.NoError(t, err)
			assert.Len(t, active, 1)

			err = db.ExpireWebmailSession(ctx, token)
			assert.NoError(t, err)

			session, err = db.GetWebmailSession(ctx, token)
			assert.NoError(t, err)
			assert.True(t, session.ExpiresDatetime.Before(time.Now().Add(time.Second)))
		})

		t.Run("TOTPBackupCodes", func(t *testing.T) {
			err := db.SaveTOTPSetup(ctx, userID, "SECRET123", []string{"hash1", "hash2", "hash3"})
			require.NoError(t, err)

			u, err := db.GetUserByID(ctx, userID)
			require.NoError(t, err)
			assert.True(t, u.TOTPEnabled)
			require.NotNil(t, u.TOTPSecret)
			assert.Equal(t, "SECRET123", *u.TOTPSecret)
			assert.Equal(t, models.StringArray{"hash1", "hash2", "hash3"}, u.TOTPBackupCodes)

			err = db.RemoveTOTPBackupCode(ctx, userID, 1)
			require.NoError(t, err)

			u, err = db.GetUserByID(ctx, userID)
			require.NoError(t, err)
			assert.Equal(t, models.StringArray{"hash1", "hash3"}, u.TOTPBackupCodes)

			err = db.RegenerateTOTPBackupCodes(ctx, userID, []string{"new1"})
			require.NoError(t, err)

			u, err = db.GetUserByID(ctx, userID)
			require.NoError(t, err)
			assert.Equal(t, models.StringArray{"new1"}, u.TOTPBackupCodes)

			err = db.DisableTOTP(ctx, userID)
			require.NoError(t, err)

			u, err = db.GetUserByID(ctx, userID)
			require.NoError(t, err)
			assert.False(t, u.TOTPEnabled)
			assert.Nil(t, u.TOTPSecret)
			assert.Empty(t, u.TOTPBackupCodes)
		})

		t.Run("GetMailboxesByUserID", func(t *testing.T) {
			boxes, err := db.GetMailboxesByUserID(ctx, userID)
			assert.NoError(t, err)
			assert.Len(t, boxes, 1)
			assert.Equal(t, mailboxID, boxes[0].ID)
			assert.Equal(t, "Inbox", boxes[0].Name)

			// other user has no mailboxes
			boxes, err = db.GetMailboxesByUserID(ctx, otherUserID)
			assert.NoError(t, err)
			assert.Empty(t, boxes)
		})

		t.Run("SearchEmails", func(t *testing.T) {
			search := func(view string) []models.Email {
				emails, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{View: view}, 50, nil, nil)
				assert.NoError(t, err)
				return emails
			}

			t.Run("all returns INBOX emails", func(t *testing.T) {
				ids := emailIDs(search("all"))
				assert.Contains(t, ids, inboxEmailID)
				assert.Contains(t, ids, readEmailID)
				assert.Contains(t, ids, starredEmailID)
				assert.NotContains(t, ids, quarantinedEmailID)
				assert.NotContains(t, ids, deletedEmailID)
			})

			t.Run("unread", func(t *testing.T) {
				ids := emailIDs(search("unread"))
				assert.Contains(t, ids, inboxEmailID)
				assert.NotContains(t, ids, readEmailID)
			})

			t.Run("read", func(t *testing.T) {
				ids := emailIDs(search("read"))
				assert.Contains(t, ids, readEmailID)
				assert.NotContains(t, ids, inboxEmailID)
			})

			t.Run("starred", func(t *testing.T) {
				ids := emailIDs(search("starred"))
				assert.Contains(t, ids, starredEmailID)
				assert.NotContains(t, ids, inboxEmailID)
			})

			t.Run("quarantined", func(t *testing.T) {
				ids := emailIDs(search("quarantined"))
				assert.Contains(t, ids, quarantinedEmailID)
				assert.NotContains(t, ids, inboxEmailID)
			})

			t.Run("deleted", func(t *testing.T) {
				ids := emailIDs(search("deleted"))
				assert.Contains(t, ids, deletedEmailID)
				assert.NotContains(t, ids, inboxEmailID)
			})

			t.Run("sent", func(t *testing.T) {
				ids := emailIDs(search("sent"))
				assert.Contains(t, ids, sentEmailID)
				assert.NotContains(t, ids, inboxEmailID)
			})

			t.Run("cursor pagination", func(t *testing.T) {
				emails, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{View: "all"}, 1, nil, nil)
				assert.NoError(t, err)
				assert.Len(t, emails, 1)

				if len(emails) > 0 {
					cursor := emails[0].ReceiveDatetime
					cursorID := emails[0].ID
					emails2, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{View: "all"}, 1, &cursor, &cursorID)
					assert.NoError(t, err)
					assert.Len(t, emails2, 1)
					assert.NotEqual(t, emails[0].ID, emails2[0].ID)
				}
			})

			t.Run("full-text search", func(t *testing.T) {
				results, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{Text: "searchable"}, 50, nil, nil)
				assert.NoError(t, err)
				if assert.NotEmpty(t, results) {
					assert.Equal(t, inboxEmailID, results[0].ID)
				}

				results, err = db.SearchEmails(ctx, mailboxID, userID, EmailFilter{Text: "unique content"}, 50, nil, nil)
				assert.NoError(t, err)
				if assert.NotEmpty(t, results) {
					assert.Equal(t, inboxEmailID, results[0].ID)
				}

				// Punctuation / operator characters should not cause FTS syntax errors.
				_, err = db.SearchEmails(ctx, mailboxID, userID, EmailFilter{Text: `alice@example.com NOT "foo-bar"`}, 50, nil, nil)
				assert.NoError(t, err)

				results, err = db.SearchEmails(ctx, mailboxID, userID, EmailFilter{Text: "xyzzynotaword"}, 50, nil, nil)
				assert.NoError(t, err)
				assert.Empty(t, results)

				// Other user gets nothing
				results, err = db.SearchEmails(ctx, mailboxID, otherUserID, EmailFilter{Text: "searchable"}, 50, nil, nil)
				assert.NoError(t, err)
				assert.Empty(t, results)

				// Deleted emails are excluded (default view="" excludes deleted)
				results, err = db.SearchEmails(ctx, mailboxID, userID, EmailFilter{From: "gone@example.com"}, 50, nil, nil)
				assert.NoError(t, err)
				assert.Empty(t, results)
			})

			t.Run("participant filter", func(t *testing.T) {
				results, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{Participant: "ALICE@example.com"}, 50, nil, nil)
				assert.NoError(t, err)
				ids := emailIDs(results)
				assert.Contains(t, ids, inboxEmailID)
				assert.NotContains(t, ids, deletedEmailID)
			})
		})

		t.Run("GetEmailByID", func(t *testing.T) {
			email, err := db.GetEmailByID(ctx, inboxEmailID)
			assert.NoError(t, err)
			assert.Equal(t, inboxEmailID, email.ID)
			assert.Equal(t, "alice@example.com", email.FromAddress)

			_, err = db.GetEmailByID(ctx, uuid.New())
			assert.Error(t, err)
		})

		t.Run("GetEmailByIDForUser", func(t *testing.T) {
			email, err := db.GetEmailByIDForUser(ctx, inboxEmailID, userID)
			assert.NoError(t, err)
			assert.Equal(t, inboxEmailID, email.ID)

			// other user cannot access this mailbox
			_, err = db.GetEmailByIDForUser(ctx, inboxEmailID, otherUserID)
			assert.Error(t, err)
		})

		t.Run("GetAttachmentsByEmailID", func(t *testing.T) {
			atts, err := db.GetAttachmentsByEmailID(ctx, inboxEmailID)
			assert.NoError(t, err)
			assert.Len(t, atts, 1)
			assert.Equal(t, attID, atts[0].ID)
			assert.Equal(t, "report.pdf", atts[0].Filename)
			assert.Equal(t, "application/pdf", atts[0].ContentType)

			atts, err = db.GetAttachmentsByEmailID(ctx, readEmailID)
			assert.NoError(t, err)
			assert.Empty(t, atts)
		})

		t.Run("GetAttachmentByIDForUser", func(t *testing.T) {
			att, err := db.GetAttachmentByIDForUser(ctx, attID, userID)
			assert.NoError(t, err)
			assert.Equal(t, attID, att.ID)
			assert.Equal(t, inboxEmailID, att.EmailID)

			// other user cannot access
			_, err = db.GetAttachmentByIDForUser(ctx, attID, otherUserID)
			assert.Error(t, err)

			// nonexistent attachment
			_, err = db.GetAttachmentByIDForUser(ctx, uuid.New(), userID)
			assert.Error(t, err)
		})

		t.Run("GetIngestionStepsByEmailID", func(t *testing.T) {
			steps, err := db.GetIngestionStepsByEmailID(ctx, inboxEmailID, userID)
			assert.NoError(t, err)
			assert.Len(t, steps, 1)
			assert.Equal(t, stepID, steps[0].ID)
			assert.Equal(t, "ValidateSPF", steps[0].StepName)
			assert.Equal(t, "PASS", steps[0].Status)
			assert.Equal(t, 12, steps[0].DurationMS)

			// other user cannot access
			steps, err = db.GetIngestionStepsByEmailID(ctx, inboxEmailID, otherUserID)
			assert.NoError(t, err)
			assert.Empty(t, steps)
		})

		t.Run("MarkEmailRead", func(t *testing.T) {
			err := db.MarkEmailRead(ctx, inboxEmailID, userID, true)
			assert.NoError(t, err)

			var isRead bool
			err = db.GetContext(ctx, &isRead, db.Rebind("SELECT is_read FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.True(t, isRead)

			err = db.MarkEmailRead(ctx, inboxEmailID, userID, false)
			assert.NoError(t, err)

			err = db.GetContext(ctx, &isRead, db.Rebind("SELECT is_read FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.False(t, isRead)

			// other user cannot mark
			err = db.MarkEmailRead(ctx, inboxEmailID, otherUserID, true)
			assert.NoError(t, err) // no error, but no rows affected
			err = db.GetContext(ctx, &isRead, db.Rebind("SELECT is_read FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.False(t, isRead) // unchanged
		})

		t.Run("BulkMarkEmailRead and BulkUpdateEmailStatus", func(t *testing.T) {
			err := db.BulkMarkEmailRead(ctx, []uuid.UUID{inboxEmailID, starredEmailID}, userID, true)
			require.NoError(t, err)

			var cnt int
			err = db.GetContext(ctx, &cnt, db.Rebind("SELECT COUNT(*) FROM email WHERE id IN (?, ?) AND is_read = TRUE"), inboxEmailID, starredEmailID)
			require.NoError(t, err)
			assert.Equal(t, 2, cnt)

			err = db.BulkMarkEmailRead(ctx, []uuid.UUID{inboxEmailID, starredEmailID}, userID, false)
			require.NoError(t, err)

			err = db.BulkUpdateEmailStatus(ctx, []uuid.UUID{inboxEmailID}, userID, models.StatusArchived)
			require.NoError(t, err)
			var status string
			err = db.GetContext(ctx, &status, db.Rebind("SELECT status FROM email WHERE id = ?"), inboxEmailID)
			require.NoError(t, err)
			assert.Equal(t, "ARCHIVED", status)

			err = db.BulkUpdateEmailStatus(ctx, []uuid.UUID{inboxEmailID}, userID, models.StatusInbox)
			require.NoError(t, err)
		})

		t.Run("MarkEmailStarred", func(t *testing.T) {
			err := db.MarkEmailStarred(ctx, inboxEmailID, userID, true)
			assert.NoError(t, err)

			var isStar bool
			err = db.GetContext(ctx, &isStar, db.Rebind("SELECT is_star FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.True(t, isStar)

			err = db.MarkEmailStarred(ctx, inboxEmailID, userID, false)
			assert.NoError(t, err)

			err = db.GetContext(ctx, &isStar, db.Rebind("SELECT is_star FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.False(t, isStar)
		})

		t.Run("UpdateEmailStatus", func(t *testing.T) {
			err := db.UpdateEmailStatus(ctx, inboxEmailID, userID, models.StatusDeleted)
			assert.NoError(t, err)

			var status string
			err = db.GetContext(ctx, &status, db.Rebind("SELECT status FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.Equal(t, "DELETED", status)

			// Restore
			err = db.UpdateEmailStatus(ctx, inboxEmailID, userID, models.StatusInbox)
			assert.NoError(t, err)

			// Other user cannot update
			err = db.UpdateEmailStatus(ctx, inboxEmailID, otherUserID, models.StatusDeleted)
			assert.NoError(t, err) // no error, but no rows affected
			err = db.GetContext(ctx, &status, db.Rebind("SELECT status FROM email WHERE id = ?"), inboxEmailID)
			assert.NoError(t, err)
			assert.Equal(t, "INBOX", status) // unchanged
		})

		t.Run("GetActiveSendingAddresses", func(t *testing.T) {
			addrs, err := db.GetActiveSendingAddresses(ctx, userID)
			assert.NoError(t, err)
			assert.Len(t, addrs, 1)
			assert.Equal(t, saID, addrs[0].ID)
			assert.Equal(t, "me@example.com", addrs[0].Address)

			addrs, err = db.GetActiveSendingAddresses(ctx, otherUserID)
			assert.NoError(t, err)
			assert.Empty(t, addrs)

			// Deactivated address is not returned
			_, _ = db.ExecContext(ctx, db.Rebind(`UPDATE sending_address SET is_active = FALSE WHERE id = ?`), saID)
			addrs, err = db.GetActiveSendingAddresses(ctx, userID)
			assert.NoError(t, err)
			assert.Empty(t, addrs)
			_, _ = db.ExecContext(ctx, db.Rebind(`UPDATE sending_address SET is_active = TRUE WHERE id = ?`), saID)
		})

		t.Run("IsAuthorizedSendingAddress", func(t *testing.T) {
			ok, err := db.IsAuthorizedSendingAddress(ctx, userID, "me@example.com")
			assert.NoError(t, err)
			assert.True(t, ok)

			ok, err = db.IsAuthorizedSendingAddress(ctx, userID, "notmine@example.com")
			assert.NoError(t, err)
			assert.False(t, ok)

			ok, err = db.IsAuthorizedSendingAddress(ctx, otherUserID, "me@example.com")
			assert.NoError(t, err)
			assert.False(t, ok)
		})

		t.Run("GetSendingAddressByID", func(t *testing.T) {
			sa, err := db.GetSendingAddressByID(ctx, saID, userID)
			assert.NoError(t, err)
			assert.Equal(t, saID, sa.ID)
			assert.Equal(t, "me@example.com", sa.Address)

			// Wrong user
			_, err = db.GetSendingAddressByID(ctx, saID, otherUserID)
			assert.Error(t, err)

			// Nonexistent
			_, err = db.GetSendingAddressByID(ctx, uuid.New(), userID)
			assert.Error(t, err)
		})

		t.Run("OutboundJobs", func(t *testing.T) {
			job, err := db.InsertOutboundJob(ctx, &inboxEmailID, "me@example.com", []string{"them@example.com"}, []byte("raw message"))
			require.NoError(t, err)
			assert.NotEqual(t, uuid.Nil, job.ID)
			assert.Equal(t, models.OutboundQueued, job.Status)
			assert.Equal(t, "me@example.com", job.FromAddress)
			assert.Equal(t, []string{"them@example.com"}, job.Recipients)
			assert.Equal(t, inboxEmailID, *job.EmailID)

			claimed, err := db.ClaimOutboundJobs(ctx, 10)
			require.NoError(t, err)
			require.Len(t, claimed, 1)
			assert.Equal(t, job.ID, claimed[0].ID)

			// Second claim finds nothing while SENDING.
			claimed2, err := db.ClaimOutboundJobs(ctx, 10)
			require.NoError(t, err)
			assert.Empty(t, claimed2)

			resp := "250 OK"
			require.NoError(t, db.InsertOutboundJobAttempt(ctx, job.ID, 1, "DELIVERED", &resp))
			require.NoError(t, db.UpdateOutboundJobDelivered(ctx, job.ID))

			attempts, err := db.GetOutboundJobAttemptsByJobID(ctx, job.ID)
			require.NoError(t, err)
			require.Len(t, attempts, 1)
			assert.Equal(t, "DELIVERED", attempts[0].Outcome)
			require.NotNil(t, attempts[0].ServerResponse)
			assert.Equal(t, "250 OK", *attempts[0].ServerResponse)
		})

		t.Run("FilterRules", func(t *testing.T) {
			val := "newsletter"
			rule := &models.FilterRule{
				ID:             uuid.Must(uuid.NewV7()),
				MailboxID:      mailboxID,
				Name:           "Archive newsletters",
				Priority:       1,
				IsActive:       true,
				MatchAll:       true,
				Action:         models.FilterActionArchive,
				StopProcessing: true,
				Conditions: []models.FilterCondition{
					{
						ID:       uuid.Must(uuid.NewV7()),
						Field:    models.FilterFieldSubject,
						Operator: models.FilterOperatorContains,
						Value:    &val,
					},
				},
			}
			require.NoError(t, db.CreateFilterRule(ctx, rule))

			rules, err := db.ListFilterRules(ctx, mailboxID)
			require.NoError(t, err)
			require.Len(t, rules, 1)
			assert.Equal(t, rule.Name, rules[0].Name)
			require.Len(t, rules[0].Conditions, 1)
			assert.Equal(t, "newsletter", *rules[0].Conditions[0].Value)

			fetched, err := db.GetFilterRuleByID(ctx, rule.ID, mailboxID)
			require.NoError(t, err)
			assert.Equal(t, rule.ID, fetched.ID)

			active, err := db.GetActiveFilterRulesForMailbox(ctx, mailboxID)
			require.NoError(t, err)
			require.Len(t, active, 1)

			require.NoError(t, db.DeleteFilterRule(ctx, rule.ID, mailboxID))
			rules, err = db.ListFilterRules(ctx, mailboxID)
			require.NoError(t, err)
			assert.Empty(t, rules)
		})

		t.Run("Contacts", func(t *testing.T) {
			created, err := db.CreateContact(ctx, models.Contact{
				MailboxID: mailboxID,
				FirstName: "Ada",
				LastName:  "Lovelace",
				Email:     "ada@example.com",
			})
			require.NoError(t, err)
			assert.NotEqual(t, uuid.Nil, created.ID)

			found, err := db.SearchContacts(ctx, mailboxID, "LOVELACE")
			require.NoError(t, err)
			require.Len(t, found, 1)
			assert.Equal(t, created.ID, found[0].ID)

			foundForUser, err := db.SearchContactsForUser(ctx, userID, "ada")
			require.NoError(t, err)
			require.Len(t, foundForUser, 1)

			require.NoError(t, db.ToggleContactFavorite(ctx, created.ID, mailboxID))
			c, err := db.GetContactByID(ctx, created.ID, mailboxID)
			require.NoError(t, err)
			assert.True(t, c.IsFavorite)

			// Upsert existing email should be a no-op
			require.NoError(t, db.UpsertContactFromEmail(ctx, mailboxID, "ada@example.com", "Other", "Name"))
			require.NoError(t, db.DeleteContact(ctx, created.ID, mailboxID))
		})

		t.Run("RateLimitAndGreylist", func(t *testing.T) {
			ip := net.ParseIP("203.0.113.42")
			until := time.Now().UTC().Add(time.Hour)
			require.NoError(t, db.AddIPBlock(ctx, ip, "abuse", &until))

			blocked, err := db.IsIPBlocked(ctx, ip)
			require.NoError(t, err)
			assert.True(t, blocked)

			blocks, err := db.ListIPBlocks(ctx)
			require.NoError(t, err)
			require.Len(t, blocks, 1)
			require.NoError(t, db.RemoveIPBlock(ctx, blocks[0].ID))

			pass, err := db.CheckAndUpdateGreylist(ctx, ip, "a@x.com", "b@y.com", time.Minute)
			require.NoError(t, err)
			assert.False(t, pass)

			pass, err = db.CheckAndUpdateGreylist(ctx, ip, "a@x.com", "b@y.com", 0)
			require.NoError(t, err)
			assert.True(t, pass)

			require.NoError(t, db.PurgeExpiredRateLimitData(ctx))

			cnt, err := db.CountOutboundByUserHour(ctx, userID)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, cnt, 0)
		})

		t.Run("CategoryCountsPurgeDKIMAndTokens", func(t *testing.T) {
			require.NoError(t, db.UpdateEmailCategory(ctx, inboxEmailID, userID, "personal"))
			catCounts, err := db.CountEmailsByCategory(ctx, mailboxID, userID, "all")
			require.NoError(t, err)
			assert.Equal(t, 1, catCounts["personal"])

			unreadCount, err := db.CountEmailsByMailboxID(ctx, mailboxID, "unread")
			require.NoError(t, err)
			assert.GreaterOrEqual(t, unreadCount, 1)

			// Purge queries
			purgeList, err := db.GetEmailsForPurge(ctx, time.Now().UTC().Add(time.Hour))
			require.NoError(t, err)
			assert.NotEmpty(t, purgeList)
			require.NoError(t, db.DeletePurgedEmail(ctx, deletedEmailID))
			_, err = db.GetEmailByID(ctx, deletedEmailID)
			assert.Error(t, err)

			// Moving an old (>30d) email to Trash bumps update_datetime so it gets a full 30-day grace period
			oldEmailID := uuid.Must(uuid.NewV7())
			require.NoError(t, db.CreateEmail(ctx, &models.Email{
				ID:              oldEmailID,
				MailboxID:       mailboxID,
				MessageID:       "<old-email@example.com>",
				Subject:         "Old Email",
				FromAddress:     "sender@example.com",
				ToAddress:       "me@example.com",
				StorageKey:      mailboxID.String() + "/" + oldEmailID.String() + "/processed.eml",
				Size:            50,
				ReceiveDatetime: time.Now().UTC().AddDate(0, 0, -60),
				Direction:       models.DirectionInbound,
				Status:          models.StatusInbox,
			}))
			_, err = db.ExecContext(ctx, db.Rebind(`UPDATE email SET update_datetime = ? WHERE id = ?`), time.Now().UTC().AddDate(0, 0, -60), oldEmailID)
			require.NoError(t, err)
			require.NoError(t, db.UpdateEmailStatus(ctx, oldEmailID, userID, models.StatusDeleted))
			purgeAfterSoftDelete, err := db.GetEmailsForPurge(ctx, time.Now().UTC().AddDate(0, 0, -30))
			require.NoError(t, err)
			assert.NotContains(t, emailIDs(purgeAfterSoftDelete), oldEmailID)

			// Same check for BulkUpdateEmailStatus
			_, err = db.ExecContext(ctx, db.Rebind(`UPDATE email SET status = 'INBOX', update_datetime = ? WHERE id = ?`), time.Now().UTC().AddDate(0, 0, -60), oldEmailID)
			require.NoError(t, err)
			require.NoError(t, db.BulkUpdateEmailStatus(ctx, []uuid.UUID{oldEmailID}, userID, models.StatusDeleted))
			purgeAfterBulkDelete, err := db.GetEmailsForPurge(ctx, time.Now().UTC().AddDate(0, 0, -30))
			require.NoError(t, err)
			assert.NotContains(t, emailIDs(purgeAfterBulkDelete), oldEmailID)
			require.NoError(t, db.DeletePurgedEmail(ctx, oldEmailID))

			// Password reset & TOTP pending tokens
			require.NoError(t, db.CreatePasswordReset(ctx, userID, "reset-tok", time.Now().UTC().Add(time.Hour)))
			pr, err := db.GetPasswordResetByToken(ctx, "reset-tok")
			require.NoError(t, err)
			assert.Equal(t, userID, pr.UserID)
			require.NoError(t, db.DeletePasswordReset(ctx, "reset-tok"))

			require.NoError(t, db.CreateTOTPPending(ctx, userID, "totp-tok", time.Now().UTC().Add(time.Hour)))
			tp, err := db.GetTOTPPendingByToken(ctx, "totp-tok")
			require.NoError(t, err)
			assert.Equal(t, userID, tp.UserID)
			require.NoError(t, db.DeleteTOTPPending(ctx, "totp-tok"))

			// DKIM keys + admin user toggles
			dkimID := uuid.Must(uuid.NewV7())
			require.NoError(t, db.InsertDKIMKey(ctx, &models.DKIMKey{
				ID:       dkimID,
				Domain:   "example.com",
				Selector: "mailaroo",
				KeyData:  []byte("encrypted-key-bytes"),
				IsActive: true,
			}))
			dkimKey, err := db.GetActiveDKIMKey(ctx, "example.com", nil)
			require.NoError(t, err)
			assert.Equal(t, []byte("encrypted-key-bytes"), dkimKey.KeyData)
			require.NoError(t, db.UpdateDKIMKeyData(ctx, dkimID, []byte("rotated-key")))
			keys, err := db.ListDKIMKeys(ctx)
			require.NoError(t, err)
			assert.Len(t, keys, 1)

			require.NoError(t, db.ToggleUserAdmin(ctx, userID))
			require.NoError(t, db.ToggleUserActive(ctx, userID))
			require.NoError(t, db.ToggleUserActive(ctx, userID))
			require.NoError(t, db.UpdateUserRecoveryEmail(ctx, userID, "rec@example.com"))
			require.NoError(t, db.ValidateAddressPattern(ctx, `^.*@example\.com$`))
			assert.Error(t, db.ValidateAddressPattern(ctx, `[invalid`))
		})

		t.Run("BulkPermanentlyDeleteEmails", func(t *testing.T) {
			trashEmailID := uuid.Must(uuid.NewV7())
			bodyPlain := "trash permanent body"
			require.NoError(t, db.CreateEmail(ctx, &models.Email{
				ID:              trashEmailID,
				MailboxID:       mailboxID,
				MessageID:       "<trash-perm@example.com>",
				Subject:         "Trash Permanent",
				FromAddress:     "sender@example.com",
				ToAddress:       "me@example.com",
				StorageKey:      mailboxID.String() + "/" + trashEmailID.String() + "/processed.eml",
				Size:            100,
				BodyPlain:       &bodyPlain,
				ReceiveDatetime: time.Now().UTC(),
				Direction:       models.DirectionInbound,
				Status:          models.StatusDeleted,
			}))
			attKey := mailboxID.String() + "/" + trashEmailID.String() + "/att1"
			require.NoError(t, db.CreateAttachment(ctx, &models.EmailAttachment{
				ID:          uuid.Must(uuid.NewV7()),
				EmailID:     trashEmailID,
				Filename:    "doc.pdf",
				ContentType: "application/pdf",
				Size:        42,
				StorageKey:  attKey,
			}))

			// Unauthorized user cannot permanently delete
			keys, err := db.BulkPermanentlyDeleteEmails(ctx, []uuid.UUID{trashEmailID}, mailboxID, otherUserID)
			require.NoError(t, err)
			assert.Empty(t, keys)

			// Non-deleted inbox email is ignored even if passed in the list; deleted email + attachment are removed
			keys, err = db.BulkPermanentlyDeleteEmails(ctx, []uuid.UUID{trashEmailID, inboxEmailID}, mailboxID, userID)
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{
				mailboxID.String() + "/" + trashEmailID.String() + "/processed.eml",
				attKey,
			}, keys)

			// Deleted email and its attachments are gone
			_, err = db.GetEmailByID(ctx, trashEmailID)
			assert.Error(t, err)
			atts, err := db.GetAttachmentsByEmailID(ctx, trashEmailID)
			require.NoError(t, err)
			assert.Empty(t, atts)

			// Inbox email was untouched
			inboxStillHere, err := db.GetEmailByID(ctx, inboxEmailID)
			require.NoError(t, err)
			assert.Equal(t, models.StatusInbox, inboxStillHere.Status)
		})

		t.Run("EmptyTrash", func(t *testing.T) {
			t1 := uuid.Must(uuid.NewV7())
			t2 := uuid.Must(uuid.NewV7())
			for _, id := range []uuid.UUID{t1, t2} {
				require.NoError(t, db.CreateEmail(ctx, &models.Email{
					ID:              id,
					MailboxID:       mailboxID,
					MessageID:       "<empty-trash-" + id.String() + "@example.com>",
					Subject:         "Trash Item",
					FromAddress:     "sender@example.com",
					ToAddress:       "me@example.com",
					StorageKey:      mailboxID.String() + "/" + id.String() + "/processed.eml",
					Size:            50,
					ReceiveDatetime: time.Now().UTC(),
					Direction:       models.DirectionInbound,
					Status:          models.StatusDeleted,
				}))
			}
			attKey := mailboxID.String() + "/" + t1.String() + "/att1"
			require.NoError(t, db.CreateAttachment(ctx, &models.EmailAttachment{
				ID:          uuid.Must(uuid.NewV7()),
				EmailID:     t1,
				Filename:    "trash.pdf",
				ContentType: "application/pdf",
				Size:        12,
				StorageKey:  attKey,
			}))

			// Unauthorized user cannot empty trash
			keys, err := db.EmptyTrash(ctx, mailboxID, otherUserID)
			require.NoError(t, err)
			assert.Empty(t, keys)

			// Authorized user empties trash
			keys, err = db.EmptyTrash(ctx, mailboxID, userID)
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{
				mailboxID.String() + "/" + t1.String() + "/processed.eml",
				mailboxID.String() + "/" + t2.String() + "/processed.eml",
				attKey,
			}, keys)

			// Trash is now empty, inbox untouched
			remaining, err := db.SearchEmails(ctx, mailboxID, userID, EmailFilter{View: "deleted"}, 50, nil, nil)
			require.NoError(t, err)
			assert.Empty(t, remaining)
			inboxStillHere, err := db.GetEmailByID(ctx, inboxEmailID)
			require.NoError(t, err)
			assert.Equal(t, models.StatusInbox, inboxStillHere.Status)
		})

		t.Run("Drafts", func(t *testing.T) {
			draft := models.Draft{
				MailboxID: mailboxID,
				UserID:    userID,
				ToAddress: "recipient@example.com",
				Subject:   "Hello there",
				Body:      "Draft body text",
			}

			created, err := db.CreateDraft(ctx, draft)
			assert.NoError(t, err)
			assert.NotEqual(t, uuid.Nil, created.ID)
			assert.Equal(t, "Hello there", created.Subject)
			assert.Equal(t, userID, created.UserID)

			draftID := created.ID

			// GetDraftByIDForUser
			fetched, err := db.GetDraftByIDForUser(ctx, draftID, userID)
			assert.NoError(t, err)
			assert.Equal(t, draftID, fetched.ID)
			assert.Equal(t, "recipient@example.com", fetched.ToAddress)

			// Other user cannot fetch
			_, err = db.GetDraftByIDForUser(ctx, draftID, otherUserID)
			assert.Error(t, err)

			// UpdateDraft
			fetched.Subject = "Updated subject"
			fetched.Body = "Updated body"
			err = db.UpdateDraft(ctx, *fetched)
			assert.NoError(t, err)

			updated, err := db.GetDraftByIDForUser(ctx, draftID, userID)
			assert.NoError(t, err)
			assert.Equal(t, "Updated subject", updated.Subject)
			assert.Equal(t, "Updated body", updated.Body)

			// CountDraftsByMailboxID
			count, err := db.CountDraftsByMailboxID(ctx, mailboxID, userID)
			assert.NoError(t, err)
			assert.Equal(t, 1, count)

			// GetDraftsByMailboxID
			drafts, err := db.GetDraftsByMailboxID(ctx, mailboxID, userID)
			assert.NoError(t, err)
			assert.Len(t, drafts, 1)
			assert.Equal(t, draftID, drafts[0].ID)

			// Other user sees nothing
			drafts, err = db.GetDraftsByMailboxID(ctx, mailboxID, otherUserID)
			assert.NoError(t, err)
			assert.Empty(t, drafts)

			// DeleteDraft
			err = db.DeleteDraft(ctx, draftID, userID)
			assert.NoError(t, err)

			_, err = db.GetDraftByIDForUser(ctx, draftID, userID)
			assert.Error(t, err)

			count, err = db.CountDraftsByMailboxID(ctx, mailboxID, userID)
			assert.NoError(t, err)
			assert.Equal(t, 0, count)
		})
	})
}

func TestSQLiteConcurrency(t *testing.T) {
	database, cleanup := setupSQLiteTestDB(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.Must(uuid.NewV7())
	require.NoError(t, database.CreateUser(ctx, &models.User{
		ID:           userID,
		Username:     "concurrent",
		PasswordHash: "hash",
		IsActive:     true,
	}))
	boxes, err := database.GetMailboxesByUserID(ctx, userID)
	require.NoError(t, err)
	mailboxID := boxes[0].ID

	var wg sync.WaitGroup
	errs := make(chan error, 40)

	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			_, err := database.CreateDraft(ctx, models.Draft{
				MailboxID: mailboxID,
				UserID:    userID,
				Subject:   "Concurrent draft",
			})
			if err != nil {
				errs <- err
			}
		}(i)
		go func() {
			defer wg.Done()
			if _, err := database.GetDraftsByMailboxID(ctx, mailboxID, userID); err != nil {
				errs <- err
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	count, err := database.CountDraftsByMailboxID(ctx, mailboxID, userID)
	require.NoError(t, err)
	assert.Equal(t, 10, count)
}

func TestDetectDialectAndStringArray(t *testing.T) {
	assert.Equal(t, DialectSQLite, DetectDialect("sqlite://./data/mailaroo.db"))
	assert.Equal(t, DialectSQLite, DetectDialect("sqlite:///tmp/test.db"))
	assert.Equal(t, DialectSQLite, DetectDialect("sqlite://:memory:"))
	assert.Equal(t, DialectSQLite, DetectDialect("file:test.db"))
	assert.Equal(t, DialectSQLite, DetectDialect(":memory:"))
	assert.Equal(t, DialectPostgres, DetectDialect("postgres://user:pass@localhost:5432/mailaroo"))
	assert.Equal(t, DialectPostgres, DetectDialect("postgresql://user:pass@localhost:5432/mailaroo"))

	var a models.StringArray
	require.NoError(t, a.Scan(`{"$2a$10$abc","foo,bar","baz\"qux"}`))
	assert.Equal(t, models.StringArray{"$2a$10$abc", "foo,bar", `baz"qux`}, a)

	require.NoError(t, a.Scan(`["$2a$10$abc","second"]`))
	assert.Equal(t, models.StringArray{"$2a$10$abc", "second"}, a)

	require.NoError(t, a.Scan(`{}`))
	assert.Empty(t, a)

	require.NoError(t, a.Scan(`[]`))
	assert.Empty(t, a)
}

// emailIDs extracts IDs from a slice of emails for assertion convenience.
func emailIDs(emails []models.Email) []uuid.UUID {
	ids := make([]uuid.UUID, len(emails))
	for i, e := range emails {
		ids[i] = e.ID
	}
	return ids
}
