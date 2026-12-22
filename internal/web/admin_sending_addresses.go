package web

import (
	"net/http"
	"strings"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

func (s *Server) handleAdminSendingAddressList(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	addrs, err := s.AdminDB.ListAllSendingAddresses(r.Context())
	if err != nil {
		s.logger.Error("admin: failed to list sending addresses", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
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
	s.renderAdmin(w, r, user, "sending-addresses", templates.AdminSendingAddressList(addrs, users, mailboxes, csrf.Token(r)), "Sending Addresses")
}

func (s *Server) handleAdminSendingAddressCreate(w http.ResponseWriter, r *http.Request) {
	userIDStr := r.FormValue("user_id")
	mailboxIDStr := r.FormValue("mailbox_id")
	address := strings.TrimSpace(r.FormValue("address"))
	if userIDStr == "" || mailboxIDStr == "" || address == "" {
		http.Error(w, "All fields required", http.StatusBadRequest)
		return
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		http.Error(w, "Invalid user ID", http.StatusBadRequest)
		return
	}
	mailboxID, err := uuid.Parse(mailboxIDStr)
	if err != nil {
		http.Error(w, "Invalid mailbox ID", http.StatusBadRequest)
		return
	}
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
	redirectAdmin(w, r, "/admin/sending-addresses")
}

func (s *Server) handleAdminSendingAddressReactivate(w http.ResponseWriter, r *http.Request) {
	saID, err := uuid.Parse(chi.URLParam(r, "saID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.ReactivateSendingAddress(r.Context(), saID); err != nil {
		s.logger.Error("admin: failed to reactivate sending address", "sa_id", saID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	dest := safeRedirect(r.FormValue("redirect_to"), "/admin/sending-addresses")
	redirectAdmin(w, r, dest)
}

func (s *Server) handleAdminSendingAddressDeactivate(w http.ResponseWriter, r *http.Request) {
	saID, err := uuid.Parse(chi.URLParam(r, "saID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	if err := s.AdminDB.DeactivateSendingAddress(r.Context(), saID); err != nil {
		s.logger.Error("admin: failed to deactivate sending address", "sa_id", saID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	dest := safeRedirect(r.FormValue("redirect_to"), "/admin/sending-addresses")
	redirectAdmin(w, r, dest)
}
