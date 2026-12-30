# MAILAROO

MAILAROO is an all-in-one, self-hosted email platform built in Go. A single binary combines an inbound and submission SMTP server, a multi-stage validation and filtering pipeline, an outbound DKIM-signing delivery queue, pluggable blob storage, and a real-time webmail and administration UI backed by either embedded SQLite or PostgreSQL.

## Features

- **Single-Binary Monolith**: Runs the SMTP server, inbound ingestion pipeline, outbound delivery queue, background cleanup workers, and webmail/admin UI with embedded assets and documentation.
- **Inbound SMTP & Validation Pipeline**:
  - Multi-port SMTP listener supporting plain SMTP, `STARTTLS`, and implicit TLS (ports `465`/`4650`).
  - Full per-message audit trail across `Connect`, `RCPT TO`, `DATA`, and async post-accept stages.
  - Sender authentication with SPF, DKIM, and DMARC policy enforcement (`none`, `quarantine`, `reject`).
  - Spam and abuse protection via configurable DNSBL/RBL servers, optional `rspamd` scoring with spam/ham training, per-IP connection rate limiting with automatic IP blocking, optional greylisting, and per-mailbox sender blocklists.
  - Per-mailbox filter rules matching on `from`, `to`, `subject`, `body`, and `has_attachment` to archive, delete, mark read, star, or quarantine messages automatically.
  - Automatic stripping of common tracking pixels and optional asynchronous AI email categorization (`openai`, `deepseek`, `gemini`, `claude`, `jev`).
- **Outbound Delivery & SMTP Relay**:
  - Persistent PostgreSQL-backed outbound queue with automatic retries and exponential backoff (`5m`, `30m`, `2h`, `8h`, `24h`).
  - Direct MX delivery or optional smarthost relay, with optional strict outbound `STARTTLS`.
  - Outbound DKIM signing with AES-256-GCM encrypted RSA private keys stored in the database.
  - VERP envelope senders (`bounces+<jobID>@<domain>`) for automatic DSN bounce parsing and delivery attempt tracking.
  - Optional authenticated SMTP relay (`AUTH PLAIN`) with per-user sending address authorization and hourly rate limits.
- **Webmail & Admin Interface**:
  - Fast server-rendered UI with live updates over Server-Sent Events (SSE), conversation threading, structured search (`from:`, `to:`, `subject:`), category filters, bulk actions, drafts, rich-text composing, attachments, contacts, and global/per-contact custom reader CSS.
  - Flexible account model separating users, shared/personal mailboxes, regex address mappings (aliases, plus-addressing, catch-alls), and authorized sending addresses.
  - Defense-in-depth security: Argon2id password hashing, TOTP two-factor authentication with bcrypt backup codes, active session management, password reset via recovery email, `bluemonday` HTML sanitization, sandboxed `<iframe>` rendering (no scripts), and an SSRF-safe HMAC-signed `/proxy/image` endpoint.
  - Built-in web Admin panel for managing users, mailboxes, address mappings, sending addresses, DKIM keys, and live DNS verification (MX, SPF, DKIM).
- **Storage & Retention**:
  - Pluggable blob storage supporting Local Filesystem, Amazon S3 (or MinIO / S3-compatible stores), and Google Cloud Storage.
  - Optional `zstd` or `gzip` compression for stored messages and attachments.
  - Automatic hourly purge of storage blobs for emails kept in Trash for more than 30 days.

## Tech Stack

- **Backend**: Go 1.27 (`chi`, `sqlx`, `cobra`, `viper`, `log/slog`)
- **Database**: Embedded SQLite (pure Go, WAL + FTS5, zero external dependencies) or PostgreSQL 18, with embedded in-process SQL migrations and UUIDv7 primary keys
- **Frontend**: Templ, HTMX (with SSE), Alpine.js, Tailwind CSS v4 (standalone CLI, no Node/npm build step)
- **Email Protocols**: `emersion/go-smtp`, `emersion/go-message`, `emersion/go-msgauth`, `emersion/go-sasl`
- **Security**: Argon2id, TOTP (`pquerna/otp`), `gorilla/csrf`, `bluemonday`

## Getting Started

### Quick Start with Docker Compose

1. Generate a 32-byte base64 CSRF key (and optionally a DKIM encryption key):
   ```bash
   export MAILAROO_WEB_CSRF_AUTH_KEY=$(openssl rand -base64 32)
   ```

2. Start PostgreSQL, run migrations, and launch MAILAROO:
   ```bash
   docker compose up -d
   ```

3. Create an admin user (or copy `mailaroo.example.yaml` into `./data/mailaroo.yaml` and bootstrap from it):
   ```bash
   docker compose exec app ./mailaroo admin user add admin changeme --admin

   # Or bootstrap domains, users, and mailboxes from a YAML file in ./data
   docker compose exec app ./mailaroo admin initial-config /app/data/mailaroo.yaml
   ```

The webmail UI is available at `http://localhost:8080`, and SMTP listens on ports `25`, `465`, and `587`.

### Local Development

#### Prerequisites

- Go 1.27+
- PostgreSQL 18 (or Docker / Docker Compose)
- [`templ`](https://templ.guide/) (template code generation)
- [`tailwindcss`](https://tailwindcss.com/blog/standalone-cli) (standalone Tailwind CSS v4 CLI)
- [`air`](https://github.com/air-verse/air) (optional, for live reload)

#### Setup

1. **Start PostgreSQL**:
   ```bash
   docker compose up -d db
   ```

2. **Create `.env`**:
   Copy `sample.env` to `.env` and set at minimum `MAILAROO_DATABASE_URL` and `MAILAROO_WEB_CSRF_AUTH_KEY` (generated via `openssl rand -base64 32`). See [Configuration](#configuration) for all options.
   ```bash
   cp sample.env .env
   ```

3. **Generate templates and CSS**:
   Generated `*_templ.go` files and `static/css/output.css` are gitignored and required before building or running tests:
   ```bash
   make generate
   ```

4. **Run migrations & start the server**:
   MAILAROO runs embedded database migrations automatically on startup unless `--skip-migrations` is passed. You can also run migrations explicitly with `make migrate-up`, `make migrate-down`, or `make migrate-status`.
   ```bash
   # Live-reload dev server
   air

   # Or build and run the binary
   make run
   ```

5. **Run tests**:
   ```bash
   # Fast unit tests (no PostgreSQL required)
   go test -short ./...

   # Full test suite including PostgreSQL integration tests
   make test
   ```

6. **Inject test emails into local SMTP**:
   Use the bundled `cmd/inject` tool to send `.eml` or `.mbox` files to your local SMTP listener:
   ```bash
   go run ./cmd/inject --host localhost --port 2525 path/to/email.eml
   go run ./cmd/inject --host localhost --port 2525 --mbox path/to/mailbox.mbox
   ```

## CLI Reference

Running `./mailaroo` with no subcommand starts the full server (SMTP, webmail, and background workers). Run `./mailaroo --help` or `./mailaroo admin --help` for full usage details.

### Server & Migrations

```bash
# Start all services (runs migrations automatically)
./mailaroo

# Start without running migrations
./mailaroo --skip-migrations

# Run database migrations only (up, down, status)
./mailaroo migrate
./mailaroo migrate up
./mailaroo migrate down
./mailaroo migrate status
```

### Administrative CLI

**Users**:
```bash
./mailaroo admin user add myuser mypassword
./mailaroo admin user add myadmin mypassword --admin
./mailaroo admin user list
```

**Mailboxes & Regex Address Mappings**:
```bash
./mailaroo admin mailbox add myuser Inbox
./mailaroo admin mailbox list myuser
./mailaroo admin mailbox add-user <MAILBOX_ID> otheruser

# Route matching recipients to a mailbox (PostgreSQL regex; higher priority wins)
./mailaroo admin mailbox add-mapping <MAILBOX_ID> ".*@example\.com" 10
./mailaroo admin mailbox remove-mapping <MAILBOX_ID> <MAPPING_ID>
```

**Sending Addresses**:
```bash
./mailaroo admin sending-address add myuser <MAILBOX_ID> myuser@example.com
./mailaroo admin sending-address list myuser
./mailaroo admin sending-address deactivate <SENDING_ADDRESS_ID>
```

**DKIM Keys** (requires `MAILAROO_DKIM_ENCRYPTION_KEY`):
```bash
./mailaroo admin dkim add example.com
./mailaroo admin dkim list
./mailaroo admin dkim show-dns example.com
./mailaroo admin dkim rotate example.com
```

**Declarative YAML Bootstrap**:
Idempotently create domains (with DKIM keys), users, mailboxes, address mappings, and sending addresses from a YAML file (see `mailaroo.example.yaml`):
```bash
./mailaroo admin initial-config mailaroo.example.yaml
```

## Configuration

MAILAROO can be configured using environment variables (prefixed with `MAILAROO_`), a `.env` file, or CLI flags (CLI flags take highest precedence; run `./mailaroo --help` to view all flags).

### Core & Logging

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_DATABASE_URL` | `--database-url` | `sqlite://./data/mailaroo.db` | Database connection URL. Supports embedded SQLite (`sqlite://./data/mailaroo.db`, `sqlite:///var/lib/mailaroo/mailaroo.db`) or PostgreSQL (`postgres://user:pass@localhost:5432/mailaroo?sslmode=disable`). |
| `MAILAROO_LOG_LEVEL` | `--log-level` | `info` | Log verbosity: `debug`, `info`, `warn`, or `error`. |
| `MAILAROO_LOG_FORMAT` | `--log-format` | `text` | Log output format: `text` or `json`. |
| *(CLI only)* | `--skip-migrations` | `false` | Skip running embedded database migrations automatically on startup. |

### Web Server

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_WEB_PORT` | `--web-port` | `8080` | Port for the webmail and admin HTTP(S) server. |
| `MAILAROO_WEB_CSRF_AUTH_KEY` | `--web-csrf-auth-key` | *(auto-generated)* | Base64-encoded 32-byte key (`openssl rand -base64 32`) used for CSRF protection and deriving the image proxy HMAC key. When unset, auto-generated on first run and persisted to `MAILAROO_WEB_CSRF_AUTH_KEY_FILE`. |
| `MAILAROO_WEB_CSRF_AUTH_KEY_FILE` | `--web-csrf-auth-key-file` | `./data/csrf.key` | File path (created with `0600` permissions) used to store and reload the auto-generated CSRF auth key when `MAILAROO_WEB_CSRF_AUTH_KEY` is unset. |
| `MAILAROO_WEB_TRUST_PROXY` | `--web-trust-proxy` | `false` | Trust `X-Forwarded-For` / `X-Real-IP` headers and enable secure cookies behind a trusted reverse proxy (nginx, Caddy, Traefik). Leave `false` when exposed directly. |
| `MAILAROO_WEB_CERT_FILE` | `--web-cert-file` | *(empty)* | Path to TLS certificate file to serve the web UI directly over HTTPS. |
| `MAILAROO_WEB_CERT_KEY_FILE` | `--web-cert-key-file` | *(empty)* | Path to TLS private key file to serve the web UI directly over HTTPS. |
| `MAILAROO_WEB_SESSION_EXPIRATION_SECONDS` | `--web-session-expiration-seconds` | `2592000` (30 days) | Webmail login session lifetime in seconds. |
| `MAILAROO_WEB_BASE_URL` | `--web-base-url` | *(empty)* | Canonical public base URL for links in emails (e.g. `https://mail.example.com`). Falls back to the request host when unset. |

### SMTP & Outbound Delivery

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_SMTP_DOMAIN` | `--smtp-domain` | `localhost` | Public SMTP hostname advertised in `EHLO`/banners and expected by DNS verification. |
| `MAILAROO_SMTP_PORTS` | `--smtp-ports` | `25` | Comma-separated list of SMTP ports to listen on (e.g. `25,587,465`). Ports `465` and `4650` use implicit TLS; all other ports offer `STARTTLS` when TLS certificates are configured. |
| `MAILAROO_SMTP_TLS_CERT_FILE` | `--smtp-tls-cert-file` | *(empty)* | Path to TLS certificate file for SMTP `STARTTLS` and implicit TLS. |
| `MAILAROO_SMTP_TLS_KEY_FILE` | `--smtp-tls-key-file` | *(empty)* | Path to TLS private key file for SMTP `STARTTLS` and implicit TLS. |
| `MAILAROO_SMTP_RELAY` | `--smtp-relay` | *(empty)* | Optional smarthost relay for outbound mail (e.g. `localhost:1025` for Mailpit in dev). When empty, MAILAROO delivers directly via MX lookup. |
| `MAILAROO_SMTP_READ_TIMEOUT` | `--smtp-read-timeout` | `10s` | Timeout for reading from an SMTP client connection (Go duration). |
| `MAILAROO_SMTP_WRITE_TIMEOUT` | `--smtp-write-timeout` | `10s` | Timeout for writing to an SMTP client connection (Go duration). |
| `MAILAROO_SMTP_MAX_MESSAGE_SIZE` | `--smtp-max-message-size` | `52428800` (50 MiB) | Maximum accepted SMTP message size in bytes. |
| `MAILAROO_SMTP_MAX_RECIPIENTS` | `--smtp-max-recipients` | `50` | Maximum number of recipients accepted per SMTP message. |
| `MAILAROO_SMTP_REQUIRE_TLS` | `--smtp-require-tls` | `false` | Require TLS (`STARTTLS`) for outbound SMTP delivery (fail delivery if `STARTTLS` is unavailable or fails). |
| `MAILAROO_SMTP_AUTH_ENABLED` | `--smtp-auth-enabled` | `false` | Enable SMTP `AUTH` (SASL `PLAIN`) for client MTA relay, authenticating users and verifying authorized sending addresses. |

### DKIM Signing

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_DKIM_ENCRYPTION_KEY` | `--dkim-encryption-key` | *(empty)* | Base64-encoded 32-byte AES-256 key (`openssl rand -base64 32`) used to encrypt stored DKIM private keys. Required for `admin dkim` commands and outbound DKIM signing. |

### Spam Protection

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_SPAM_RBL_SERVERS` | `--spam-rbl-servers` | `zen.spamhaus.org` | Comma-separated list of DNSBL/RBL servers checked against remote sender IPs. |
| `MAILAROO_SPAM_RSPAMD_URL` | `--spam-rspamd-url` | *(empty)* | Optional rspamd endpoint for spam scoring and spam/ham learning. Supports HTTP (`http://localhost:11333`) or Unix domain sockets (`unix:///path/to/rspamd.sock`). |
| `MAILAROO_SPAM_QUARANTINE_THRESHOLD` | `--spam-quarantine-threshold` | `5.0` | Rspamd spam score at or above which inbound messages are quarantined. |

### Rate Limiting & Greylisting

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_RATE_LIMIT_SMTP_CONNECTIONS_PER_MINUTE` | `--rate-limit-smtp-connections-per-minute` | `10` | Maximum inbound SMTP connections per remote IP per minute (`0` disables). |
| `MAILAROO_RATE_LIMIT_SMTP_AUTO_BLOCK_THRESHOLD` | `--rate-limit-smtp-auto-block-threshold` | `30` | Number of rate-limit violations from an IP that triggers an automatic IP block (`0` disables). |
| `MAILAROO_RATE_LIMIT_SMTP_AUTO_BLOCK_DURATION` | `--rate-limit-smtp-auto-block-duration` | `1h` | Duration of an automatic IP block (Go duration). |
| `MAILAROO_RATE_LIMIT_OUTBOUND_PER_USER_HOUR` | `--rate-limit-outbound-per-user-hour` | `100` | Maximum outbound emails a user can send per hour across webmail and SMTP relay (`0` disables). |
| `MAILAROO_RATE_LIMIT_GREYLIST_ENABLED` | `--rate-limit-greylist-enabled` | `false` | Enable greylisting (`451` temporary deferral) for unknown inbound `(IP, sender, recipient)` triplets. |
| `MAILAROO_RATE_LIMIT_GREYLIST_DELAY` | `--rate-limit-greylist-delay` | `1m` | Minimum delay before a greylisted triplet is accepted on retry (Go duration). |

### Storage & Compression

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_STORAGE_TYPE` | `--storage-type` | `local` | Blob storage backend for raw emails and attachments: `local`, `s3`, or `gcs`. |
| `MAILAROO_COMPRESSION` | `--compression` | `none` | Blob compression format: `zstd`, `gzip`, or `none`. |
| `MAILAROO_LOCAL_STORAGE_BASE_PATH` | `--local-storage-base-path` | `./data/emails` | Base directory for local filesystem storage (`MAILAROO_STORAGE_TYPE=local`). |
| `MAILAROO_S3_STORAGE_BUCKET` | `--s3-storage-bucket` | *(empty)* | S3 bucket name (`MAILAROO_STORAGE_TYPE=s3`). Uses standard AWS SDK credential resolution. |
| `MAILAROO_S3_STORAGE_REGION` | `--s3-storage-region` | *(empty)* | AWS region for S3 storage. |
| `MAILAROO_S3_STORAGE_ENDPOINT` | `--s3-storage-endpoint` | *(empty)* | Optional custom S3-compatible endpoint URL (e.g. `http://localhost:9000` for MinIO; enables path-style addressing). |
| `MAILAROO_S3_STORAGE_PREFIX` | `--s3-storage-prefix` | *(empty)* | Optional key prefix within the S3 bucket. |
| `MAILAROO_GCS_STORAGE_BUCKET` | `--gcs-storage-bucket` | *(empty)* | Google Cloud Storage bucket name (`MAILAROO_STORAGE_TYPE=gcs`). Uses Google Application Default Credentials. |
| `MAILAROO_GCS_STORAGE_PREFIX` | `--gcs-storage-prefix` | *(empty)* | Optional object prefix within the GCS bucket. |

### AI Email Classifier (Optional)

| Environment Variable | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `MAILAROO_CLASSIFIER_TYPE` | `--classifier-type` | *(empty)* | Optional AI provider for async inbound email categorization: `openai`, `deepseek`, `gemini`, `claude`, or `jev`. Leave empty to disable. |
| `MAILAROO_CLASSIFIER_API_KEY` | `--classifier-api-key` | *(empty)* | API key for the configured classifier provider. |
| `MAILAROO_CLASSIFIER_MODEL` | `--classifier-model` | *(provider default)* | Model name override. Defaults: `gpt-4o-mini` (`openai`), `deepseek-chat` (`deepseek`), `gemini-2.0-flash` (`gemini`), `claude-sonnet-4-20250514` (`claude`), `jev-latest` (`jev`). |
| `MAILAROO_CLASSIFIER_URL` | `--classifier-url` | *(provider default)* | Custom API base URL override for the classifier provider. |

## Documentation

User and administrator guides are available in the [`docs/`](docs/) directory and are also built into the web application at `/docs`.

## License

This project is licensed under the **AGPLv3**. See [LICENSE.md](LICENSE.md) for the full text.
