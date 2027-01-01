# Web UI, Templ & Static Assets Guide

Applies to `internal/web/`, `templates/`, and `static/`.

## Stack & Assets

- **Router**: `github.com/go-chi/chi/v5` (`internal/web/server.go`).
- **Templates**: `github.com/a-h/templ` in `templates/*.templ`, helpers in `templates/helpers.go`.
- **Interactivity**: HTMX + `htmx-ext-sse` + Alpine.js + Trix (compose) + CodeMirror (custom CSS editors). All vendored in `static/vendor/` — there is no npm build.
- **Styling**: Tailwind CSS v4 (CSS-first config in `static/css/input.css`, scanning `templates/**/*.templ`).
- **Embedding & Cache Busting**: `static/embed.go` embeds `css/output.css`, `img`, `js`, and `vendor`. Always reference static files in templates via `static.AssetURL("/static/...")` so they get a deterministic `?v=<hash>` query string and immutable cache headers.
- **Regeneration**: Run `make generate` after **any** edit to `templates/*.templ` or `static/css/input.css`.

## HTMX Rendering & Navigation Patterns

1. **Full vs. partial rendering (`internal/web/util.go`)**:
   - Always render mail views via `s.render(w, r, user, mailboxes, currentMailboxID, filter, content, title)` and admin views via `s.renderAdmin(...)`.
   - When `HX-Request == "true"` (and `HX-History-Restore-Request != "true"`), `s.render` writes only the fragment plus OOB sidebar/contacts swaps and `<title>`. Full loads and browser history restores render the complete `Dashboard` / `AdminDashboard` layout.
   - `htmxCacheHeaders` sets `Vary: HX-Request` and `Cache-Control: private, no-store` on dynamic routes so partial fragments are never cached as full pages. Do not override this on HTML endpoints.
2. **In-app navigation after mutations**:
   - Use `htmxNavigate(w, r, dest)` instead of `http.Redirect` on authenticated actions. For HTMX requests it sends `HX-Location` targeting `#main-content` (`innerHTML`), preserving the live SSE `/events` connection; non-HTMX requests get an HTTP 303 redirect.
   - Always sanitize user-supplied redirect targets with `safeRedirect(to, fallback)`.
3. **Toasts**:
   - Trigger from Go handlers with response header `HX-Trigger: {"showToast": "Message"}` (or `{"showToast": {"message": "...", "type": "error"}}`).
   - `static/js/app.js` listens for `showToast`, `htmx:responseError`, and `htmx:sendError` and dispatches `mailaroo:toast` to the Alpine toast container in `templates/layout.templ`.
4. **Real-time SSE (`internal/web/pubsub.go`, `static/js/app.js`)**:
   - `/events` streams `new-mail` JSON events (`{"mailbox_id": "..."}`) from `web.Hub`.
   - `static/js/app.js` refreshes only `#badge-<mailboxID>-mail` via `/mailbox/{id}/unread-count`, and either refreshes `#email-list-container` when idle or emits `mailaroo:new-mail-available` if the user is scrolled, selecting items, or typing.
   - Sidebar scroll position (`#sidebar-nav`) is preserved across OOB swaps automatically.
5. **Client JS hydration (`static/js/app.js`)**:
   - `bootAll()` runs on both `DOMContentLoaded` and `htmx:afterSettle`. It initializes:
     - `[data-local-time]` timestamps (`data-format`: `short`, `list`, `detail`, `full`)
     - `textarea[data-css-editor]` CodeMirror CSS editors
     - `trix-editor[data-initial-html]` rich-text compose editors
     - `iframe[data-email-frame]` sandboxed email iframes

## Security & Authorization Invariants

- **CSRF**: `gorilla/csrf` wraps the entire router. `htmxCSRFMiddleware` returns `X-CSRF-Token` on HTMX responses, and `static/js/app.js` keeps `<meta name="csrf-token">` and outgoing `X-CSRF-Token` headers synced. Never exempt mutating routes from CSRF.
- **Security headers & CSP**: `securityHeaders` sets `Content-Security-Policy` (`webContentSecurityPolicy`, with `script-src 'self' 'unsafe-eval'; script-src-attr 'none'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin` (keeps same-origin `Referer` for `gorilla/csrf`), `Permissions-Policy`, `Cross-Origin-Opener-Policy: same-origin`, `Cross-Origin-Embedder-Policy: require-corp`, `Cross-Origin-Resource-Policy: same-origin`, `Origin-Agent-Cluster: ?1`, `X-Permitted-Cross-Domain-Policies: none`, `X-DNS-Prefetch-Control: off`, and `Strict-Transport-Security` when TLS, `WEB_TRUST_PROXY=true`, an `https://` `WEB_BASE_URL`, or `X-Forwarded-Proto: https` is active. `<meta name="htmx-config">` disables `allowEval` and `allowScriptTags`. Never add inline `<script>` tags or `on*=` HTML event handler attributes in templates (use `data-stop-propagation` or Alpine/JS listeners in `static/js/app.js` instead). `/proxy/image` and `/attachment/{id}` override CSP with `default-src 'none'; sandbox`.
- **Auth & ownership checks**:
  - Authenticated routes live inside `r.Use(s.AuthMiddleware)` and read the user via `userFromContext(r)`.
  - Email-specific routes live inside `r.Use(s.validateUserAccessToEmailID)` and read the authorized email via `emailFromContext(r)` (backed by `GetEmailByIDForUser`).
  - Mailbox routes must verify membership via `s.getMailboxForUser(r, mailboxIDStr, user.ID)`.
  - Admin routes live inside `r.Use(s.AdminMiddleware)`.
- **Reverse proxy**: `X-Forwarded-For` / `X-Real-IP` / `X-Forwarded-Host` are only honored when `MAILAROO_WEB_TRUST_PROXY=true`.
- **Rate limiting**: Login, forgot-password, and reset-password endpoints use per-IP `ipRateLimiter` (5 req/min). Call `s.Close()` in tests to stop cleanup goroutines cleanly.
- **Attachments (`internal/web/validate.go`)**: Outbound uploads must go through `validateAttachment`, which blocks dangerous extensions (`.exe`, `.html`, `.svg`, scripts, etc.) and verifies MIME type via content sniffing (`http.DetectContentType`).
- **Image proxy (`internal/web/proxy_handlers.go`, `internal/proxy/sign.go`)**: `/proxy/image` requires a valid HMAC signature derived from `WEB_CSRF_AUTH_KEY` and uses `ssrfSafeDialContext` to block private, loopback, link-local, CGNAT, and multicast IPs after DNS resolution.
- **Email HTML sandboxing (`templates/helpers.go`)**:
  - `buildEmailIframeDoc` renders sanitized email HTML plus user/contact custom CSS inside `<iframe data-email-frame sandbox="allow-same-origin" srcdoc=...>`.
  - **Never add `allow-scripts`** to the email iframe sandbox.
  - Because `allow-scripts` is omitted, `static/js/app.js` observes `doc.body` using `ResizeObserver` from the parent window (do not attach event listeners to nodes inside the sandboxed document).
  - Always sanitize custom CSS with `validateCSS` on save and `safeCSSForStyleTag` before embedding in `<style>`.

## Testing Conventions

- `internal/web/security_test.go` — SSRF IP checks, attachment validation, CSRF, authorization, open-redirect guards.
- `internal/web/ui_stability_test.go` — HTMX cache headers, embedded asset serving & cache-busting, `htmxNavigate`, iframe rendering invariants.
- `internal/web/admin_handlers_test.go` & `server_filter_test.go` — handler behavior with mocked `WebDB` / `AdminDB`.
- Note: `Server.Routes()` requires a valid base64-encoded 32-byte `Config.Web.CSRFAuthKey` (see `TestEmbeddedStaticAssetsServed` for the minimal test setup) and callers should `defer srv.Close()`.
