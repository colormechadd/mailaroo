package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/a-h/templ"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

var searchFieldRe = regexp.MustCompile(`(?i)\b(from|to|subject):(\S+)`)

// buildEmailFilterFromQuery parses a user search query into an EmailFilter.
// Recognises from:, to:, subject: prefixes; remaining text becomes a full-text search.
func buildEmailFilterFromQuery(query string) db.EmailFilter {
	var f db.EmailFilter
	remaining := searchFieldRe.ReplaceAllStringFunc(query, func(match string) string {
		parts := searchFieldRe.FindStringSubmatch(match)
		switch strings.ToLower(parts[1]) {
		case "from":
			f.From = parts[2]
		case "to":
			f.To = parts[2]
		case "subject":
			f.Subject = parts[2]
		}
		return ""
	})
	text := strings.TrimSpace(remaining)
	if text != "" {
		f.Text = text
	} else if f.From == "" && f.To == "" && f.Subject == "" {
		f.Text = query
	}
	return f
}

func defaultMailboxID(mailboxes []models.Mailbox) uuid.UUID {
	for _, mb := range mailboxes {
		if strings.EqualFold(mb.Name, "inbox") {
			return mb.ID
		}
	}
	if len(mailboxes) > 0 {
		return mailboxes[0].ID
	}
	return uuid.Nil
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, user *models.User, mailboxes []models.Mailbox, currentMailboxID uuid.UUID, filter string, content templ.Component, title string) {
	if currentMailboxID == uuid.Nil && len(mailboxes) > 0 {
		currentMailboxID = defaultMailboxID(mailboxes)
	}
	counts := s.getAllMailboxCounts(r.Context(), mailboxes, user.ID)
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		content.Render(r.Context(), w)
		templates.DashboardSidebarNav(mailboxes, currentMailboxID, filter, counts, true).Render(r.Context(), w)
		templates.DashboardContactsLink(currentMailboxID, filter, true).Render(r.Context(), w)
		if title != "" {
			fmt.Fprintf(w, "<title>%s - MAILAROO</title>", html.EscapeString(title))
		}
		return
	}
	templates.Dashboard(user, mailboxes, currentMailboxID, filter, counts, content, csrf.Token(r), title).Render(r.Context(), w)
}

func (s *Server) renderAdmin(w http.ResponseWriter, r *http.Request, user *models.User, activeSection string, content templ.Component, title string) {
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		content.Render(r.Context(), w)
		templates.AdminSidebarNav(activeSection, true).Render(r.Context(), w)
		if title != "" {
			fmt.Fprintf(w, "<title>%s - MAILAROO Admin</title>", html.EscapeString(title))
		}
		return
	}
	templates.AdminDashboard(user, activeSection, content, csrf.Token(r), title).Render(r.Context(), w)
}

// htmxNavigate performs an HTMX in-app navigation into #main-content (updating
// the browser URL without a full reload or dropping SSE) when called from an
// HTMX request, and falls back to an HTTP 303 redirect otherwise.
func htmxNavigate(w http.ResponseWriter, r *http.Request, dest string) {
	if r.Header.Get("HX-Request") == "true" {
		loc, _ := json.Marshal(map[string]string{
			"path":   dest,
			"target": "#main-content",
			"swap":   "innerHTML",
		})
		w.Header().Set("HX-Location", string(loc))
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// safeRedirect returns to if it is a valid relative path (starts with / but not //),
// otherwise returns fallback. Prevents open redirect attacks.
func safeRedirect(to, fallback string) string {
	if strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "//") {
		return to
	}
	return fallback
}

func filterTitle(filter string) string {
	switch filter {
	case "sent":
		return "Sent"
	case "mail":
		return "Mail"
	case "starred":
		return "Starred"
	case "quarantined":
		return "Quarantined"
	case "deleted":
		return "Deleted"
	case "archived":
		return "Archived"
	default:
		return "Mail"
	}
}

func truncateTitle(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func (s *Server) getAllMailboxCounts(ctx context.Context, mailboxes []models.Mailbox, userID uuid.UUID) map[uuid.UUID]templates.MailboxCounts {
	counts := make(map[uuid.UUID]templates.MailboxCounts, len(mailboxes))
	if s.DB == nil {
		return counts
	}
	for _, mb := range mailboxes {
		unread, _ := s.DB.CountEmailsByMailboxID(ctx, mb.ID, "unread")
		drafts, _ := s.DB.CountDraftsByMailboxID(ctx, mb.ID, userID)
		counts[mb.ID] = templates.MailboxCounts{
			Unread: unread,
			Drafts: drafts,
		}
	}
	return counts
}

func (s *Server) getMailboxForUser(r *http.Request, mailboxIDStr string, userID uuid.UUID) (uuid.UUID, []models.Mailbox, error) {
	mailboxID, err := uuid.Parse(mailboxIDStr)
	if err != nil {
		return uuid.Nil, nil, err
	}
	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), userID)
	if err != nil {
		return uuid.Nil, nil, err
	}
	for _, mb := range mailboxes {
		if mb.ID == mailboxID {
			return mailboxID, mailboxes, nil
		}
	}
	return uuid.Nil, nil, fmt.Errorf("mailbox not found")
}

func buildContactsMap(contacts []models.Contact) map[string]*models.Contact {
	m := make(map[string]*models.Contact, len(contacts))
	for i := range contacts {
		m[strings.ToLower(contacts[i].Email)] = &contacts[i]
	}
	return m
}

func validateCSS(css string) error {
	if css == "" {
		return nil
	}
	depth := 0
	for _, ch := range css {
		switch ch {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return fmt.Errorf("unexpected closing brace '}'")
			}
		}
	}
	if depth > 0 {
		return fmt.Errorf("unclosed opening brace '{'")
	}
	if strings.Count(css, "'")%2 != 0 {
		return fmt.Errorf("unbalanced single quotes")
	}
	if strings.Count(css, "\"")%2 != 0 {
		return fmt.Errorf("unbalanced double quotes")
	}
	return nil
}

func parseAddresses(raw string) []string {
	if raw == "" {
		return nil
	}
	addrs, err := mail.ParseAddressList(raw)
	if err == nil {
		res := make([]string, len(addrs))
		for i, a := range addrs {
			res[i] = a.Address
		}
		return res
	}
	parts := strings.Split(raw, ",")
	var res []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res
}
