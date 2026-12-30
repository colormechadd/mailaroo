package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/colormechadd/mailaroo/internal/classifier"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestClassifyEmail(t *testing.T) {
	ctx := context.Background()

	t.Run("skipped when classifier is disabled", func(t *testing.T) {
		p := &Pipeline{}
		ictx := &IngestionContext{EmailID: uuid.Must(uuid.NewV7())}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusSkipped, status)
		assert.Nil(t, details)
	})

	t.Run("pass when classifier assigns a category", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(classifier.Newsletter, nil).Once()
		mockDB.On("SetEmailCategory", mock.Anything, emailID, classifier.Newsletter).Return(nil).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Weekly Digest\r\n\r\nNews"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.Equal(t, string(classifier.Newsletter), ictx.Category)
		assert.Equal(t, map[string]any{"category": classifier.Newsletter}, details)
		mockCls.AssertExpectations(t)
		mockDB.AssertExpectations(t)
	})

	t.Run("neutral when classifier returns unrecognized category", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(
			classifier.Category(""),
			&classifier.UnrecognizedCategoryError{Raw: "none"},
		).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Misc\r\n\r\nHello"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusNeutral, status)
		assert.Empty(t, ictx.Category)
		assert.Equal(t, map[string]any{
			"category":     "",
			"raw_response": "none",
		}, details)
		mockCls.AssertExpectations(t)
		mockDB.AssertNotCalled(t, "SetEmailCategory", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("neutral when classifier returns empty response", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(
			classifier.Category(""),
			&classifier.UnrecognizedCategoryError{Raw: ""},
		).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Empty\r\n\r\nHello"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusNeutral, status)
		assert.Equal(t, map[string]any{
			"category": "",
			"reason":   "empty_response",
		}, details)
		mockCls.AssertExpectations(t)
		mockDB.AssertNotCalled(t, "SetEmailCategory", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("neutral when classifier returns empty category without error", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(classifier.Category(""), nil).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Uncategorized\r\n\r\nHello"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusNeutral, status)
		assert.Equal(t, map[string]any{"category": ""}, details)
		mockDB.AssertNotCalled(t, "SetEmailCategory", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("neutral with error details when classifier provider fails", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(
			classifier.Category(""),
			errors.New("classifier: api error (status 429): rate limited"),
		).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Hello\r\n\r\nBody"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusNeutral, status)
		assert.Equal(t, map[string]any{
			"error": "classifier: api error (status 429): rate limited",
		}, details)
		mockDB.AssertNotCalled(t, "SetEmailCategory", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("error when saving category fails", func(t *testing.T) {
		mockDB := new(MockDB)
		mockCls := new(MockClassifier)
		emailID := uuid.Must(uuid.NewV7())
		dbErr := errors.New("db write failed")

		mockCls.On("Classify", mock.Anything, mock.Anything).Return(classifier.Personal, nil).Once()
		mockDB.On("SetEmailCategory", mock.Anything, emailID, classifier.Personal).Return(dbErr).Once()

		p := &Pipeline{db: mockDB, classifier: mockCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Hi\r\n\r\nBody"),
		}

		status, _, err := ClassifyEmail(ctx, p, ictx)
		assert.ErrorIs(t, err, dbErr)
		assert.Equal(t, StatusError, status)
	})

	t.Run("pass records confidence and probabilities for detailed classifiers", func(t *testing.T) {
		mockDB := new(MockDB)
		emailID := uuid.Must(uuid.NewV7())
		conf := 0.91
		probs := map[string]float64{"transactional": 0.94, "notification": 0.06}

		detailedCls := &stubDetailedClassifier{
			res: &classifier.ClassificationResult{
				Category:      classifier.Transactional,
				Confidence:    &conf,
				Probabilities: probs,
			},
		}
		mockDB.On("SetEmailCategory", mock.Anything, emailID, classifier.Transactional).Return(nil).Once()

		p := &Pipeline{db: mockDB, classifier: detailedCls}
		ictx := &IngestionContext{
			EmailID:    emailID,
			RawMessage: []byte("Subject: Receipt\r\n\r\nOrder confirmed"),
		}

		status, details, err := ClassifyEmail(ctx, p, ictx)
		require.NoError(t, err)
		assert.Equal(t, StatusPass, status)
		assert.Equal(t, map[string]any{
			"category":      classifier.Transactional,
			"confidence":    0.91,
			"probabilities": probs,
		}, details)
		mockDB.AssertExpectations(t)
	})
}

type stubDetailedClassifier struct {
	res *classifier.ClassificationResult
	err error
}

func (s *stubDetailedClassifier) Classify(ctx context.Context, input classifier.ClassifyInput) (classifier.Category, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.res.Category, nil
}

func (s *stubDetailedClassifier) ClassifyDetailed(ctx context.Context, input classifier.ClassifyInput) (*classifier.ClassificationResult, error) {
	return s.res, s.err
}
