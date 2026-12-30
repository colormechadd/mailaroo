# MAILAROO — AI Agent Guide

MAILAROO is an all-in-one, single-binary email platform written in Go (`github.com/colormechadd/mailaroo`, Go 1.27). It combines an inbound/submission SMTP server, a multi-stage ingestion pipeline, an outbound delivery queue with DKIM signing, pluggable blob storage, and a Chi + Templ + HTMX + Alpine.js + Tailwind CSS v4 webmail UI backed by embedded SQLite (`modernc.org/sqlite`) or PostgreSQL 18.

## Quick Reference: Commands & Gotchas

### Build, Generate, Test

```bash
# 1. Regenerate Templ (*_templ.go) and Tailwind CSS (static/css/output.css)
#    REQUIRED after editing any *.templ or static/css/input.css, and on fresh clones.
make generate          # runs: go generate ./...

# 2. Fast unit tests (no Postgres required, runs in <1s)
go test -short ./...

# 3. Full test suite (includes Postgres DB integration tests)
make test              # runs generate + go test ./...

# 4. Vet & build monolith binary
go vet ./...
make build             # runs generate + go build -o mailaroo ./cmd/mailaroo

# 5. Live-reload local dev server (uses .air.toml)
air

# 6. Inject .eml or .mbox files into a local SMTP server for manual testing
go run ./cmd/inject --host localhost --port 2525 path/to/email.eml

# 7. Database migrations (embedded in-process migrator)
make migrate-up        # go run ./cmd/mailaroo migrate up
make migrate-down      # go run ./cmd/mailaroo migrate down
make migrate-status    # go run ./cmd/mailaroo migrate status
```

### Critical Gotchas (Read Before Making Changes)

1. **Generated files are gitignored and required to compile**: `templates/*_templ.go` and `static/css/output.css` are in `.gitignore`, and `static/embed.go` embeds `css/output.css` at compile time. Always run `make generate` after changing `.templ` files or `static/css/input.css`, or if `go test` / `go build` complains about missing `output.css` or undefined template functions.
2. **No Node/npm build step**: Frontend libraries (`htmx`, `htmx-ext-sse`, `alpine`, `trix`, `codemirror`) are vendored in `static/vendor/`. Tailwind CSS v4 runs via the standalone `tailwindcss` binary configured in `static/css/input.css`.
3. **Embedded in-process migrations (Postgres + SQLite)**: `db/migrations/*.sql` (PostgreSQL) and `db/migrations/sqlite/*.sql` (SQLite) are embedded into the binary via `db/migrations/embed.go` and executed by `internal/db/migrate.go` (`MigrateUp` / `MigrateDown` / `MigrationStatus`), automatically selecting the right dialect.
4. **DB tests run on SQLite by default and Postgres when configured**: `go test -short ./...` runs the full `internal/db` and `cmd/mailaroo` suites against temporary SQLite databases with zero external dependencies. Without `-short` (and with `DATABASE_URL` or `MAILAROO_TEST_DATABASE_URL` set to Postgres), `internal/db` also drops/recreates `mailaroo_test` and runs every test against PostgreSQL.
5. **Runtime env vars & defaults**: `MAILAROO_DATABASE_URL` defaults to `sqlite://./data/mailaroo.db` (or set `postgres://...` for PostgreSQL). `MAILAROO_WEB_CSRF_AUTH_KEY` (base64-encoded 32-byte key) is auto-generated and persisted to `MAILAROO_WEB_CSRF_AUTH_KEY_FILE` (`./data/csrf.key`, mode `0600`) when unset on server startup (`web.Server.Routes()` still panics if `Config.Web.CSRFAuthKey` is missing/invalid). DKIM signing and `admin dkim` commands require `MAILAROO_DKIM_ENCRYPTION_KEY` (base64-encoded 32-byte AES-256 key).
6. **Table quoting in SQL**: The users table is named `"user"` (singular, PostgreSQL reserved word) and the email references column is `"references"`. Always double-quote them in SQL.
7. **Priority direction differs by table**: `address_mapping` uses `ORDER BY priority DESC LIMIT 1` (higher number wins); `mailbox_filter_rule` uses `ORDER BY priority ASC` (lower number runs first).

## Scoped Subsystem Guides

When working deeply in these subsystems, read the local `AGENTS.md` first:

- **Web UI, HTMX, Templ, Tailwind, Security**: [internal/web/AGENTS.md](internal/web/AGENTS.md)
- **SMTP & Ingestion Pipeline**: [internal/pipeline/AGENTS.md](internal/pipeline/AGENTS.md)
- **Database, Migrations & SQL**: [internal/db/AGENTS.md](internal/db/AGENTS.md)

## Repository Map

| Path | Responsibility |
| --- | --- |
| `cmd/mailaroo/` | Monolith entrypoint (`main.go`), Cobra CLI (`migrate`, `admin user\|mailbox\|sending-address\|dkim\|initial-config`), graceful shutdown & background workers. |
| `cmd/inject/` | Dev CLI for injecting `.eml` / `.mbox` messages into SMTP (`--from`, `--to`, `--host`, `--port`, `--dry-run`, `--mbox`). |
| `internal/config/` | Viper + Cobra config (`MAILAROO_` env prefix, `.env` loading, flags, `Sanitized()`, YAML bootstrap types). |
| `internal/db/` | `sqlx` PostgreSQL layer split by domain (`web_db.go`, `pipeline_db.go`, `admin_db.go`, `mail_db.go`, `outbound_db.go`, `filter_db.go`, `contact_db.go`, `draft_db.go`, `ratelimit_db.go`, `purge_db.go`). |
| `internal/smtp/` | `emersion/go-smtp` server supporting multi-port plain/STARTTLS/implicit TLS (`:465`, `:4650`), optional SMTP AUTH relay, greylisting, bounce routing, and pipeline stage hooks. |
| `internal/pipeline/` | Multi-stage inbound processing (`connect`, `mail_from`, `rcpt_to`, `data`), step logging (`ingestion` / `ingestion_step`), bounce DSN parsing, and async LLM classification worker pool. |
| `internal/mail/` | MIME parsing, thread resolution, email/attachment persistence with zstd/gzip/none compression, `bluemonday` HTML sanitization, tracking pixel stripping, and image URL rewriting. |
| `internal/outbound/` | Outbound delivery worker (`queue.go`, polls every 10s with exponential backoff), MX/smarthost MTA (`mta.go`), AES-GCM encrypted DKIM keygen & signing (`dkim.go`, `keygen.go`). |
| `internal/storage/` | `Storage` interface with `local`, `s3`, and `gcs` implementations. |
| `internal/filterengine/` | Pure-Go mailbox filter rule evaluator (`Match` / `MatchAll` over `from`, `to`, `subject`, `body`, `has_attachment`). |
| `internal/classifier/` | Optional async AI email categorizer (`openai`, `deepseek`, `gemini`, `claude`, `jev`) producing `models.Category`. |
| `internal/rspamd/` | HTTP/Unix-socket client for rspamd (`/checkv2`, `/learnspam`, `/learnham`); `NewClient("")` returns `nil`. |
| `internal/dns/` | Admin domain verification helpers (MX, recursive SPF authorization, DKIM TXT checks). |
| `internal/proxy/` | HKDF-SHA256 key derivation (from CSRF key) and HMAC-SHA256 signing/verification for `/proxy/image`. |
| `internal/trashpurge/` | Hourly worker purging storage blobs for emails in `DELETED` status older than 30 days. |
| `internal/web/` | Chi router, auth/TOTP/CSRF/security/HTMX middleware, SSE `Hub`, webmail & admin handlers, attachment validation, SSRF-safe image proxy. |
| `pkg/auth/` | Argon2id password hashing (`password.go`) and TOTP + bcrypt backup codes (`totp.go`). |
| `pkg/models/` | Shared domain structs, enums (`EmailDirection`, `EmailStatus`, `Category`), and filter constants. |
| `db/migrations/` | Embedded SQL migrations (`-- migrate:up` / `-- migrate:down`), exposed via `db/migrations/embed.go`. |
| `db/postgres.sql` | Canonical PostgreSQL schema dump (loaded directly by DB tests). |
| `templates/` | Templ UI components (`*.templ`) and view helpers (`helpers.go`, including `buildEmailIframeDoc`). |
| `static/` | Embedded assets (`embed.go` + `AssetURL` cache busting), Tailwind CSS v4 input (`css/input.css`), client JS (`js/app.js`), vendored JS/CSS (`vendor/`). |

## Architecture & Key Data Flows

### Startup & Background Services (`cmd/mailaroo/main.go`)

Running `./mailaroo` with no subcommand loads config, connects to Postgres, runs embedded migrations (`database.MigrateUp`, unless `--skip-migrations`), initializes storage, derives the image proxy key from the CSRF key, wires all services, and runs:

1. **SMTP servers** on `MAILAROO_SMTP_PORTS` (ports `465`/`4650` use implicit TLS).
2. **Outbound queue** polling `outbound_job` every 10 seconds.
3. **Rate-limit cleaner** purging expired rate-limit/greylist/IP-block rows hourly.
4. **Trash purge** deleting storage blobs for 30-day-old `DELETED` emails hourly.
5. **Web server** on `MAILAROO_WEB_PORT` (HTTP or HTTPS when `MAILAROO_WEB_CERT_FILE`/`KEY_FILE` are set).

Graceful shutdown waits for SMTP servers to stop, drains in-flight async pipeline classification jobs via `ingestionPipeline.Close()`, and shuts down the HTTP server before closing the DB.

### Inbound Mail Flow

`internal/smtp` runs buffered pipeline checks during `NewSession` (`StageConnect`), `Mail` (`StageMailFrom`), and `Rcpt` (`StageRcptTo`), then executes `StageData` in `pipeline.Process()` during `Data`. Pre-data step results are persisted together with `StageData` steps so rejections and deliveries have full audit trails in `ingestion` + `ingestion_step`. Emails are persisted initially as `QUARANTINED` in `Deliver` and transitioned to their final status (`INBOX`/`ARCHIVED`/`DELETED`/`QUARANTINED`) in `Finalize` after filter rules run. See [internal/pipeline/AGENTS.md](internal/pipeline/AGENTS.md).

### Outbound Mail Flow

Both webmail compose (`/send`) and authenticated SMTP relay (`MAILAROO_SMTP_AUTH_ENABLED=true`) authorize the sender against `sending_address` and insert a row into `outbound_job`. `outbound.Queue` claims jobs, sets envelope `MAIL FROM` to `bounces+<jobID>@<domain>` for DSN correlation, signs with DKIM when configured, delivers via MX lookup (or `MAILAROO_SMTP_RELAY`), and logs attempts in `outbound_job_attempt` with backoff (`5m`, `30m`, `2h`, `8h`, `24h`).

### Webmail UI & Security Architecture

- **HTMX + Templ**: Handlers call `s.render(...)` / `s.renderAdmin(...)` so HTMX requests return partial HTML + OOB sidebar/title updates while full browser loads (and `HX-History-Restore-Request`) render the complete shell.
- **No-reload navigation**: Post-mutation redirects use `htmxNavigate(w, r, dest)` (`HX-Location` into `#main-content`) so the `/events` SSE connection stays alive.
- **Email isolation**: Inbound HTML is sanitized with `bluemonday` (`internal/mail/mail.go`), external images are rewritten to signed `/proxy/image` URLs (guarded by an SSRF-safe dialer), and email bodies render inside `<iframe sandbox="allow-same-origin" srcdoc=...>` (no `allow-scripts`).
- See [internal/web/AGENTS.md](internal/web/AGENTS.md) for all frontend and security invariants.

## Coding Conventions

### General Go

- Use structured logging via `log/slog` with a service attribute (`slog.With("service", "<name>")`).
- Prefer narrow interfaces at the consumer or in `internal/db/` (`WebDB`, `PipelineDB`, `AdminDB`, `MailDB`, `RateLimitDB`, `PurgeDB`), all satisfied by `*db.DB`.
- Use `uuid.Must(uuid.NewV7())` when generating UUIDs in Go (matches PostgreSQL `DEFAULT uuidv7()`).
- Use `github.com/stretchr/testify` (`assert`, `require`, `mock`) in tests.

### Database

- Singular table names (`email`, `mailbox`, `contact`, `"user"`).
- Present-tense timestamp columns with `_datetime` suffix (`create_datetime`, `update_datetime`, `receive_datetime`, `expires_datetime`, `purged_datetime`).
- UUIDv7 primary keys (`id uuid DEFAULT uuidv7() NOT NULL`).
- See [internal/db/AGENTS.md](internal/db/AGENTS.md) for migration and query conventions.

### Configuration (`internal/config/config.go`)

When adding a new configuration option, update **all** of these places:
1. Field with `mapstructure` tag in `Config` (or nested config struct).
2. Default value in `LoadConfig()` via `viper.SetDefault(...)`.
3. Environment binding in `LoadConfig()` via `viper.BindEnv(...)` (env var uses `MAILAROO_` prefix with `.` replaced by `_`).
4. CLI flag in `BindFlags(fs)` via `fs.<Type>(...)` + `viper.BindPFlag(...)`.
5. Redact in `Config.Sanitized()` if it holds a secret/key/URL with credentials.
6. Document in `sample.env` (and `docker-compose.yaml` if applicable).

## Common Task Checklists

### Adding a Database Table or Column
1. Create `db/migrations/<YYYYMMDDHHMMSS>_<description>.sql` (PostgreSQL) **and** `db/migrations/sqlite/<YYYYMMDDHHMMSS>_<description>.sql` (SQLite) with `-- migrate:up` and `-- migrate:down` (both are automatically embedded via `db/migrations/embed.go`).
2. Update structs in `pkg/models/`.
3. Add methods to the narrowest interface in `internal/db/` and implement on `*db.DB` using portable SQL (`?` + `db.Rebind`, Go-generated `uuid.Must(uuid.NewV7())`, Go-passed UTC timestamps).
4. Update any test mocks implementing that interface (e.g., `internal/pipeline/mocks_test.go`, `internal/web/*_test.go`).

### Adding a Web Feature or Page
1. Add/update route in `internal/web/server.go` inside the appropriate middleware group (`AuthMiddleware`, `validateUserAccessToEmailID`, `AdminMiddleware`).
2. Implement handler using `userFromContext(r)` / `emailFromContext(r)` / `s.getMailboxForUser(...)`, returning `s.render(...)` / `s.renderAdmin(...)` or `htmxNavigate(...)`.
3. Add/update Templ component in `templates/` using Tailwind classes, `static.AssetURL(...)` for assets, and HTMX/Alpine conventions.
4. Run `make generate` to regenerate `*_templ.go` and `static/css/output.css`.
5. Add unit/security/UI tests in `internal/web/`.

### Adding a Pipeline Step
1. Create `internal/pipeline/step_<name>.go` (and `step_<name>_test.go`) implementing `Step`.
2. Register it in `NewPipeline` (`internal/pipeline/pipeline.go`) in the right `Stage` and order.
3. Update `db.PipelineDB` and `internal/pipeline/mocks_test.go` if new DB calls are needed.

### Adding an Admin CLI Command
1. Add Cobra command in `cmd/mailaroo/admin.go` (or a sibling `admin_<topic>.go`) and attach to `adminCmd`.
2. Use `cfg` (loaded by `rootCmd.PersistentPreRun`), `db.Connect(cfg.DatabaseURL)`, and `cmd.Printf` / `cmd.Println` for output so `admin_test.go` can capture it.

## Verification Checklist Before Finishing

Run these before concluding any code change:

```bash
make generate           # required if any *.templ or static/css/input.css changed
go vet ./...
go test -short ./...
go build ./cmd/mailaroo # verify monolith compiles (remove ./mailaroo artifact after or build to /dev/null)
```

If you changed `db/migrations/`, `db/postgres.sql`, or `internal/db/` queries and PostgreSQL is available, also run the DB integration tests:

```bash
go test ./internal/db/...
```
