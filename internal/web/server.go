package web

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/internal/docs"
	"github.com/colormechadd/mailaroo/internal/mail"
	"github.com/colormechadd/mailaroo/internal/outbound"
	"github.com/colormechadd/mailaroo/internal/proxy"
	"github.com/colormechadd/mailaroo/internal/rspamd"
	"github.com/colormechadd/mailaroo/internal/storage"
	"github.com/colormechadd/mailaroo/static"
	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/csrf"
)

type Server struct {
	ServerConfig

	logger         *slog.Logger
	loginLimiters  *ipRateLimiter
	totpLimiters   *ipRateLimiter
	forgotLimiters *ipRateLimiter
	resetLimiters  *ipRateLimiter
	credLimiters   *ipRateLimiter
	pendingTOTP    *pendingTOTPStore
	proxyKey       []byte
	secureCookies  bool
}

type ServerConfig struct {
	Config      config.Config
	DB          db.WebDB
	AdminDB     db.AdminDB
	RateLimitDB db.RateLimitDB
	Storage     storage.Storage
	Hub         *Hub
	Sender      outbound.Sender
	Mail        *mail.Service
	Rspamd      *rspamd.Client
	DKIMEncKey  []byte
	Docs        *docs.Index
}

func NewServer(cfg ServerConfig) *Server {
	return &Server{
		ServerConfig:   cfg,
		logger:         slog.With("service", "web"),
		loginLimiters:  newIPRateLimiter(time.Minute, 10),
		totpLimiters:   newIPRateLimiter(time.Minute, 10),
		forgotLimiters: newIPRateLimiter(time.Minute, 5),
		resetLimiters:  newIPRateLimiter(time.Minute, 5),
		credLimiters:   newIPRateLimiter(time.Minute, 5),
		pendingTOTP:    newPendingTOTPStore(),
	}
}

// Close stops background cleanup goroutines owned by the server.
func (s *Server) Close() {
	if s.loginLimiters != nil {
		s.loginLimiters.Close()
	}
	if s.totpLimiters != nil {
		s.totpLimiters.Close()
	}
	if s.forgotLimiters != nil {
		s.forgotLimiters.Close()
	}
	if s.resetLimiters != nil {
		s.resetLimiters.Close()
	}
	if s.credLimiters != nil {
		s.credLimiters.Close()
	}
	if s.pendingTOTP != nil {
		s.pendingTOTP.Close()
	}
}

func (s *Server) slogLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := chiMiddleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		defer func() {
			s.logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"ip", r.RemoteAddr,
				"status", ww.Status(),
				"duration", time.Since(start).String(),
				"bytes", ww.BytesWritten(),
			)
		}()
		next.ServeHTTP(ww, r)
	})
}

func (s *Server) Routes() http.Handler {
	csrfKey, err := s.Config.CSRFAuthKeyBytes()
	if err != nil {
		panic("WEB_CSRF_AUTH_KEY: " + err.Error())
	}
	if pk, err := proxy.DeriveKey(csrfKey); err != nil {
		panic("failed to derive proxy signing key: " + err.Error())
	} else {
		s.proxyKey = pk
	}
	s.secureCookies = len(s.Config.Web.CertFile) > 0 || s.Config.Web.TrustProxy
	csrfMiddleware := csrf.Protect(
		csrfKey,
		csrf.Secure(s.secureCookies),
		csrf.RequestHeader("X-CSRF-Token"),
		csrf.FieldName("gorilla.csrf.Token"),
		csrf.ErrorHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.logger.Warn("CSRF token invalid", "method", r.Method, "path", r.URL.Path, "reason", csrf.FailureReason(r))
			http.Error(w, "Forbidden - CSRF token invalid", http.StatusForbidden)
		})),
	)

	trustedNets, invalidProxies := parseTrustedProxies(s.Config.Web.TrustedProxies)
	strictProxyPeers := len(s.Config.Web.TrustedProxies) > 0
	if len(invalidProxies) > 0 {
		s.logger.Error("invalid entries in WEB_TRUSTED_PROXIES ignored; peer verification remains strict", "invalid", invalidProxies)
	}
	if strictProxyPeers && len(trustedNets) == 0 {
		s.logger.Error("WEB_TRUSTED_PROXIES contains no valid CIDRs/IPs; forwarding headers will be rejected for all peers")
	}
	if s.Config.Web.TrustProxy && !strictProxyPeers {
		s.logger.Warn("WEB_TRUST_PROXY is enabled without WEB_TRUSTED_PROXIES; configure trusted proxy CIDRs to prevent forwarding-header spoofing")
	}

	r := chi.NewRouter()

	r.Use(chiMiddleware.RequestID)
	if s.Config.Web.TrustProxy {
		r.Use(s.trustedProxyRealIP(trustedNets, strictProxyPeers))
	}
	r.Use(s.slogLogger)
	r.Use(chiMiddleware.Recoverer)
	r.Use(s.securityHeaders)
	r.Use(htmxCacheHeaders)
	r.Use(htmxCSRFMiddleware)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		s.logger.Warn("route not found", "method", r.Method, "path", r.URL.Path, "ip", r.RemoteAddr)
		http.Error(w, "Not found", http.StatusNotFound)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.logger.Warn("method not allowed", "method", r.Method, "path", r.URL.Path, "ip", r.RemoteAddr)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})

	fs := http.FileServer(http.FS(static.FS))
	r.Handle("/static/*", http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		fs.ServeHTTP(w, r)
	})))

	r.Get("/login", s.handleLoginGet)
	r.Post("/login", s.handleLoginPost)
	r.Post("/logout", s.handleLogout)
	r.Get("/forgot-password", s.handleForgotPasswordGet)
	r.Post("/forgot-password", s.handleForgotPasswordPost)
	r.Get("/reset-password", s.handleResetPasswordGet)
	r.Post("/reset-password", s.handleResetPasswordPost)
	r.Get("/verify-totp", s.handleTOTPVerifyGet)
	r.Post("/verify-totp", s.handleTOTPVerifyPost)

	r.Group(func(r chi.Router) {
		r.Use(s.AuthMiddleware)
		r.Get("/proxy/image", s.handleProxyImage)
		r.Get("/", s.handleDashboard)
		r.Get("/events", s.handleEvents)
		r.Get("/docs", s.handleDocsIndex)
		r.Get("/docs/search", s.handleDocsSearch)
		r.Get("/docs/*", s.handleDocsPage)
		r.Get("/mailbox/{mailboxID}", s.handleMailboxView)
		r.Get("/mailbox/{mailboxID}/more", s.handleMailboxMore)
		r.Get("/mailbox/{mailboxID}/search", s.handleMailboxSearch)
		r.Get("/mailbox/{mailboxID}/search/more", s.handleSearchMore)
		r.Get("/mailbox/{mailboxID}/unread-count", s.handleMailboxUnreadCount)
		r.Group(func(r chi.Router) {
			r.Use(s.validateUserAccessToEmailID)

			r.Get("/email/{emailID}", s.handleEmailView)
			r.Get("/email/{emailID}/headers", s.handleEmailHeaders)
			r.Get("/email/{emailID}/pipeline", s.handleEmailPipeline)
			r.Post("/email/{emailID}/star", s.handleEmailStar)
			r.Post("/email/{emailID}/archive", s.handleEmailArchive)
			r.Post("/email/{emailID}/unread", s.handleEmailMarkUnread)
			r.Post("/email/{emailID}/delete", s.handleEmailDelete)
			r.Post("/email/{emailID}/release", s.handleEmailRelease)
			r.Post("/email/{emailID}/mark-spam", s.handleEmailMarkSpam)
			r.Post("/email/{emailID}/mark-ham", s.handleEmailMarkHam)
			r.Post("/email/{emailID}/unsubscribe", s.handleEmailUnsubscribe)
			r.Post("/email/{emailID}/block", s.handleEmailBlockSender)
			r.Post("/email/{emailID}/delete-and-block", s.handleEmailDeleteAndBlock)
			r.Post("/email/{emailID}/category", s.handleEmailCategory)
		})
		r.Get("/attachment/{attachmentID}", s.handleAttachmentDownload)

		r.Get("/compose", s.handleCompose)
		r.Post("/compose/markdown-preview", s.handleMarkdownPreview)
		r.Post("/send", s.handleEmailSend)

		r.Get("/user-info", s.handleUserInfo)
		r.Post("/user/change-password", s.handleChangePassword)
		r.Post("/user/recovery-email", s.handleUserUpdateRecoveryEmail)
		r.Post("/user/sending-address/{saID}/display-name", s.handleUpdateDisplayName)
		r.Get("/user/totp/setup", s.handleTOTPSetupGet)
		r.Post("/user/totp/enable", s.handleTOTPEnablePost)
		r.Post("/user/totp/disable", s.handleTOTPDisablePost)
		r.Post("/user/totp/backup-codes/regenerate", s.handleTOTPRegenerateBackupCodes)
		r.Post("/user/sessions/{sessionID}/cancel", s.handleCancelSession)
		r.Post("/user/custom-css", s.handleUpdateCustomCSS)

		r.Post("/draft", s.handleDraftSave)
		r.Delete("/draft/{draftID}", s.handleDraftDelete)

		r.Get("/contacts/search", s.handleContactSearch)
		r.Get("/mailbox/{mailboxID}/contacts", s.handleContactsPage)
		r.Post("/mailbox/{mailboxID}/contacts", s.handleContactCreate)
		r.Get("/mailbox/{mailboxID}/contacts/{contactID}", s.handleContactView)
		r.Put("/mailbox/{mailboxID}/contacts/{contactID}", s.handleContactUpdate)
		r.Delete("/mailbox/{mailboxID}/contacts/{contactID}", s.handleContactDelete)
		r.Post("/mailbox/{mailboxID}/contacts/{contactID}/favorite", s.handleContactToggleFavorite)
		r.Post("/mailbox/{mailboxID}/contacts/{contactID}/block", s.handleContactToggleBlock)
		r.Post("/email/{emailID}/add-contact", s.handleAddContactFromEmail)

		r.Post("/mailbox/{mailboxID}/bulk", s.handleBulkEmailAction)
		r.Post("/mailbox/{mailboxID}/empty-trash", s.handleEmptyTrash)
		r.Get("/mailbox/{mailboxID}/filters", s.handleFilterRulesList)
		r.Post("/mailbox/{mailboxID}/filters", s.handleFilterRuleCreate)
		r.Get("/mailbox/{mailboxID}/filters/new", s.handleFilterRuleNew)
		r.Get("/mailbox/{mailboxID}/filters/{ruleID}/edit", s.handleFilterRuleEdit)
		r.Put("/mailbox/{mailboxID}/filters/{ruleID}", s.handleFilterRuleUpdate)
		r.Post("/mailbox/{mailboxID}/filters/{ruleID}", s.handleFilterRuleUpdate)
		r.Delete("/mailbox/{mailboxID}/filters/{ruleID}", s.handleFilterRuleDelete)
		r.Post("/mailbox/{mailboxID}/filters/reorder", s.handleFilterRuleReorder)
		r.Post("/mailbox/{mailboxID}/block-rules", s.handleManualBlockSender)
		r.Delete("/mailbox/{mailboxID}/block-rules/{blockRuleID}", s.handleUnblockSender)

		r.Group(func(r chi.Router) {
			r.Use(s.AdminMiddleware)
			r.Get("/admin", s.handleAdminRedirect)
			r.Get("/admin/users", s.handleAdminUserList)
			r.Post("/admin/users", s.handleAdminUserCreate)
			r.Get("/admin/users/{userID}", s.handleAdminUserDetail)
			r.Post("/admin/users/{userID}/toggle-active", s.handleAdminUserToggleActive)
			r.Post("/admin/users/{userID}/toggle-admin", s.handleAdminUserToggleAdmin)
			r.Post("/admin/users/{userID}/recovery-email", s.handleAdminUserSetRecoveryEmail)
			r.Post("/admin/users/{userID}/mailboxes", s.handleAdminUserAddMailbox)
			r.Post("/admin/users/{userID}/sending-addresses", s.handleAdminUserAddSendingAddress)
			r.Get("/admin/mailboxes", s.handleAdminMailboxList)
			r.Post("/admin/mailboxes", s.handleAdminMailboxCreate)
			r.Get("/admin/mailboxes/{mailboxID}", s.handleAdminMailboxDetail)
			r.Post("/admin/mailboxes/{mailboxID}/add-user", s.handleAdminMailboxAddUser)
			r.Delete("/admin/mailboxes/{mailboxID}/users/{userID}", s.handleAdminMailboxRemoveUser)
			r.Post("/admin/mailboxes/{mailboxID}/add-mapping", s.handleAdminMailboxAddMapping)
			r.Delete("/admin/mailboxes/{mailboxID}/mappings/{mappingID}", s.handleAdminMailboxRemoveMapping)
			r.Get("/admin/sending-addresses", s.handleAdminSendingAddressList)
			r.Post("/admin/sending-addresses", s.handleAdminSendingAddressCreate)
			r.Post("/admin/sending-addresses/{saID}/deactivate", s.handleAdminSendingAddressDeactivate)
			r.Post("/admin/sending-addresses/{saID}/reactivate", s.handleAdminSendingAddressReactivate)
			r.Get("/admin/domains", s.handleAdminDomainList)
			r.Post("/admin/domains", s.handleAdminDomainCreate)
			r.Get("/admin/domains/{domain}/dns", s.handleAdminDomainDNS)
			r.Post("/admin/domains/{domain}/verify", s.handleAdminDomainVerify)
			r.Post("/admin/domains/{domain}/rotate", s.handleAdminDomainRotate)
			r.Get("/admin/configuration", s.handleAdminConfiguration)
		})
	})

	handler := csrfMiddleware(r)
	if s.Config.Web.TrustProxy {
		handler = s.forwardedHostMiddleware(trustedNets, strictProxyPeers)(handler)
	}
	return handler
}
