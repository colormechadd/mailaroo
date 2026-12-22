package pipeline

import (
	"context"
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
		if p.logger != nil {
			p.logger.Warn("classifier error, skipping", "error", err)
		}
		return StatusSkipped, nil, nil
	}

	if err := p.db.SetEmailCategory(ctx, ictx.EmailID, category); err != nil {
		return StatusError, nil, err
	}

	ictx.Category = string(category)

	return StatusPass, map[string]any{
		"category": category,
	}, nil
}
