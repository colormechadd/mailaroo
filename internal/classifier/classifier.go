package classifier

import (
	"context"
	"fmt"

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

type ClassifyInput struct {
	From    string
	To      string
	Subject string
	Body    string
}

type Classifier interface {
	Classify(ctx context.Context, input ClassifyInput) (Category, error)
}

func New(cfg config.ClassifierConfig) (Classifier, error) {
	switch cfg.Type {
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
	case "":
		return nil, nil
	default:
		return nil, fmt.Errorf("classifier: unknown type %q", cfg.Type)
	}
}
