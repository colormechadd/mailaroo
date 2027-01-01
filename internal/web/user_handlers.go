package web

import (
	"io"
	"mime"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

var inlineSafeMediaTypes = map[string]bool{
	"image/png":       true,
	"image/jpeg":      true,
	"image/gif":       true,
	"image/webp":      true,
	"application/pdf": true,
}

func safeAttachmentDisposition(contentType, filename string) (mediaType, disposition string) {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType == "" {
		mediaType = "application/octet-stream"
	}
	mediaType = strings.ToLower(mediaType)

	dispType := "attachment"
	if inlineSafeMediaTypes[mediaType] {
		dispType = "inline"
	}
	params := map[string]string{}
	if filename != "" {
		params["filename"] = filename
	}
	disposition = mime.FormatMediaType(dispType, params)
	if disposition == "" {
		disposition = dispType
	}
	return mediaType, disposition
}

func (s *Server) handleAttachmentDownload(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	attID, err := uuid.Parse(chi.URLParam(r, "attachmentID"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	att, err := s.DB.GetAttachmentByIDForUser(r.Context(), attID, user.ID)
	if err != nil {
		s.logger.Error("attachment not found or forbidden", "att_id", attID, "user_id", user.ID, "error", err)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	rc, err := s.Storage.Get(r.Context(), att.StorageKey)
	if err != nil {
		s.logger.Error("failed to fetch attachment", "key", att.StorageKey, "error", err)
		http.Error(w, "Failed to load", http.StatusInternalServerError)
		return
	}
	defer rc.Close()

	bodyReader, err := s.Mail.DecompressReader(rc, att.StorageKey)
	if err != nil {
		s.logger.Error("failed to decompress attachment", "key", att.StorageKey, "error", err)
		http.Error(w, "Failed to load", http.StatusInternalServerError)
		return
	}
	if closer, ok := bodyReader.(io.Closer); ok {
		defer closer.Close()
	}

	mediaType, disposition := safeAttachmentDisposition(att.ContentType, att.Filename)
	s.logger.Debug("serving attachment", "media_type", mediaType, "disposition", disposition)
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	io.Copy(w, bodyReader)
}

func (s *Server) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)

	mailboxes, err := s.DB.GetMailboxesByUserID(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch mailboxes", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	sendingAddresses, err := s.DB.GetActiveSendingAddresses(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch sending addresses", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	sessions, err := s.DB.ListActiveSessions(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to fetch active sessions", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	currentToken := ""
	if c, err := r.Cookie("mailaroo_session"); err == nil {
		currentToken = c.Value
	}

	currentMailboxID := defaultMailboxID(mailboxes)
	s.render(w, r, user, mailboxes, currentMailboxID, "account", templates.UserInfo(user, mailboxes, sendingAddresses, sessions, currentToken), "Account")
}

func (s *Server) handleCancelSession(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	sessionID, err := uuid.Parse(chi.URLParam(r, "sessionID"))
	if err != nil {
		http.Error(w, "Invalid session ID", http.StatusBadRequest)
		return
	}

	if err := s.DB.ExpireWebmailSessionByID(r.Context(), sessionID, user.ID); err != nil {
		s.logger.Error("failed to cancel session", "session_id", sessionID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	sessions, err := s.DB.ListActiveSessions(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("failed to list sessions after cancel", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	currentToken := ""
	if c, err := r.Cookie("mailaroo_session"); err == nil {
		currentToken = c.Value
	}

	templates.SessionsList(sessions, currentToken).Render(r.Context(), w)
}

func (s *Server) handleUpdateDisplayName(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	saIDRaw := chi.URLParam(r, "saID")
	saID, err := uuid.Parse(saIDRaw)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	displayName := r.FormValue("display_name")

	err = s.DB.UpdateSendingAddressDisplayName(r.Context(), saID, user.ID, displayName)
	if err != nil {
		s.logger.Error("failed to update display name", "user_id", user.ID, "sa_id", saID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if s.credLimiters != nil && !s.credLimiters.Allow(user.ID.String()) {
		http.Error(w, "Too many attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	currentPassword := r.FormValue("current_password")
	newPassword := r.FormValue("new_password")
	confirmPassword := r.FormValue("confirm_password")

	if newPassword == "" || len(newPassword) < 8 {
		templates.ChangePasswordMessage("New password must be at least 8 characters.", true).Render(r.Context(), w)
		return
	}
	if len(newPassword) > auth.MaxPasswordBytes {
		templates.ChangePasswordMessage("New password is too long.", true).Render(r.Context(), w)
		return
	}
	if newPassword != confirmPassword {
		templates.ChangePasswordMessage("New passwords do not match.", true).Render(r.Context(), w)
		return
	}

	match, err := auth.ComparePassword(currentPassword, user.PasswordHash)
	if err != nil || !match {
		templates.ChangePasswordMessage("Current password is incorrect.", true).Render(r.Context(), w)
		return
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		s.logger.Error("failed to hash new password", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	if err := s.DB.UpdateUserPassword(r.Context(), user.ID, hash); err != nil {
		s.logger.Error("failed to update password", "user_id", user.ID, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Rotate the current session token and revoke all other sessions, reset tokens, and pending TOTP logins.
	newToken := generateToken()
	expSeconds := s.Config.Web.SessionExpirationSeconds
	if expSeconds <= 0 {
		expSeconds = 86400 * 30
	}
	expires := time.Now().Add(time.Duration(expSeconds) * time.Second)
	if err := s.DB.CreateWebmailSession(r.Context(), user.ID, newToken, r.RemoteAddr, r.UserAgent(), expires); err != nil {
		s.logger.Error("failed to rotate session after password change", "user_id", user.ID, "error", err)
	} else {
		http.SetCookie(w, &http.Cookie{
			Name:     "mailaroo_session",
			Value:    newToken,
			Expires:  expires,
			HttpOnly: true,
			Secure:   s.secureCookies,
			SameSite: http.SameSiteStrictMode,
			Path:     "/",
		})
		if err := s.DB.ExpireAllWebmailSessionsForUser(r.Context(), user.ID, newToken); err != nil {
			s.logger.Error("failed to expire other sessions after password change", "user_id", user.ID, "error", err)
		}
	}
	if err := s.DB.DeletePasswordResetsForUser(r.Context(), user.ID); err != nil {
		s.logger.Error("failed to clear password reset tokens after password change", "user_id", user.ID, "error", err)
	}
	if err := s.DB.DeleteTOTPPendingForUser(r.Context(), user.ID); err != nil {
		s.logger.Error("failed to clear pending TOTP tokens after password change", "user_id", user.ID, "error", err)
	}
	if s.Hub != nil {
		s.Hub.DisconnectUser(user.ID)
	}

	s.logger.Info("password changed", "user_id", user.ID)
	templates.ChangePasswordMessage("Password updated successfully.", false).Render(r.Context(), w)
}

func (s *Server) handleUserUpdateRecoveryEmail(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if s.credLimiters != nil && !s.credLimiters.Allow(user.ID.String()) {
		http.Error(w, "Too many attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	currentPassword := r.FormValue("current_password")
	email := strings.TrimSpace(r.FormValue("recovery_email"))

	if email != "" {
		if _, err := mail.ParseAddress(email); err != nil {
			templates.ChangePasswordMessage("Invalid email address.", true).Render(r.Context(), w)
			return
		}
	}

	match, err := auth.ComparePassword(currentPassword, user.PasswordHash)
	if err != nil || !match {
		templates.ChangePasswordMessage("Current password is incorrect.", true).Render(r.Context(), w)
		return
	}

	if err := s.DB.UpdateUserRecoveryEmail(r.Context(), user.ID, email); err != nil {
		s.logger.Error("failed to update recovery email", "user_id", user.ID, "error", err)
		templates.ChangePasswordMessage("Failed to update recovery email.", true).Render(r.Context(), w)
		return
	}

	s.logger.Info("recovery email updated", "user_id", user.ID, "email", email)
	templates.ChangePasswordMessage("Recovery email updated successfully.", false).Render(r.Context(), w)
}

func (s *Server) handleUpdateCustomCSS(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)

	css := r.FormValue("custom_css")

	if err := validateCSS(css); err != nil {
		templates.ChangePasswordMessage("Invalid CSS: "+err.Error(), true).Render(r.Context(), w)
		return
	}

	if err := s.DB.UpdateUserCustomCSS(r.Context(), user.ID, css); err != nil {
		s.logger.Error("failed to update custom CSS", "user_id", user.ID, "error", err)
		templates.ChangePasswordMessage("Failed to update custom CSS.", true).Render(r.Context(), w)
		return
	}

	user.CustomCSS = css
	s.logger.Info("custom CSS updated", "user_id", user.ID)
	templates.ChangePasswordMessage("Custom CSS saved.", false).Render(r.Context(), w)
}
