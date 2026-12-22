package pipeline

import (
	"context"

	"github.com/colormechadd/mailaroo/pkg/models"
)

// Notify broadcasts a new-mail event to all active users of the mailbox,
// but only if the email landed as unread in the inbox and a broadcaster is configured.
func Notify(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	if p.hub == nil || ictx.IsRead || (ictx.FinalStatus != "" && ictx.FinalStatus != models.StatusInbox) {
		return StatusSkipped, nil, nil
	}

	userIDs, err := p.db.GetMailboxUserIDs(ctx, ictx.TargetMailboxID)
	if err != nil {
		if p.logger != nil {
			p.logger.Error("failed to get mailbox user IDs for notification", "mailbox_id", ictx.TargetMailboxID, "error", err)
		}
		return StatusError, nil, err
	}

	for _, userID := range userIDs {
		p.hub.Broadcast(Event{
			UserID:    userID,
			MailboxID: ictx.TargetMailboxID,
			Type:      "new-mail",
		})
	}

	return StatusPass, nil, nil
}
