package classifier

import (
	"context"
	"fmt"
	"strings"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/pkg/models"
)

type Category = models.Category

const (
	NeedsResponse = models.CategoryNeedsResponse
	Personal      = models.CategoryPersonal
	Marketing     = models.CategoryMarketing
	Newsletter    = models.CategoryNewsletter
	Transactional = models.CategoryTransactional
	Notification  = models.CategoryNotification
	Spam          = models.CategorySpam
)

var validCategories = []Category{
	NeedsResponse,
	Personal,
	Marketing,
	Newsletter,
	Transactional,
	Notification,
	Spam,
}

// UnrecognizedCategoryError is returned when the model responds with text that
// does not match any valid category (including "none" or empty output).
type UnrecognizedCategoryError struct {
	Raw string
}

func (e *UnrecognizedCategoryError) Error() string {
	return fmt.Sprintf("classifier: unrecognized category: %s", e.Raw)
}

func parseCategoryResponse(raw string) (Category, error) {
	trimmed := strings.TrimSpace(raw)
	cleaned := strings.Trim(trimmed, "\"'`*._ \t\r\n")
	for _, c := range validCategories {
		if strings.EqualFold(cleaned, string(c)) {
			return c, nil
		}
	}
	return "", &UnrecognizedCategoryError{Raw: trimmed}
}

type ClassifyInput struct {
	From    string
	To      string
	Subject string
	Body    string
}

type Classifier interface {
	Classify(ctx context.Context, input ClassifyInput) (Category, error)
}

// ClassificationResult holds the selected category along with optional
// calibrated confidence metadata from decision models (such as Jev).
type ClassificationResult struct {
	Category      Category
	Confidence    *float64
	Probabilities map[string]float64
}

// DetailedClassifier may be implemented by providers that return confidence
// scores and per-category probability distributions alongside the category.
type DetailedClassifier interface {
	ClassifyDetailed(ctx context.Context, input ClassifyInput) (*ClassificationResult, error)
}

func New(cfg config.ClassifierConfig) (Classifier, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "openai":
		return NewOpenAI(OpenAIConfig{
			APIKey: cfg.APIKey,
			Model:  cfg.Model,
			URL:    cfg.URL,
		}), nil
	case "deepseek":
		return NewDeepSeek(OpenAIConfig{
			APIKey: cfg.APIKey,
			Model:  cfg.Model,
			URL:    cfg.URL,
		}), nil
	case "gemini":
		return NewGemini(OpenAIConfig{
			APIKey: cfg.APIKey,
			Model:  cfg.Model,
			URL:    cfg.URL,
		}), nil
	case "claude":
		return NewClaude(ClaudeConfig{
			APIKey: cfg.APIKey,
			Model:  cfg.Model,
			URL:    cfg.URL,
		}), nil
	case "jev":
		return NewJev(JevConfig{
			APIKey: cfg.APIKey,
			Model:  cfg.Model,
			URL:    cfg.URL,
		}), nil
	case "":
		return nil, nil
	default:
		return nil, fmt.Errorf("classifier: unknown type %q", cfg.Type)
	}
}
