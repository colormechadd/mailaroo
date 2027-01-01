package web

import (
	"context"
	"net/http"
	"net/mail"
	"strings"

	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

func (s *Server) handleAdminUserList(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	users, err := s.AdminDB.ListUsers(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list users", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	mailboxes, err := s.AdminDB.ListAllMailboxes(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list mailboxes", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	dkimKeys, err := s.AdminDB.ListDKIMKeys(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list DKIM keys", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	domains := activeDomains(dkimKeys)
	s.renderAdmin(w, r, user, "users", templates.AdminUserList(users, mailboxes, domains, csrf.Token(r)), "Users")
}

func (s *Server) handleAdminUserCreate(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	if username == "" || password == "" {
		http.Error(w, "Username and password required", http.StatusBadRequest)
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		s.logger.Error("admin: failed to hash password", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	recoveryEmail := strings.TrimSpace(r.FormValue("recovery_email"))
	u := &models.User{
		ID:            uuid.Must(uuid.NewV7()),
		Username:      username,
		PasswordHash:  hash,
		RecoveryEmail: recoveryEmail,
		IsActive:      true,
	}
	if err := s.AdminDB.CreateUserNoMailbox(r.Context(), u); err != nil {
		s.logger.Error("admin: failed to create user", "username", username, "error", err)
		http.Error(w, "Failed to create user", http.StatusInternalServerError)
		return
	}
	// Clean up the user row if any subsequent step fails so we don't leave orphans.
	committed := false
	defer func() {
		if !committed {
			if err := s.AdminDB.DeleteUser(context.Background(), u.ID); err != nil {
				s.logger.Error("admin: failed to clean up orphan user", "user_id", u.ID, "error", err)
			}
		}
	}()

	mode := r.FormValue("mode")
	s.logger.Info("admin: create user form values", "mode", mode,
		"recv_local", r.FormValue("recv_local"), "recv_domain", r.FormValue("recv_domain"),
		"send_local", r.FormValue("send_local"), "send_domain", r.FormValue("send_domain"),
		"mailbox_name", r.FormValue("mailbox_name"),
	)
	if mode == "existing" {
		mbID, err := uuid.Parse(r.FormValue("mailbox_id"))
		if err != nil {
			http.Error(w, "Invalid mailbox ID", http.StatusBadRequest)
			return
		}
		if err := s.AdminDB.AddUserToMailbox(r.Context(), mbID, u.ID); err != nil {
			s.logger.Error("admin: failed to add user to mailbox", "error", err)
			http.Error(w, "Failed to assign mailbox", http.StatusInternalServerError)
			return
		}
		if local, domain := strings.TrimSpace(r.FormValue("sa_local")), strings.TrimSpace(r.FormValue("sa_domain")); local != "" && domain != "" {
			sa := &models.SendingAddress{ID: uuid.Must(uuid.NewV7()), UserID: u.ID, MailboxID: mbID, Address: local + "@" + domain, IsActive: true}
			if err := s.AdminDB.AddSendingAddress(r.Context(), sa); err != nil {
				s.logger.Error("admin: failed to add sending address", "error", err)
			}
		}
	} else {
		mbName := strings.TrimSpace(r.FormValue("mailbox_name"))
		if mbName == "" {
			mbName = username
		}
		mb := &models.Mailbox{ID: uuid.Must(uuid.NewV7()), Name: mbName}
		if err := s.AdminDB.CreateMailbox(r.Context(), mb, u.ID); err != nil {
			s.logger.Error("admin: failed to create mailbox", "error", err)
			http.Error(w, "Failed to create mailbox", http.StatusInternalServerError)
			return
		}
		recvLocal, recvDomain := strings.TrimSpace(r.FormValue("recv_local")), strings.TrimSpace(r.FormValue("recv_domain"))
		if recvLocal == "" {
			recvLocal = username
		}
		if recvDomain != "" {
			pattern, err := buildAddressMappingPattern(recvLocal, recvDomain)
			if err != nil {
				http.Error(w, "Invalid receive pattern: "+err.Error(), http.StatusBadRequest)
				return
			}
			am := &models.AddressMapping{
				ID:             uuid.Must(uuid.NewV7()),
				AddressPattern: pattern,
				MailboxID:      mb.ID,
				Priority:       10,
				IsActive:       true,
			}
			if err := s.AdminDB.CreateAddressMapping(r.Context(), am); err != nil {
				s.logger.Error("admin: failed to create address mapping", "error", err)
			}
		}
		sendLocal, sendDomain := strings.TrimSpace(r.FormValue("send_local")), strings.TrimSpace(r.FormValue("send_domain"))
		if sendLocal == "" {
			sendLocal = username
		}
		if sendDomain != "" {
			sa := &models.SendingAddress{ID: uuid.Must(uuid.NewV7()), UserID: u.ID, MailboxID: mb.ID, Address: sendLocal + "@" + sendDomain, IsActive: true}
			if err := s.AdminDB.AddSendingAddress(r.Context(), sa); err != nil {
				s.logger.Error("admin: failed to add sending address", "error", err)
			}
		}
	}

	committed = true
	redirectAdmin(w, r, "/admin/users/"+u.ID.String())
}

func (s *Server) handleAdminUserDetail(w http.ResponseWriter, r *http.Request) {
	admin := userFromContext(r)
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	target, err := s.DB.GetUserByID(r.Context(), userID)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}
	mailboxes, err := s.AdminDB.ListMailboxes(r.Context(), userID)
	if err != nil {
		s.logger.Error("admin: failed to list mailboxes for user", "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	allMailboxes, err := s.AdminDB.ListAllMailboxes(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list all mailboxes", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	addrs, err := s.AdminDB.ListSendingAddresses(r.Context(), userID)
	if err != nil {
		s.logger.Error("admin: failed to list sending addresses for user", "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	dkimKeys, err := s.AdminDB.ListDKIMKeys(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list DKIM keys", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	s.renderAdmin(w, r, admin, "users", templates.AdminUserDetail(*target, mailboxes, allMailboxes, addrs, activeDomains(dkimKeys), csrf.Token(r)), target.Username)
}

func (s *Server) handleAdminUserToggleActive(w http.ResponseWriter, r *http.Request) {
	admin := userFromContext(r)
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if userID == admin.ID {
		http.Error(w, "Cannot change your own active status", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.ToggleUserActive(r.Context(), userID); err != nil {
		s.logger.Error("admin: failed to toggle user active", "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	if s.DB != nil {
		if target, err := s.DB.GetUserByID(r.Context(), userID); err == nil && !target.IsActive {
			if err := s.DB.ExpireAllWebmailSessionsForUser(r.Context(), userID, ""); err != nil {
				s.logger.Error("admin: failed to revoke sessions on deactivation", "user_id", userID, "error", err)
			}
			if err := s.DB.DeletePasswordResetsForUser(r.Context(), userID); err != nil {
				s.logger.Error("admin: failed to clear password resets on deactivation", "user_id", userID, "error", err)
			}
			if err := s.DB.DeleteTOTPPendingForUser(r.Context(), userID); err != nil {
				s.logger.Error("admin: failed to clear pending TOTP on deactivation", "user_id", userID, "error", err)
			}
			if s.Hub != nil {
				s.Hub.DisconnectUser(userID)
			}
		}
	}
	redirectAdmin(w, r, "/admin/users/"+userID.String())
}

func (s *Server) handleAdminUserToggleAdmin(w http.ResponseWriter, r *http.Request) {
	admin := userFromContext(r)
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if userID == admin.ID {
		http.Error(w, "Cannot change your own admin status", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.ToggleUserAdmin(r.Context(), userID); err != nil {
		s.logger.Error("admin: failed to toggle user admin", "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, "/admin/users/"+userID.String())
}

func (s *Server) handleAdminUserSetRecoveryEmail(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	email := strings.TrimSpace(r.FormValue("recovery_email"))
	if email != "" {
		if _, err := mail.ParseAddress(email); err != nil {
			http.Error(w, "Invalid email address.", http.StatusBadRequest)
			return
		}
	}
	if err := s.AdminDB.UpdateUserRecoveryEmail(r.Context(), userID, email); err != nil {
		s.logger.Error("admin: failed to update recovery email", "user_id", userID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, "/admin/users/"+userID.String())
}

func (s *Server) handleAdminUserAddSendingAddress(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	mailboxID, err := uuid.Parse(r.FormValue("mailbox_id"))
	if err != nil {
		http.Error(w, "Invalid mailbox ID", http.StatusBadRequest)
		return
	}
	local := strings.TrimSpace(r.FormValue("local"))
	domain := strings.TrimSpace(r.FormValue("domain"))
	if local == "" || domain == "" {
		http.Error(w, "Address and domain required", http.StatusBadRequest)
		return
	}
	address := local + "@" + domain
	sa := &models.SendingAddress{
		ID:        uuid.Must(uuid.NewV7()),
		UserID:    userID,
		MailboxID: mailboxID,
		Address:   address,
		IsActive:  true,
	}
	if err := s.AdminDB.AddSendingAddress(r.Context(), sa); err != nil {
		s.logger.Error("admin: failed to add sending address", "address", address, "error", err)
		http.Error(w, "Failed to add sending address", http.StatusInternalServerError)
		return
	}
	redirectAdmin(w, r, "/admin/users/"+userID.String())
}

func (s *Server) handleAdminUserAddMailbox(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if mbIDStr := r.FormValue("mailbox_id"); mbIDStr != "" {
		mbID, err := uuid.Parse(mbIDStr)
		if err != nil {
			http.Error(w, "Invalid mailbox ID", http.StatusBadRequest)
			return
		}
		if err := s.AdminDB.AddUserToMailbox(r.Context(), mbID, userID); err != nil {
			s.logger.Error("admin: failed to add user to mailbox", "user_id", userID, "mailbox_id", mbID, "error", err)
			http.Error(w, "Failed to add to mailbox", http.StatusInternalServerError)
			return
		}
	} else {
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			http.Error(w, "Name required", http.StatusBadRequest)
			return
		}
		mb := &models.Mailbox{ID: uuid.Must(uuid.NewV7()), Name: name}
		if err := s.AdminDB.CreateMailbox(r.Context(), mb, userID); err != nil {
			s.logger.Error("admin: failed to create mailbox for user", "user_id", userID, "error", err)
			http.Error(w, "Failed to create mailbox", http.StatusInternalServerError)
			return
		}
	}
	redirectAdmin(w, r, "/admin/users/"+userID.String())
}
