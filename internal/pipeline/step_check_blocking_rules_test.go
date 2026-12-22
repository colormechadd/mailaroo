package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCheckBlockingRules(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	p := &Pipeline{db: mockDB}

	mailboxID := uuid.New()
	ictx := &IngestionContext{
		TargetMailboxID: mailboxID,
		FromAddress:     "spam@bad.com",
	}

	t.Run("blocked", func(t *testing.T) {
		rule := &models.MailboxBlockRule{ID: uuid.New(), MailboxID: mailboxID, AddressPattern: `.*@bad.com`}
		mockDB.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "spam@bad.com").Return(rule, nil).Once()
		status, details, err := CheckBlockingRules(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusFail, status)
		d := details.(map[string]any)
		assert.Equal(t, true, d["blocked"])
		assert.Equal(t, rule.ID, d["rule_id"])
		assert.Equal(t, rule.AddressPattern, d["address_pattern"])
		mockDB.AssertExpectations(t)
	})

	t.Run("not blocked", func(t *testing.T) {
		mockDB.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "spam@bad.com").Return(nil, nil).Once()
		status, _, err := CheckBlockingRules(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		mockDB.AssertExpectations(t)
	})
}

func TestCheckHeaderBlockingRules(t *testing.T) {
	ctx := context.Background()
	mailboxID := uuid.New()

	t.Run("skipped when header From matches envelope From (case-insensitive)", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB}
		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			FromAddress:     "sender@example.com",
			RawMessage:      []byte("From: Sender Name <SENDER@EXAMPLE.COM>\r\nSubject: Hi\r\n\r\nHello"),
		}

		status, _, err := CheckHeaderBlockingRules(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "IsBlockedByMailboxRules", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("skipped when header From is empty", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB}
		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			FromAddress:     "",
			RawMessage:      []byte("Subject: Hi\r\n\r\nHello"),
		}

		status, _, err := CheckHeaderBlockingRules(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "IsBlockedByMailboxRules", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("blocked when header From differs from envelope From and matches rule", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB}
		rule := &models.MailboxBlockRule{ID: uuid.New(), MailboxID: mailboxID, AddressPattern: `.*@spoofed.com`}
		mockDB.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "ceo@spoofed.com").Return(rule, nil).Once()

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			FromAddress:     "bounce@mailer.example.net",
			RawMessage:      []byte("From: CEO <ceo@spoofed.com>\r\nSubject: Wire transfer\r\n\r\nUrgent"),
		}

		status, details, err := CheckHeaderBlockingRules(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusFail, status)
		d := details.(map[string]any)
		assert.Equal(t, true, d["blocked"])
		assert.Equal(t, "ceo@spoofed.com", d["header_from"])
		assert.Equal(t, rule.ID, d["rule_id"])
		assert.Equal(t, rule.AddressPattern, d["address_pattern"])
		mockDB.AssertExpectations(t)
	})

	t.Run("passed when header From differs and is not blocked", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB}
		mockDB.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "newsletter@good.com").Return(nil, nil).Once()

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			FromAddress:     "bounces@esp.example.net",
			RawMessage:      []byte("From: Newsletter <newsletter@good.com>\r\nSubject: News\r\n\r\nHello"),
		}

		status, details, err := CheckHeaderBlockingRules(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		d := details.(map[string]any)
		assert.Equal(t, false, d["blocked"])
		assert.Equal(t, "newsletter@good.com", d["header_from"])
		mockDB.AssertExpectations(t)
	})

	t.Run("db error returns StatusError", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB}
		mockDB.On("IsBlockedByMailboxRules", mock.Anything, mailboxID, "newsletter@good.com").Return(nil, errors.New("db down")).Once()

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			FromAddress:     "bounces@esp.example.net",
			RawMessage:      []byte("From: newsletter@good.com\r\nSubject: News\r\n\r\nHello"),
		}

		status, _, err := CheckHeaderBlockingRules(ctx, p, ictx)
		assert.Error(t, err)
		assert.Equal(t, StatusError, status)
		mockDB.AssertExpectations(t)
	})
}
