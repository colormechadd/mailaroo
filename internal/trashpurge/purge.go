package trashpurge

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/storage"
)

func Run(database db.PurgeDB, store storage.Storage) {
	log := slog.With("service", "purge")
	ctx := context.Background()
	cutoff := time.Now().AddDate(0, 0, -30)
	emails, err := database.GetEmailsForPurge(ctx, cutoff)
	if err != nil {
		log.Error("trash purge: failed to list emails", "error", err)
		return
	}
	for _, email := range emails {
		attachmentKeys, err := database.GetAttachmentStorageKeysByEmailID(ctx, email.ID)
		if err != nil {
			log.Error("trash purge: failed to get attachment keys", "email_id", email.ID, "error", err)
			continue
		}
		failed := false
		if email.StorageKey != "" {
			if err := store.Delete(ctx, email.StorageKey); err != nil {
				log.Error("trash purge: failed to delete email body", "email_id", email.ID, "key", email.StorageKey, "error", err)
				failed = true
			}
			if strings.Contains(email.StorageKey, "/processed.eml") {
				origKey := strings.Replace(email.StorageKey, "/processed.eml", "/original.eml", 1)
				exists, err := store.Exists(ctx, origKey)
				if err != nil {
					log.Error("trash purge: failed to check original email existence", "email_id", email.ID, "key", origKey, "error", err)
					failed = true
				} else if exists {
					if err := store.Delete(ctx, origKey); err != nil {
						log.Error("trash purge: failed to delete original email", "email_id", email.ID, "key", origKey, "error", err)
						failed = true
					}
				}
			}
		}
		for _, key := range attachmentKeys {
			if err := store.Delete(ctx, key); err != nil {
				log.Error("trash purge: failed to delete attachment", "email_id", email.ID, "key", key, "error", err)
				failed = true
			}
		}
		if failed {
			continue
		}
		if err := database.MarkEmailPurged(ctx, email.ID); err != nil {
			log.Error("trash purge: failed to mark email purged", "email_id", email.ID, "error", err)
		} else {
			log.Info("trash purge: permanently deleted email storage", "email_id", email.ID)
		}
	}
}
