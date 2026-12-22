package pipeline

import (
	"context"
	"log/slog"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestNotify(t *testing.T) {
	ctx := context.Background()
	mailboxID := uuid.New()
	user1 := uuid.New()
	user2 := uuid.New()

	t.Run("unread inbox email notifies all mailbox users", func(t *testing.T) {
		mockDB := new(MockDB)
		mockHub := new(MockHub)
		p := &Pipeline{db: mockDB, hub: mockHub, logger: slog.With("service", "pipeline")}

		mockDB.On("GetMailboxUserIDs", mock.Anything, mailboxID).Return([]uuid.UUID{user1, user2}, nil).Once()
		mockHub.On("Broadcast", Event{UserID: user1, MailboxID: mailboxID, Type: "new-mail"}).Return().Once()
		mockHub.On("Broadcast", Event{UserID: user2, MailboxID: mailboxID, Type: "new-mail"}).Return().Once()

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			IsRead:          false,
			FinalStatus:     models.StatusInbox,
		}
		status, _, err := Notify(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		mockDB.AssertExpectations(t)
		mockHub.AssertExpectations(t)
	})

	t.Run("read email skips notification", func(t *testing.T) {
		mockDB := new(MockDB)
		mockHub := new(MockHub)
		p := &Pipeline{db: mockDB, hub: mockHub, logger: slog.With("service", "pipeline")}

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			IsRead:          true,
			FinalStatus:     models.StatusInbox,
		}
		status, _, err := Notify(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "GetMailboxUserIDs", mock.Anything, mock.Anything)
		mockHub.AssertNotCalled(t, "Broadcast", mock.Anything)
	})

	for _, st := range []models.EmailStatus{models.StatusQuarantined, models.StatusDeleted, models.StatusArchived} {
		t.Run("non-inbox status skips notification: "+string(st), func(t *testing.T) {
			mockDB := new(MockDB)
			mockHub := new(MockHub)
			p := &Pipeline{db: mockDB, hub: mockHub, logger: slog.With("service", "pipeline")}

			ictx := &IngestionContext{
				TargetMailboxID: mailboxID,
				IsRead:          false,
				FinalStatus:     st,
			}
			status, _, err := Notify(ctx, p, ictx)
			require.NoError(t, err)
			assert.Equal(t, StatusSkipped, status)
			mockDB.AssertNotCalled(t, "GetMailboxUserIDs", mock.Anything, mock.Anything)
			mockHub.AssertNotCalled(t, "Broadcast", mock.Anything)
		})
	}

	t.Run("nil hub skips safely", func(t *testing.T) {
		mockDB := new(MockDB)
		p := &Pipeline{db: mockDB, hub: nil, logger: slog.With("service", "pipeline")}

		ictx := &IngestionContext{
			TargetMailboxID: mailboxID,
			IsRead:          false,
			FinalStatus:     models.StatusInbox,
		}
		status, _, err := Notify(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		mockDB.AssertNotCalled(t, "GetMailboxUserIDs", mock.Anything, mock.Anything)
	})
}
