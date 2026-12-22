package pipeline

import (
	"context"

	"github.com/colormechadd/mailaroo/pkg/models"
)

// Finalize sets the final email status and flags based on any matched filter rule actions.
func Finalize(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	actions := ictx.FilterActions
	if len(actions) == 0 && ictx.FilterAction != "" {
		actions = []string{ictx.FilterAction}
	}

	status, isRead, isStar := resolveFilterActions(actions, ictx.Quarantined)

	if err := p.db.SetEmailFields(ctx, ictx.EmailID, isRead, isStar, status); err != nil {
		return StatusError, nil, err
	}

	ictx.IsRead = isRead
	ictx.FinalStatus = status
	return StatusPass, map[string]any{"status": status}, nil
}

func resolveFilterActions(actions []string, quarantined bool) (status models.EmailStatus, isRead bool, isStar bool) {
	status = models.StatusInbox
	if quarantined {
		status = models.StatusQuarantined
	}

	for _, action := range actions {
		switch action {
		case models.FilterActionArchive:
			if status == models.StatusInbox {
				status = models.StatusArchived
			}
		case models.FilterActionDelete:
			status = models.StatusDeleted
		case models.FilterActionMarkRead:
			isRead = true
		case models.FilterActionStar:
			isStar = true
		case models.FilterActionQuarantine:
			if status != models.StatusDeleted {
				status = models.StatusQuarantined
			}
		}
	}

	if quarantined && status != models.StatusDeleted {
		status = models.StatusQuarantined
	}

	return status, isRead, isStar
}
