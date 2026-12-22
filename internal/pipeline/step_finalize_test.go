package pipeline

import (
	"context"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestFinalize(t *testing.T) {
	ctx := context.Background()
	mockDB := new(MockDB)
	p := &Pipeline{db: mockDB}

	emailID := uuid.New()

	t.Run("no filter action → inbox", func(t *testing.T) {
		ictx := &IngestionContext{EmailID: emailID}
		mockDB.On("SetEmailFields", mock.Anything, emailID, false, false, models.StatusInbox).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.Equal(t, models.StatusInbox, ictx.FinalStatus)
		mockDB.AssertExpectations(t)
	})

	t.Run("archive action", func(t *testing.T) {
		ictx := &IngestionContext{EmailID: emailID, FilterAction: models.FilterActionArchive}
		mockDB.On("SetEmailFields", mock.Anything, emailID, false, false, models.StatusArchived).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.Equal(t, models.StatusArchived, ictx.FinalStatus)
		mockDB.AssertExpectations(t)
	})

	t.Run("star action", func(t *testing.T) {
		ictx := &IngestionContext{EmailID: emailID, FilterAction: models.FilterActionStar}
		mockDB.On("SetEmailFields", mock.Anything, emailID, false, true, models.StatusInbox).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		mockDB.AssertExpectations(t)
	})

	t.Run("multiple actions combine flags and status", func(t *testing.T) {
		ictx := &IngestionContext{
			EmailID: emailID,
			FilterActions: []string{
				models.FilterActionMarkRead,
				models.FilterActionStar,
				models.FilterActionArchive,
			},
		}
		mockDB.On("SetEmailFields", mock.Anything, emailID, true, true, models.StatusArchived).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.True(t, ictx.IsRead)
		mockDB.AssertExpectations(t)
	})

	t.Run("quarantined cannot be downgraded by mark_read, star, or archive", func(t *testing.T) {
		ictx := &IngestionContext{
			EmailID:     emailID,
			Quarantined: true,
			FilterActions: []string{
				models.FilterActionMarkRead,
				models.FilterActionStar,
				models.FilterActionArchive,
			},
		}
		mockDB.On("SetEmailFields", mock.Anything, emailID, true, true, models.StatusQuarantined).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.True(t, ictx.IsRead)
		mockDB.AssertExpectations(t)
	})

	t.Run("quarantined without filter actions stays quarantined", func(t *testing.T) {
		ictx := &IngestionContext{
			EmailID:     emailID,
			Quarantined: true,
		}
		mockDB.On("SetEmailFields", mock.Anything, emailID, false, false, models.StatusQuarantined).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		mockDB.AssertExpectations(t)
	})

	t.Run("quarantined can be overridden by delete", func(t *testing.T) {
		ictx := &IngestionContext{
			EmailID:     emailID,
			Quarantined: true,
			FilterActions: []string{
				models.FilterActionArchive,
				models.FilterActionDelete,
			},
		}
		mockDB.On("SetEmailFields", mock.Anything, emailID, false, false, models.StatusDeleted).Return(nil).Once()
		status, _, err := Finalize(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.Equal(t, models.StatusDeleted, ictx.FinalStatus)
		mockDB.AssertExpectations(t)
	})
}
