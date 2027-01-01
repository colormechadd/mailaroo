package trashpurge

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/storage"
	"github.com/google/uuid"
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
			if !deleteBlobIfExists(ctx, store, log, email.ID, "email body", email.StorageKey) {
				failed = true
			}
			if strings.Contains(email.StorageKey, "/processed.eml") {
				origKey := strings.Replace(email.StorageKey, "/processed.eml", "/original.eml", 1)
				if !deleteBlobIfExists(ctx, store, log, email.ID, "original email", origKey) {
					failed = true
				}
			}
		}
		for _, key := range attachmentKeys {
			if key == "" {
				continue
			}
			if !deleteBlobIfExists(ctx, store, log, email.ID, "attachment", key) {
				failed = true
			}
		}
		if failed {
			continue
		}
		if err := database.DeletePurgedEmail(ctx, email.ID); err != nil {
			log.Error("trash purge: failed to delete purged email", "email_id", email.ID, "error", err)
		} else {
			log.Info("trash purge: permanently deleted email", "email_id", email.ID)
		}
	}
}

func deleteBlobIfExists(ctx context.Context, store storage.Storage, log *slog.Logger, emailID uuid.UUID, label, key string) bool {
	exists, err := store.Exists(ctx, key)
	if err != nil {
		log.Error("trash purge: failed to check "+label+" existence", "email_id", emailID, "key", key, "error", err)
		return false
	}
	if !exists {
		return true
	}
	if err := store.Delete(ctx, key); err != nil {
		log.Error("trash purge: failed to delete "+label, "email_id", emailID, "key", key, "error", err)
		return false
	}
	return true
}
