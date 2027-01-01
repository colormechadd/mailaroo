package web

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"net"
	"net/http"
	"time"

	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/templates"
	"github.com/gorilla/csrf"
	qrcode "github.com/skip2/go-qrcode"
)

// --- Login TOTP verification ---

func (s *Server) handleTOTPVerifyGet(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("mailaroo_totp_pending")
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	pending, err := s.DB.GetTOTPPendingByToken(r.Context(), cookie.Value)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_ = pending
	templates.TOTPVerifyPage("", csrf.Token(r)).Render(r.Context(), w)
}

const maxTOTPPendingFailures = 5

func (s *Server) clearTOTPPendingCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "mailaroo_totp_pending",
		Value:    "",
		Expires:  time.Now().Add(-1 * time.Hour),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteStrictMode,
		Path:     "/",
	})
}

func (s *Server) handleTOTPVerifyPost(w http.ResponseWriter, r *http.Request) {
	remoteIP, _, _ := net.SplitHostPort(r.RemoteAddr)
	if remoteIP == "" {
		remoteIP = r.RemoteAddr
	}

	if s.totpLimiters != nil && !s.totpLimiters.Allow(remoteIP) {
		s.logger.Warn("TOTP verification rate limited", "ip", remoteIP)
		http.Error(w, "Too many failed attempts, please try again later", http.StatusTooManyRequests)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	cookie, err := r.Cookie("mailaroo_totp_pending")
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	pending, err := s.DB.GetTOTPPendingByToken(r.Context(), cookie.Value)
	if err != nil {
		s.clearTOTPPendingCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	user, err := s.DB.GetUserByID(r.Context(), pending.UserID)
	if err != nil || !user.IsActive || !user.TOTPEnabled || user.TOTPSecret == nil {
		s.clearTOTPPendingCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	code := r.FormValue("code")
	verified := false

	if step, ok := auth.ValidateTOTPCodeStep(code, *user.TOTPSecret); ok {
		accepted, err := s.DB.RecordTOTPStep(r.Context(), user.ID, step)
		if err != nil {
			s.logger.Error("failed to record TOTP step", "user_id", user.ID, "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		verified = accepted
	} else if matchedHash := auth.VerifyBackupCodeHash(code, user.TOTPBackupCodes); matchedHash != "" {
		consumed, err := s.DB.ConsumeTOTPBackupCode(r.Context(), user.ID, matchedHash)
		if err != nil {
			s.logger.Error("failed to consume backup code", "user_id", user.ID, "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		verified = consumed
	}

	if !verified {
		revoked, err := s.DB.IncrementTOTPPendingFailure(r.Context(), cookie.Value, maxTOTPPendingFailures)
		if err != nil {
			s.logger.Error("failed to record TOTP failure", "user_id", user.ID, "error", err)
		}
		if revoked {
			s.clearTOTPPendingCookie(w)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		templates.TOTPVerifyPage("Invalid code. Please try again.", csrf.Token(r)).Render(r.Context(), w)
		return
	}

	// Atomically consume the pending token so concurrent requests cannot mint duplicate sessions.
	if _, err := s.DB.ConsumeTOTPPending(r.Context(), cookie.Value); err != nil {
		s.clearTOTPPendingCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	s.clearTOTPPendingCookie(w)

	token := generateToken()
	expires := time.Now().Add(time.Duration(s.Config.Web.SessionExpirationSeconds) * time.Second)
	if err := s.DB.CreateWebmailSession(r.Context(), user.ID, token, r.RemoteAddr, r.UserAgent(), expires); err != nil {
		s.logger.Error("failed to create session after TOTP", "user_id", user.ID, "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "mailaroo_session",
		Value:    token,
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteStrictMode,
		Path:     "/",
	})

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- User settings TOTP setup ---

func (s *Server) handleTOTPSetupGet(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)

	key, err := auth.GenerateTOTPKey(user.Username, "Mailaroo")
	if err != nil {
		s.logger.Error("failed to generate TOTP key", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	// Store the secret server-side; never trust it back from the client.
	s.pendingTOTP.Set(user.ID, key.Secret())

	img, err := key.Image(200, 200)
	if err != nil {
		s.logger.Error("failed to generate TOTP QR image", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	templates.TOTPSetupFragment(key.Secret(), qrDataURL, "").Render(r.Context(), w)
}

func (s *Server) handleTOTPEnablePost(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if s.credLimiters != nil && !s.credLimiters.Allow(user.ID.String()) {
		http.Error(w, "Too many attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	// Prevent silent re-enrollment: require disable-then-enable flow.
	if user.TOTPEnabled {
		http.Error(w, "Two-factor authentication is already enabled. Disable it first before re-enrolling.", http.StatusBadRequest)
		return
	}

	// Retrieve the server-side secret; never accept one from the client.
	secret, ok := s.pendingTOTP.Get(user.ID)
	if !ok {
		http.Error(w, "Setup session expired. Please start again.", http.StatusBadRequest)
		return
	}

	code := r.FormValue("code")

	step, valid := auth.ValidateTOTPCodeStep(code, secret)
	if !valid {
		// Re-generate QR for the stored secret so the user can try again.
		qr, err := qrcode.New("otpauth://totp/Mailaroo:"+user.Username+"?secret="+secret+"&issuer=Mailaroo", qrcode.Medium)
		if err != nil {
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		png, err := qr.PNG(200)
		if err != nil {
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		// Re-store so the pending entry remains valid for the next attempt.
		s.pendingTOTP.Set(user.ID, secret)
		templates.TOTPSetupFragment(secret, qrDataURL, "Invalid verification code. Please try again.").Render(r.Context(), w)
		return
	}

	plainCodes, hashedCodes, err := auth.GenerateBackupCodes()
	if err != nil {
		s.logger.Error("failed to generate backup codes", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	if err := s.DB.SaveTOTPSetup(r.Context(), user.ID, secret, hashedCodes); err != nil {
		s.logger.Error("failed to save TOTP setup", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	// Record the enrollment step so the same code cannot be replayed immediately after enabling.
	if _, err := s.DB.RecordTOTPStep(r.Context(), user.ID, step); err != nil {
		s.logger.Error("failed to record enrollment TOTP step", "user_id", user.ID, "error", err)
	}

	s.pendingTOTP.Delete(user.ID)
	templates.TOTPBackupCodesFragment(plainCodes).Render(r.Context(), w)
}

func (s *Server) handleTOTPDisablePost(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if s.credLimiters != nil && !s.credLimiters.Allow(user.ID.String()) {
		http.Error(w, "Too many attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	password := r.FormValue("password")
	match, err := auth.ComparePassword(password, user.PasswordHash)
	if err != nil || !match {
		templates.TOTPEnabledSection("Incorrect password.").Render(r.Context(), w)
		return
	}

	if err := s.DB.DisableTOTP(r.Context(), user.ID); err != nil {
		s.logger.Error("failed to disable TOTP", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	templates.TOTPDisabledFragment("").Render(r.Context(), w)
}

func (s *Server) handleTOTPRegenerateBackupCodes(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if s.credLimiters != nil && !s.credLimiters.Allow(user.ID.String()) {
		http.Error(w, "Too many attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	if !user.TOTPEnabled || user.TOTPSecret == nil {
		http.Error(w, "2FA not enabled", http.StatusBadRequest)
		return
	}

	code := r.FormValue("code")
	verified := false
	if step, ok := auth.ValidateTOTPCodeStep(code, *user.TOTPSecret); ok {
		accepted, err := s.DB.RecordTOTPStep(r.Context(), user.ID, step)
		if err != nil {
			s.logger.Error("failed to record TOTP step", "user_id", user.ID, "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		verified = accepted
	} else if matchedHash := auth.VerifyBackupCodeHash(code, user.TOTPBackupCodes); matchedHash != "" {
		consumed, err := s.DB.ConsumeTOTPBackupCode(r.Context(), user.ID, matchedHash)
		if err != nil {
			s.logger.Error("failed to consume backup code", "user_id", user.ID, "error", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}
		verified = consumed
	}
	if !verified {
		http.Error(w, "Invalid TOTP code", http.StatusForbidden)
		return
	}

	plainCodes, hashedCodes, err := auth.GenerateBackupCodes()
	if err != nil {
		s.logger.Error("failed to generate backup codes", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	if err := s.DB.RegenerateTOTPBackupCodes(r.Context(), user.ID, hashedCodes); err != nil {
		s.logger.Error("failed to regenerate backup codes", "user_id", user.ID, "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	templates.TOTPBackupCodesFragment(plainCodes).Render(r.Context(), w)
}
