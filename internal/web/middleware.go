package web

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/csrf"
)

type contextKey int

const (
	ctxKeyUser contextKey = iota
	ctxKeyEmail
)

func userFromContext(r *http.Request) *models.User {
	u, _ := r.Context().Value(ctxKeyUser).(*models.User)
	return u
}

func emailFromContext(r *http.Request) *models.Email {
	e, _ := r.Context().Value(ctxKeyEmail).(*models.Email)
	return e
}

func parseTrustedProxies(raw []string) ([]*net.IPNet, []string) {
	var nets []*net.IPNet
	var invalid []string
	for _, entry := range raw {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if _, ipNet, err := net.ParseCIDR(entry); err == nil {
			nets = append(nets, ipNet)
			continue
		}
		if ip := net.ParseIP(entry); ip != nil {
			if ip4 := ip.To4(); ip4 != nil {
				nets = append(nets, &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)})
			} else {
				nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
			}
			continue
		}
		invalid = append(invalid, entry)
	}
	return nets, invalid
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func peerIPFromRemoteAddr(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return net.ParseIP(strings.Trim(host, "[]"))
}

func isValidHostHeader(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' || c == '@' || c == '?' || c == '#' {
			return false
		}
	}
	return true
}

// trustedProxyRealIP safely resolves the client IP from X-Forwarded-For (walking
// all header lines and comma-separated values right-to-left) or X-Real-IP without
// trusting spoofable leftmost XFF entries or True-Client-IP.
// When strictPeers is true (i.e. WEB_TRUSTED_PROXIES was configured), forwarding
// headers are honored only when the direct TCP peer matches trustedNets (failing
// closed if trustedNets is empty due to invalid config).
func (s *Server) trustedProxyRealIP(trustedNets []*net.IPNet, strictPeers bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peerIP := peerIPFromRemoteAddr(r.RemoteAddr)
			if strictPeers && !ipInNets(peerIP, trustedNets) {
				next.ServeHTTP(w, r)
				return
			}

			var resolvedIP string
			if xffVals := r.Header.Values("X-Forwarded-For"); len(xffVals) > 0 {
			outer:
				for hIdx := len(xffVals) - 1; hIdx >= 0; hIdx-- {
					parts := strings.Split(xffVals[hIdx], ",")
					for i := len(parts) - 1; i >= 0; i-- {
						candidate := strings.TrimSpace(parts[i])
						ip := net.ParseIP(candidate)
						if ip == nil {
							continue
						}
						if strictPeers && ipInNets(ip, trustedNets) {
							continue
						}
						resolvedIP = ip.String()
						break outer
					}
				}
			} else if xriVals := r.Header.Values("X-Real-IP"); len(xriVals) > 0 {
				if ip := net.ParseIP(strings.TrimSpace(xriVals[len(xriVals)-1])); ip != nil {
					resolvedIP = ip.String()
				}
			}

			if resolvedIP != "" {
				r.RemoteAddr = resolvedIP
			}
			next.ServeHTTP(w, r)
		})
	}
}

func lastForwardedHeaderValue(vals []string) string {
	for hIdx := len(vals) - 1; hIdx >= 0; hIdx-- {
		parts := strings.Split(vals[hIdx], ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if trimmed := strings.TrimSpace(parts[i]); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// forwardedHostMiddleware applies X-Forwarded-Host only from trusted proxies
// (reading the rightmost proxy-appended entry) and validates it against host
// syntax and BaseURL host when configured.
func (s *Server) forwardedHostMiddleware(trustedNets []*net.IPNet, strictPeers bool) func(http.Handler) http.Handler {
	var allowedHost string
	if base := strings.TrimSpace(s.Config.Web.BaseURL); base != "" {
		if u, err := url.Parse(base); err == nil && u.Host != "" {
			allowedHost = strings.ToLower(u.Host)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strictPeers && !ipInNets(peerIPFromRemoteAddr(r.RemoteAddr), trustedNets) {
				next.ServeHTTP(w, r)
				return
			}
			if host := lastForwardedHeaderValue(r.Header.Values("X-Forwarded-Host")); isValidHostHeader(host) {
				if allowedHost == "" || strings.EqualFold(host, allowedHost) {
					r.Host = host
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// webContentSecurityPolicy defines the Content-Security-Policy applied to the
// webmail and admin UI.
//   - script-src omits 'unsafe-inline' (all scripts are vendored under /static/
//     and no inline <script> or on*= handlers are used), but keeps 'unsafe-eval'
//     because the vendored standard Alpine.js build evaluates directive
//     expressions via AsyncFunction.
//   - style-src allows 'unsafe-inline' for Trix/CodeMirror/HTMX runtime styles
//     and sandboxed email <iframe srcdoc> documents (which inherit parent CSP).
//   - img-src allows data: (TOTP QR codes, Trix toolbar icons, inline CID email
//     images) and blob: (Markdown compose inline image previews).
//   - Endpoints that serve untrusted bytes (/proxy/image, /attachment/{id})
//     override this header with "default-src 'none'; sandbox".
const webContentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self' 'unsafe-eval'; " +
	"script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"object-src 'none'; " +
	"media-src 'none'; " +
	"frame-src 'none'; " +
	"frame-ancestors 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'"

const webPermissionsPolicy = "geolocation=(), microphone=(), camera=(), payment=(), usb=(), magnetometer=(), gyroscope=(), accelerometer=()"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	var httpsBaseURL bool
	if base := strings.TrimSpace(s.Config.Web.BaseURL); base != "" {
		if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Scheme, "https") {
			httpsBaseURL = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", webPermissionsPolicy)
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Origin-Agent-Cluster", "?1")
		w.Header().Set("X-Permitted-Cross-Domain-Policies", "none")
		w.Header().Set("X-DNS-Prefetch-Control", "off")
		if s.secureCookies || httpsBaseURL || r.TLS != nil || strings.EqualFold(lastForwardedHeaderValue(r.Header.Values("X-Forwarded-Proto")), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		w.Header().Set("Content-Security-Policy", webContentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func htmxCSRFMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only inject the header if it's an HTMX request
		// This prevents bloating standard page loads where the token is already in the HTML
		if r.Header.Get("HX-Request") == "true" {
			token := csrf.Token(r)
			w.Header().Set("X-CSRF-Token", token)
		}

		next.ServeHTTP(w, r)
	})
}

// htmxCacheHeaders prevents browsers and proxies from caching partial HTMX
// fragments under the same URL as full HTML documents (which causes unstyled
// pages on back/forward or reload).
func htmxCacheHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/static/") && p != "/proxy/image" && !strings.HasPrefix(p, "/attachment/") {
			w.Header().Add("Vary", "HX-Request")
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("mailaroo_session")
		if err != nil {
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		session, err := s.DB.GetWebmailSession(r.Context(), cookie.Value)
		if err != nil || session.ExpiresDatetime.Before(time.Now()) {
			s.logger.Warn("invalid or expired session", "error", err)
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		user, err := s.DB.GetUserByID(r.Context(), session.UserID)
		if err != nil || !user.IsActive {
			s.logger.Warn("user not found or inactive", "user_id", session.UserID, "error", err)
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		ctx := context.WithValue(r.Context(), ctxKeyUser, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) AdminMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := userFromContext(r)
		if user == nil || !user.IsAdmin {
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) validateUserAccessToEmailID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := userFromContext(r)
		emailID, err := uuid.Parse(chi.URLParam(r, "emailID"))
		if err != nil {
			http.Error(w, "Invalid ID", http.StatusBadRequest)
			return
		}
		email, err := s.DB.GetEmailByIDForUser(r.Context(), emailID, user.ID)
		if err != nil {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyEmail, email)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
