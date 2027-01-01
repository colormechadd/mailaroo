package web

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch mailboxes", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	if len(mailboxes) > 0 {
		targetID := mailboxes[0].ID.String()
		for _, mb := range mailboxes {
			if strings.ToLower(mb.Name) == "inbox" {
				targetID = mb.ID.String()
				break
			}
		}
		http.Redirect(w, r, "/mailbox/"+targetID, http.StatusSeeOther)
		return
	}

	s.render(w, r, user, mailboxes, uuid.Nil, "all", templates.MailboxContent(uuid.Nil, "all", nil, "", false, nil, nil, ""), "MAILAROO")
}

func normalizeMailboxFilter(raw, fallback string) string {
	switch raw {
	case "mail", "unread", "starred", "archived", "sent", "drafts", "deleted", "quarantined", "search", "all":
		return raw
	default:
		return fallback
	}
}

func (s *Server) handleMailboxView(w http.ResponseWriter, r *http.Request) {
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

	rawFilter := r.URL.Query().Get("filter")
	filter := normalizeMailboxFilter(rawFilter, "mail")
	if rawFilter == "" || rawFilter != filter {
		canonical := "/mailbox/" + mailboxID.String() + "?filter=" + filter
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Replace-Url", canonical)
		} else {
			http.Redirect(w, r, canonical, http.StatusSeeOther)
			return
		}
	}

	if filter == "drafts" {
		drafts, err := s.DB.GetDraftsByMailboxID(r.Context(), mailboxID, user.ID)
		if err != nil {
			s.logger.Error("failed to fetch drafts", "mailbox_id", mailboxID, "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		s.render(w, r, user, mailboxes, mailboxID, filter, templates.DraftsContent(mailboxID, drafts), "Drafts")
		return
	}

	category := r.URL.Query().Get("category")
	const pageSize = 50
	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, db.EmailFilter{View: filter, Category: category}, pageSize, nil, nil)
	if err != nil {
		s.logger.Error("failed to fetch emails", "mailbox_id", mailboxID, "filter", filter, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	hasMore := len(emails) == pageSize
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	categoryCounts, _ := s.DB.CountEmailsByCategory(r.Context(), mailboxID, user.ID, filter)
	s.render(w, r, user, mailboxes, mailboxID, filter, templates.MailboxContent(mailboxID, filter, emails, "", hasMore, contacts, categoryCounts, category), filterTitle(filter))
}

func (s *Server) handleMailboxSearch(w http.ResponseWriter, r *http.Request) {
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

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		http.Redirect(w, r, "/mailbox/"+mailboxID.String(), http.StatusSeeOther)
		return
	}

	const pageSize = 50
	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, buildEmailFilterFromQuery(query), pageSize, nil, nil)
	if err != nil {
		s.logger.Error("search failed", "mailbox_id", mailboxID, "query", query, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	hasMore := len(emails) == pageSize
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	s.render(w, r, user, mailboxes, mailboxID, "search", templates.SearchContent(mailboxID, query, emails, hasMore, contacts), "Search: "+query)
}

func (s *Server) handleMailboxMore(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxIDStr := chi.URLParam(r, "mailboxID")
	if _, err := uuid.Parse(mailboxIDStr); err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	mailboxID, _, err := s.getMailboxForUser(r, mailboxIDStr, user.ID)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	filter := normalizeMailboxFilter(r.URL.Query().Get("filter"), "all")

	category := r.URL.Query().Get("category")

	cursorTime, cursorID, err := decodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		http.Error(w, "Invalid cursor", http.StatusBadRequest)
		return
	}

	const pageSize = 50
	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, db.EmailFilter{View: filter, Category: category}, pageSize, cursorTime, cursorID)

	if err != nil {
		s.logger.Error("failed to fetch emails", "mailbox_id", mailboxID, "filter", filter, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	hasMore := len(emails) == pageSize
	var loadMoreURL string
	if hasMore {
		last := emails[len(emails)-1]
		loadMoreURL = "/mailbox/" + mailboxID.String() + "/more?filter=" + url.QueryEscape(filter) + "&cursor=" + templates.EncodeCursor(last.ReceiveDatetime, last.ID)
		if category != "" {
			loadMoreURL += "&category=" + url.QueryEscape(category)
		}
	}
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	templates.EmailListRows(emails, filter, loadMoreURL, hasMore, contacts).Render(r.Context(), w)
}

func (s *Server) handleSearchMore(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxIDStr := chi.URLParam(r, "mailboxID")
	if _, err := uuid.Parse(mailboxIDStr); err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	mailboxID, _, err := s.getMailboxForUser(r, mailboxIDStr, user.ID)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return
	}

	cursorTime, cursorID, err := decodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		http.Error(w, "Invalid cursor", http.StatusBadRequest)
		return
	}

	const pageSize = 50
	emails, err := s.DB.SearchEmails(r.Context(), mailboxID, user.ID, buildEmailFilterFromQuery(query), pageSize, cursorTime, cursorID)
	if err != nil {
		s.logger.Error("search more failed", "mailbox_id", mailboxID, "query", query, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	hasMore := len(emails) == pageSize
	var loadMoreURL string
	if hasMore {
		last := emails[len(emails)-1]
		loadMoreURL = "/mailbox/" + mailboxID.String() + "/search/more?q=" + url.QueryEscape(query) + "&cursor=" + templates.EncodeCursor(last.ReceiveDatetime, last.ID)
	}
	var contacts map[string]*models.Contact
	if cs, err := s.DB.ListContacts(r.Context(), mailboxID); err == nil {
		contacts = buildContactsMap(cs)
	}
	templates.EmailListRows(emails, "search", loadMoreURL, hasMore, contacts).Render(r.Context(), w)
}

func decodeCursor(cursor string) (*time.Time, *uuid.UUID, error) {
	data, err := base64.URLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, nil, err
	}
	parts := strings.SplitN(string(data), "|", 2)
	if len(parts) != 2 {
		return nil, nil, fmt.Errorf("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, nil, err
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return nil, nil, err
	}
	return &t, &id, nil
}

func (s *Server) handleMailboxUnreadCount(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxID, _, err := s.getMailboxForUser(r, chi.URLParam(r, "mailboxID"), user.ID)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	count, _ := s.DB.CountEmailsByMailboxID(r.Context(), mailboxID, "unread")
	templates.UnreadCountBadge(count).Render(r.Context(), w)
}
