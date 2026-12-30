package pipeline

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/classifier"
)

const classifyTimeout = 15 * time.Second

func ClassifyEmail(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	if p.classifier == nil {
		return StatusSkipped, nil, nil
	}

	msg := ictx.GetParsedMessage()

	input := classifier.ClassifyInput{
		From:    msg.From,
		To:      msg.To,
		Subject: msg.Subject,
		Body:    msg.Body,
	}

	classifyCtx, cancel := context.WithTimeout(ctx, classifyTimeout)
	defer cancel()

	category, err := p.classifier.Classify(classifyCtx, input)
	if err != nil {
		var unrec *classifier.UnrecognizedCategoryError
		if errors.As(err, &unrec) {
			if p.logger != nil {
				p.logger.Info("classifier returned no recognized category", "raw_response", unrec.Raw)
			}
			details := map[string]any{
				"category": "",
			}
			if unrec.Raw != "" {
				details["raw_response"] = unrec.Raw
			} else {
				details["reason"] = "empty_response"
			}
			return StatusNeutral, details, nil
		}
		if p.logger != nil {
			p.logger.Warn("classifier error, failing open", "error", err)
		}
		return StatusNeutral, map[string]any{"error": err.Error()}, nil
	}

	if category == "" || strings.EqualFold(string(category), "none") {
		return StatusNeutral, map[string]any{"category": ""}, nil
	}

	if err := p.db.SetEmailCategory(ctx, ictx.EmailID, category); err != nil {
		return StatusError, nil, err
	}

	ictx.Category = string(category)

	return StatusPass, map[string]any{
		"category": category,
	}, nil
}
