package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	netmail "net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// emailFromRequest returns the authorized email placed in context by
// validateUserAccessToEmailID, falling back to a direct DB lookup if a handler
// is invoked without that middleware (e.g. in unit tests).
func (s *Server) emailFromRequest(w http.ResponseWriter, r *http.Request, user *models.User) (*models.Email, bool) {
	if email := emailFromContext(r); email != nil {
		return email, true
	}
	emailID, err := uuid.Parse(chi.URLParam(r, "emailID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return nil, false
	}
	email, err := s.DB.GetEmailByIDForUser(r.Context(), emailID, user.ID)
	if err != nil {
		s.logger.Error("failed to fetch email", "email_id", emailID, "user_id", user.ID, "error", err)
		http.Error(w, "Not found", http.StatusNotFound)
		return nil, false
	}
	return email, true
}

func (s *Server) renderEmailDetail(w http.ResponseWriter, r *http.Request, user *models.User, email *models.Email, knownBlocked *bool) {
	attachments, err := s.DB.GetAttachmentsByEmailID(r.Context(), email.ID)
	if err != nil {
		s.logger.Error("failed to fetch attachments", "email_id", email.ID, "error", err)
	}

	htmlBody, plainBody, err := s.Mail.FetchBody(r.Context(), email)
	if err != nil {
		s.logger.Error("failed to fetch body", "key", email.StorageKey, "error", err)
		htmlBody = "Failed to load content"
	}

	unsubInfo, err := s.Mail.FetchUnsubscribeInfo(r.Context(), email)
	if err != nil {
		s.logger.Error("failed to fetch unsubscribe info", "key", email.StorageKey, "error", err)
	}

	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch mailboxes", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	senderAddr := email.FromAddress
	if parsed, err := netmail.ParseAddress(email.FromAddress); err == nil {
		senderAddr = parsed.Address
	}
	senderContact, err := s.DB.GetContactByEmail(r.Context(), email.MailboxID, senderAddr)
	if err != nil {
		senderContact = nil
	}

	var senderBlocked bool
	if knownBlocked != nil {
		senderBlocked = *knownBlocked
	} else {
		senderBlockRule, err := s.DB.IsBlockedByMailboxRules(r.Context(), email.MailboxID, senderAddr)
		if err != nil {
			s.logger.Error("failed to check block rules", "mailbox_id", email.MailboxID, "error", err)
		}
		senderBlocked = senderBlockRule != nil
	}

	contactCSS := ""
	if senderContact != nil {
		contactCSS = senderContact.CustomCSS
	}
	s.render(w, r, user, mailboxes, email.MailboxID, "all", templates.EmailDetail(email, attachments, htmlBody, plainBody, unsubInfo, senderContact, senderBlocked, user.CustomCSS, contactCSS), truncateTitle(email.Subject, 60))
}

func (s *Server) handleEmailView(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	if !email.IsRead {
		if err := s.DB.MarkEmailRead(r.Context(), email.ID, user.ID, true); err != nil {
			s.logger.Error("failed to mark email read", "email_id", email.ID, "error", err)
		}
		email.IsRead = true
	}

	s.renderEmailDetail(w, r, user, email, nil)
}

func (s *Server) handleEmailStar(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	starred := !email.IsStar
	if err := s.DB.MarkEmailStarred(r.Context(), email.ID, user.ID, starred); err != nil {
		s.logger.Error("failed to toggle star", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	email.IsStar = starred

	if r.URL.Query().Get("list") == "1" {
		templates.EmailListStarButton(email.ID, starred).Render(r.Context(), w)
		return
	}

	s.renderEmailDetail(w, r, user, email, nil)
}

func (s *Server) handleBulkEmailAction(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxIDStr := chi.URLParam(r, "mailboxID")
	if _, err := uuid.Parse(mailboxIDStr); err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	mailboxID, mailboxes, err := s.getMailboxForUser(r, mailboxIDStr, user.ID)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	rawIDs := strings.Split(r.FormValue("ids"), ",")
	var ids []uuid.UUID
	for _, raw := range rawIDs {
		raw = strings.TrimSpace(raw)
		if id, err := uuid.Parse(raw); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		http.Error(w, "No valid IDs", http.StatusBadRequest)
		return
	}

	filter := r.URL.Query().Get("filter")
	if filter == "" {
		filter = "mail"
	}

	action := r.FormValue("action")
	switch action {
	case "mark-read":
		if err := s.DB.BulkMarkEmailRead(r.Context(), ids, user.ID, true); err != nil {
			s.logger.Error("bulk mark read failed", "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
	case "mark-unread":
		if err := s.DB.BulkMarkEmailRead(r.Context(), ids, user.ID, false); err != nil {
			s.logger.Error("bulk mark unread failed", "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
	case "archive":
		if err := s.DB.BulkUpdateEmailStatus(r.Context(), ids, user.ID, models.StatusArchived); err != nil {
			s.logger.Error("bulk archive failed", "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
	case "delete":
		if filter == "deleted" {
			if err := s.permanentlyDeleteEmails(r.Context(), ids, mailboxID, user.ID); err != nil {
				s.logger.Error("bulk permanent delete failed", "error", err)
				http.Error(w, "Internal error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("HX-Trigger", `{"showToast":"Permanently deleted"}`)
		} else {
			if err := s.DB.BulkUpdateEmailStatus(r.Context(), ids, user.ID, models.StatusDeleted); err != nil {
				s.logger.Error("bulk delete failed", "error", err)
				http.Error(w, "Internal error", http.StatusInternalServerError)
				return
			}
		}
	case "permanent-delete":
		if err := s.permanentlyDeleteEmails(r.Context(), ids, mailboxID, user.ID); err != nil {
			s.logger.Error("bulk permanent delete failed", "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Trigger", `{"showToast":"Permanently deleted"}`)
	default:
		http.Error(w, "Unknown action", http.StatusBadRequest)
		return
	}

	category := r.URL.Query().Get("category")
	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, db.EmailFilter{View: filter, Category: category}, 50, nil, nil)

	if err != nil {
		s.logger.Error("failed to fetch emails after bulk action", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	hasMore := len(emails) == 50
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	categoryCounts, _ := s.DB.CountEmailsByCategory(r.Context(), mailboxID, user.ID, filter)
	s.render(w, r, user, mailboxes, mailboxID, filter, templates.MailboxContent(mailboxID, filter, emails, "", hasMore, contacts, categoryCounts, category), filterTitle(filter))
}

func (s *Server) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxIDStr := chi.URLParam(r, "mailboxID")
	if _, err := uuid.Parse(mailboxIDStr); err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	mailboxID, mailboxes, err := s.getMailboxForUser(r, mailboxIDStr, user.ID)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	storageKeys, err := s.DB.EmptyTrash(r.Context(), mailboxID, user.ID)
	if err != nil {
		s.logger.Error("empty trash failed", "mailbox_id", mailboxID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	s.deleteEmailStorageKeys(r.Context(), storageKeys)

	w.Header().Set("HX-Trigger", `{"showToast":"Trash emptied"}`)

	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, db.EmailFilter{View: "deleted"}, 50, nil, nil)
	if err != nil {
		s.logger.Error("failed to fetch trash after empty", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	categoryCounts, _ := s.DB.CountEmailsByCategory(r.Context(), mailboxID, user.ID, "deleted")
	s.render(w, r, user, mailboxes, mailboxID, "deleted", templates.MailboxContent(mailboxID, "deleted", emails, "", len(emails) == 50, contacts, categoryCounts, ""), filterTitle("deleted"))
}

func (s *Server) permanentlyDeleteEmails(ctx context.Context, ids []uuid.UUID, mailboxID, userID uuid.UUID) error {
	storageKeys, err := s.DB.BulkPermanentlyDeleteEmails(ctx, ids, mailboxID, userID)
	if err != nil {
		return err
	}
	s.deleteEmailStorageKeys(ctx, storageKeys)
	return nil
}

func (s *Server) deleteEmailStorageKeys(ctx context.Context, storageKeys []string) {
	if s.Storage == nil {
		return
	}
	for _, key := range storageKeys {
		s.deleteStorageKeyIfExists(ctx, key)
		if strings.Contains(key, "/processed.eml") {
			origKey := strings.Replace(key, "/processed.eml", "/original.eml", 1)
			s.deleteStorageKeyIfExists(ctx, origKey)
		}
	}
}

func (s *Server) deleteStorageKeyIfExists(ctx context.Context, key string) {
	exists, err := s.Storage.Exists(ctx, key)
	if err != nil {
		s.logger.Error("failed to check storage key existence during permanent delete", "key", key, "error", err)
		return
	}
	if !exists {
		return
	}
	if err := s.Storage.Delete(ctx, key); err != nil {
		s.logger.Error("failed to delete storage blob during permanent delete", "key", key, "error", err)
	}
}

func (s *Server) handleEmailDelete(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	targetStatus := models.StatusDeleted
	if email.Status == models.StatusDeleted {
		targetStatus = models.StatusInbox
	}

	if err := s.DB.UpdateEmailStatus(r.Context(), email.ID, user.ID, targetStatus); err != nil {
		s.logger.Error("failed to toggle delete", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	dest := "/mailbox/" + email.MailboxID.String() + "?filter=mail"
	if email.Direction == models.DirectionOutbound {
		dest = "/mailbox/" + email.MailboxID.String() + "?filter=sent"
	}
	htmxNavigate(w, r, dest)
}

func (s *Server) handleEmailArchive(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	targetStatus := models.StatusArchived
	toast := "Archived"
	dest := "/mailbox/" + email.MailboxID.String() + "?filter=mail"
	if email.Status == models.StatusArchived {
		targetStatus = models.StatusInbox
		toast = "Moved to inbox"
		dest = "/mailbox/" + email.MailboxID.String() + "?filter=archived"
	}

	if err := s.DB.UpdateEmailStatus(r.Context(), email.ID, user.ID, targetStatus); err != nil {
		s.logger.Error("failed to toggle archive", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"`+toast+`"}`)
	htmxNavigate(w, r, dest)
}

func (s *Server) handleEmailMarkUnread(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	if err := s.DB.MarkEmailRead(r.Context(), email.ID, user.ID, false); err != nil {
		s.logger.Error("failed to mark email unread", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Marked as unread"}`)
	htmxNavigate(w, r, "/mailbox/"+email.MailboxID.String()+"?filter=mail")
}

func (s *Server) handleEmailDeleteAndBlock(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	addr := email.FromAddress
	if parsed, err := netmail.ParseAddress(email.FromAddress); err == nil {
		addr = parsed.Address
	}
	if err := s.DB.CreateBlockRule(r.Context(), email.MailboxID, user.ID, "^"+regexp.QuoteMeta(addr)+"$"); err != nil {
		s.logger.Error("failed to create block rule", "mailbox_id", email.MailboxID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	if err := s.DB.UpdateEmailStatus(r.Context(), email.ID, user.ID, models.StatusDeleted); err != nil {
		s.logger.Error("failed to delete email", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Deleted and blocked sender"}`)
	htmxNavigate(w, r, "/mailbox/"+email.MailboxID.String()+"?filter=mail")
}

func (s *Server) handleEmailRelease(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	if err := s.DB.UpdateEmailStatus(r.Context(), email.ID, user.ID, models.StatusInbox); err != nil {
		s.logger.Error("failed to release email", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Released from quarantine"}`)
	htmxNavigate(w, r, "/mailbox/"+email.MailboxID.String()+"?filter=quarantined")
}

func (s *Server) handleEmailMarkSpam(w http.ResponseWriter, r *http.Request) {
	s.handleEmailLearn(w, r, true, models.StatusQuarantined)
}

func (s *Server) handleEmailMarkHam(w http.ResponseWriter, r *http.Request) {
	s.handleEmailLearn(w, r, false, models.StatusInbox)
}

func (s *Server) handleEmailCategory(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	category := r.FormValue("category")
	if category == "" {
		http.Error(w, "Category required", http.StatusBadRequest)
		return
	}

	if err := s.DB.UpdateEmailCategory(r.Context(), email.ID, user.ID, category); err != nil {
		s.logger.Error("failed to update email category", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Category updated"}`)
	htmxNavigate(w, r, "/email/"+email.ID.String())
}

func (s *Server) handleEmailUnsubscribe(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	info, err := s.Mail.FetchUnsubscribeInfo(r.Context(), email)
	if err != nil || info == nil || info.URL == "" {
		http.Error(w, "No unsubscribe URL available", http.StatusBadRequest)
		return
	}

	u, err := url.Parse(info.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "Invalid unsubscribe URL", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		s.logger.Error("failed to build unsubscribe request", "url", info.URL, "error", err)
		http.Error(w, "Failed to unsubscribe", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := proxyHTTPClient.Do(req)
	if err != nil {
		s.logger.Error("unsubscribe request failed", "url", info.URL, "error", err)
		http.Error(w, "Failed to unsubscribe", http.StatusInternalServerError)
		return
	}
	resp.Body.Close()

	w.Header().Set("HX-Reswap", "none")
	w.Header().Set("HX-Trigger", `{"showToast":"Unsubscribed successfully"}`)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleEmailBlockSender(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	addr := email.FromAddress
	if parsed, err := netmail.ParseAddress(email.FromAddress); err == nil {
		addr = parsed.Address
	}
	pattern := "^" + regexp.QuoteMeta(addr) + "$"
	if err := s.DB.CreateBlockRule(r.Context(), email.MailboxID, user.ID, pattern); err != nil {
		s.logger.Error("failed to create block rule", "mailbox_id", email.MailboxID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Sender blocked"}`)
	blocked := true
	s.renderEmailDetail(w, r, user, email, &blocked)
}

func (s *Server) handleManualBlockSender(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxID, _, err := s.getMailboxForUser(r, chi.URLParam(r, "mailboxID"), user.ID)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	addr := strings.TrimSpace(r.FormValue("address"))
	if addr == "" {
		http.Error(w, "Address required", http.StatusBadRequest)
		return
	}
	if parsed, err := netmail.ParseAddress(addr); err == nil {
		addr = parsed.Address
	}

	pattern := "^" + regexp.QuoteMeta(addr) + "$"
	if err := s.DB.CreateBlockRule(r.Context(), mailboxID, user.ID, pattern); err != nil {
		s.logger.Error("failed to create block rule", "mailbox_id", mailboxID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Sender blocked"}`)
	htmxNavigate(w, r, "/mailbox/"+mailboxID.String()+"/filters")
}

func (s *Server) handleUnblockSender(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxID, _, err := s.getMailboxForUser(r, chi.URLParam(r, "mailboxID"), user.ID)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	blockRuleID, err := uuid.Parse(chi.URLParam(r, "blockRuleID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := s.DB.DeleteBlockRule(r.Context(), blockRuleID, mailboxID); err != nil {
		s.logger.Error("failed to delete block rule", "block_rule_id", blockRuleID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast":"Sender unblocked"}`)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleEmailLearn(w http.ResponseWriter, r *http.Request, spam bool, targetStatus models.EmailStatus) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	if err := s.DB.UpdateEmailStatus(r.Context(), email.ID, user.ID, targetStatus); err != nil {
		s.logger.Error("failed to update email status for spam learning", "email_id", email.ID, "error", err)
		http.Error(w, "Error", http.StatusInternalServerError)
		return
	}

	if s.Rspamd != nil {
		raw, err := s.Mail.FetchRaw(r.Context(), email)
		if err != nil {
			s.logger.Error("failed to fetch raw email for rspamd learning", "email_id", email.ID, "error", err)
		} else {
			var learnErr error
			if spam {
				learnErr = s.Rspamd.LearnSpam(r.Context(), raw)
			} else {
				learnErr = s.Rspamd.LearnHam(r.Context(), raw)
			}
			if learnErr != nil {
				s.logger.Error("rspamd learn failed", "email_id", email.ID, "spam", spam, "error", learnErr)
			}
		}
	}

	htmxNavigate(w, r, "/email/"+email.ID.String())
}

func (s *Server) handleEmailHeaders(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	headers, err := s.Mail.FetchHeaders(r.Context(), email)
	if err != nil {
		s.logger.Error("failed to fetch headers", "key", email.StorageKey, "error", err)
	}

	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch mailboxes", "user_id", user.ID, "error", err)
	}

	s.render(w, r, user, mailboxes, email.MailboxID, "all", templates.EmailHeaders(email, headers), truncateTitle(email.Subject, 60))
}

func (s *Server) handleEmailPipeline(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	email, ok := s.emailFromRequest(w, r, user)
	if !ok {
		return
	}

	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch mailboxes", "user_id", user.ID, "error", err)
	}
	if email.Direction == models.DirectionOutbound {
		jobs, err := s.DB.GetOutboundJobsByEmailID(r.Context(), email.ID)
		if err != nil {
			s.logger.Error("failed to fetch outbound jobs", "email_id", email.ID, "error", err)
		}
		details := make([]templates.OutboundJobDetail, 0, len(jobs))
		for _, job := range jobs {
			attempts, err := s.DB.GetOutboundJobAttemptsByJobID(r.Context(), job.ID)
			if err != nil {
				s.logger.Error("failed to fetch outbound job attempts", "job_id", job.ID, "error", err)
			}
			details = append(details, templates.OutboundJobDetail{Job: job, Attempts: attempts})
		}
		s.render(w, r, user, mailboxes, email.MailboxID, "sent", templates.EmailOutboundPipeline(email, details), truncateTitle(email.Subject, 60))
		return
	}

	steps, err := s.DB.GetIngestionStepsByEmailID(r.Context(), email.ID, user.ID)
	if err != nil {
		s.logger.Error("failed to fetch ingestion steps", "email_id", email.ID, "error", err)
	}

	for i := range steps {
		if len(steps[i].Details) > 0 && string(steps[i].Details) != "null" {
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, steps[i].Details, "", "  "); err == nil {
				steps[i].Details = pretty.Bytes()
			}
		}
	}

	s.render(w, r, user, mailboxes, email.MailboxID, "all", templates.EmailPipeline(email, steps), truncateTitle(email.Subject, 60))
}
