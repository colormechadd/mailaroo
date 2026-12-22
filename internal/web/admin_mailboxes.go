package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

func (s *Server) handleAdminMailboxList(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxes, err := s.AdminDB.ListAllMailboxes(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list mailboxes", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	s.renderAdmin(w, r, user, "mailboxes", templates.AdminMailboxList(mailboxes, csrf.Token(r)), "Mailboxes")
}

func (s *Server) handleAdminMailboxCreate(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	name := strings.TrimSpace(r.FormValue("name"))
	if username == "" || name == "" {
		http.Error(w, "Username and mailbox name required", http.StatusBadRequest)
		return
	}
	u, err := s.AdminDB.GetUserByUsername(r.Context(), username)
	if err != nil {
		http.Error(w, "User not found", http.StatusBadRequest)
		return
	}
	mb := &models.Mailbox{ID: uuid.Must(uuid.NewV7()), Name: name}
	if err := s.AdminDB.CreateMailbox(r.Context(), mb, u.ID); err != nil {
		s.logger.Error("admin: failed to create mailbox", "name", name, "error", err)
		http.Error(w, "Failed to create mailbox", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, "/admin/mailboxes")
}

func (s *Server) handleAdminMailboxDetail(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	mailboxID, err := uuid.Parse(chi.URLParam(r, "mailboxID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	mb, err := s.AdminDB.GetMailboxByID(r.Context(), mailboxID)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	mbUsers, err := s.DB.GetMailboxUsers(r.Context(), mailboxID)
	if err != nil {
		s.logger.Error("admin: failed to get mailbox users", "mailbox_id", mailboxID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	mappings, err := s.AdminDB.GetAddressMappingsByMailboxID(r.Context(), mailboxID)
	if err != nil {
		s.logger.Error("admin: failed to get address mappings", "mailbox_id", mailboxID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	sendingAddrs, err := s.AdminDB.ListSendingAddressesByMailboxID(r.Context(), mailboxID)
	if err != nil {
		s.logger.Error("admin: failed to list sending addresses for mailbox", "mailbox_id", mailboxID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	allUsers, err := s.AdminDB.ListUsers(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list users", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	dkimKeys, err := s.AdminDB.ListDKIMKeys(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list DKIM keys", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	from := safeRedirect(r.URL.Query().Get("from"), "/admin/mailboxes")
	s.renderAdmin(w, r, user, "mailboxes", templates.AdminMailboxDetail(*mb, mbUsers, allUsers, mappings, sendingAddrs, activeDomains(dkimKeys), from, csrf.Token(r)), mb.Name)
}

func (s *Server) handleAdminMailboxRemoveUser(w http.ResponseWriter, r *http.Request) {
	mailboxID, err := uuid.Parse(chi.URLParam(r, "mailboxID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.RemoveUserFromMailbox(r.Context(), mailboxID, userID); err != nil {
		s.logger.Error("admin: failed to remove user from mailbox", "mailbox_id", mailboxID, "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, fmt.Sprintf("/admin/mailboxes/%s", mailboxID))
}

func (s *Server) handleAdminMailboxAddUser(w http.ResponseWriter, r *http.Request) {
	mailboxID, err := uuid.Parse(chi.URLParam(r, "mailboxID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	userID, err := uuid.Parse(r.FormValue("user_id"))
	if err != nil {
		http.Error(w, "Invalid user", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.AddUserToMailbox(r.Context(), mailboxID, userID); err != nil {
		s.logger.Error("admin: failed to add user to mailbox", "mailbox_id", mailboxID, "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, fmt.Sprintf("/admin/mailboxes/%s", mailboxID))
}

// buildAddressMappingPattern anchors a regex local part to an exact domain.
// Only the domain is escaped with QuoteMeta; the local part is kept as a regex
// and wrapped in a non-capturing group when it contains a top-level alternation
// so "|" cannot break out of the "^...@domain$" anchors.
func buildAddressMappingPattern(local, domain string) (string, error) {
	if _, err := regexp.Compile(local); err != nil {
		return "", err
	}
	localPart := local
	if hasTopLevelAlternation(local) {
		localPart = "(?:" + local + ")"
	}
	pattern := "^" + localPart + "@" + regexp.QuoteMeta(domain) + "$"
	if _, err := regexp.Compile(pattern); err != nil {
		return "", err
	}
	return pattern, nil
}

func hasTopLevelAlternation(s string) bool {
	escaped := false
	inClass := false
	classStart := false
	parenDepth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if inClass {
			if c == ']' && !classStart {
				inClass = false
				continue
			}
			if classStart && c == '^' && i > 0 && s[i-1] == '[' {
				continue
			}
			classStart = false
			continue
		}
		switch c {
		case '[':
			inClass = true
			classStart = true
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case '|':
			if parenDepth == 0 {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleAdminMailboxAddMapping(w http.ResponseWriter, r *http.Request) {
	mailboxID, err := uuid.Parse(chi.URLParam(r, "mailboxID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	local := strings.TrimSpace(r.FormValue("local"))
	domain := strings.TrimSpace(r.FormValue("domain"))
	if local == "" || domain == "" {
		http.Error(w, "Local part and domain required", http.StatusBadRequest)
		return
	}
	priority := 10
	if pStr := strings.TrimSpace(r.FormValue("priority")); pStr != "" {
		p, err := strconv.Atoi(pStr)
		if err != nil {
			http.Error(w, "Invalid priority", http.StatusBadRequest)
			return
		}
		priority = p
	}
	pattern, err := buildAddressMappingPattern(local, domain)
	if err != nil {
		http.Error(w, "Invalid address pattern: "+err.Error(), http.StatusBadRequest)
		return
	}
	am := &models.AddressMapping{
		ID:             uuid.Must(uuid.NewV7()),
		AddressPattern: pattern,
		MailboxID:      mailboxID,
		Priority:       priority,
		IsActive:       true,
	}
	if err := s.AdminDB.CreateAddressMapping(r.Context(), am); err != nil {
		s.logger.Error("admin: failed to create address mapping", "pattern", pattern, "error", err)
		http.Error(w, "Failed to create mapping", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, fmt.Sprintf("/admin/mailboxes/%s", mailboxID))
}

func (s *Server) handleAdminMailboxRemoveMapping(w http.ResponseWriter, r *http.Request) {
	mailboxID, err := uuid.Parse(chi.URLParam(r, "mailboxID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	mappingID, err := uuid.Parse(chi.URLParam(r, "mappingID"))
	if err != nil {
		http.Error(w, "Invalid mapping ID", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.DeleteAddressMapping(r.Context(), mailboxID, mappingID); err != nil {
		s.logger.Error("admin: failed to delete address mapping", "mailbox_id", mailboxID, "mapping_id", mappingID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, fmt.Sprintf("/admin/mailboxes/%s", mailboxID))
}
