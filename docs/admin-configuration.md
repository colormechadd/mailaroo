---
title: Server Configuration & CLI
slug: admin/configuration
section: Administration
order: 60
summary: Reference for environment variables, SMTP ports and relay, storage backends, spam protection, LLM classification, and YAML bootstrapping.
keywords:
  - configuration
  - env
  - environment variables
  - smtp
  - ports
  - tls
  - storage
  - s3
  - gcs
  - rspamd
  - greylisting
  - rate limit
  - classifier
  - llm
  - bootstrap
  - yaml
  - cli
---

MAILAROO is configured via environment variables (prefixed with `MAILAROO_`), a `.env` file, or CLI flags. All services run inside the single `mailaroo` binary.

## Required Environment Variables

| Variable | Description |
| --- | --- |
| `MAILAROO_DATABASE_URL` | Database connection URL (`sqlite://./data/mailaroo.db` by default, or `postgres://...` for PostgreSQL). |
| `MAILAROO_WEB_CSRF_AUTH_KEY` | Base64-encoded 32-byte random key (`openssl rand -base64 32`). Used for CSRF protection and deriving the image proxy HMAC key. Auto-generated and saved to `MAILAROO_WEB_CSRF_AUTH_KEY_FILE` (`./data/csrf.key`) when unset. |
| `MAILAROO_DKIM_ENCRYPTION_KEY` | Base64-encoded 32-byte AES-256 key required for DKIM key generation, storage, and outbound signing. |

## Web Server & Reverse Proxy

| Variable | Default | Description |
| --- | --- | --- |
| `MAILAROO_WEB_PORT` | `8080` | Port for the webmail and admin HTTP(S) server. |
| `MAILAROO_WEB_BASE_URL` | *(empty)* | Canonical public URL (e.g., `https://mail.example.com`) used in password reset emails. |
| `MAILAROO_WEB_TRUST_PROXY` | `false` | Set `true` **only** behind a trusted reverse proxy (nginx, Caddy, Traefik) so `X-Forwarded-For`, `X-Real-IP`, `X-Forwarded-Host`, and secure cookies are handled properly. |
| `MAILAROO_WEB_CERT_FILE` / `MAILAROO_WEB_CERT_KEY_FILE` | *(empty)* | Optional TLS cert/key for direct HTTPS without a reverse proxy. |
| `MAILAROO_WEB_SESSION_EXPIRATION_SECONDS` | `2592000` (30d) | Webmail login session lifetime in seconds. |

## SMTP Server & Outbound Relay

| Variable | Default | Description |
| --- | --- | --- |
| `MAILAROO_SMTP_DOMAIN` | `localhost` | Public SMTP hostname advertised in `EHLO`/banners and expected by DNS verification. |
| `MAILAROO_SMTP_PORTS` | `25` | Comma-separated listening ports (e.g., `25,587,465`). Ports `465` and `4650` use **implicit TLS**; all other ports advertise `STARTTLS` when TLS certs are configured. |
| `MAILAROO_SMTP_TLS_CERT_FILE` / `MAILAROO_SMTP_TLS_KEY_FILE` | *(empty)* | TLS certificate and private key for STARTTLS and implicit TLS. |
| `MAILAROO_SMTP_AUTH_ENABLED` | `false` | Enable SASL `PLAIN` authentication so external clients/apps can send outbound mail using authorized [Sending Addresses](/docs/admin/sending-addresses). |
| `MAILAROO_SMTP_RELAY` | *(empty)* | Optional outbound smarthost (e.g., `localhost:1025` for Mailpit in dev). When empty, MAILAROO delivers directly via MX lookup. |
| `MAILAROO_SMTP_MAX_MESSAGE_SIZE` | `26214400` (25MB) | Maximum accepted message size in bytes. |

## Spam, Rate Limiting & Greylisting

| Variable | Default | Description |
| --- | --- | --- |
| `MAILAROO_SPAM_RBL_SERVERS` | `zen.spamhaus.org` | Comma-separated DNSBL zones checked on SMTP connect. |
| `MAILAROO_SPAM_RSPAMD_URL` | *(empty)* | Optional rspamd HTTP URL or Unix socket path for spam scoring and spam/ham learning. |
| `MAILAROO_SPAM_QUARANTINE_THRESHOLD` | `5.0` | Rspamd score at or above which messages are placed in **Quarantined**. |
| `MAILAROO_RATE_LIMIT_SMTP_CONNECTIONS_PER_MINUTE` | *(configured)* | Per-IP inbound SMTP connection limit. |
| `MAILAROO_RATE_LIMIT_GREYLIST_ENABLED` | `false` | When enabled, temporarily defers (`451`) unknown remote sender triplets for `MAILAROO_RATE_LIMIT_GREYLIST_DELAY`. |
| `MAILAROO_RATE_LIMIT_OUTBOUND_PER_USER_HOUR` | *(configured)* | Per-user hourly outbound email rate limit. |

## Storage & Compression

MAILAROO stores raw email blobs and attachments outside PostgreSQL using a pluggable storage backend:

- **Local filesystem** (`MAILAROO_STORAGE_TYPE=local`): Set `MAILAROO_LOCAL_STORAGE_BASE_PATH` (default `./data/emails`).
- **Amazon S3 / MinIO** (`MAILAROO_STORAGE_TYPE=s3`): Set `MAILAROO_S3_STORAGE_BUCKET`, `MAILAROO_S3_STORAGE_REGION`, optional `MAILAROO_S3_STORAGE_PREFIX` and `MAILAROO_S3_STORAGE_ENDPOINT`.
- **Google Cloud Storage** (`MAILAROO_STORAGE_TYPE=gcs`): Set `MAILAROO_GCS_STORAGE_BUCKET` and optional `MAILAROO_GCS_STORAGE_PREFIX`.
- **Compression** (`MAILAROO_COMPRESSION`): `zstd` (recommended), `gzip`, or `none`.

> [!NOTE]
> An automatic hourly background worker permanently deletes emails (and their stored blobs) that have remained in **Trash** (`DELETED`) for more than 30 days.

## AI Email Classification (Optional)

Set `MAILAROO_CLASSIFIER_TYPE` to `openai`, `deepseek`, `gemini`, `claude`, or `jev` along with `MAILAROO_CLASSIFIER_API_KEY` (and optional `MAILAROO_CLASSIFIER_MODEL` / `MAILAROO_CLASSIFIER_URL`) to asynchronously classify inbound emails into categories after delivery.

## Bootstrapping from YAML

For automated deployments or fresh instances, you can declare domains, users, mailboxes, address mappings, and sending addresses in a YAML file (see `mailaroo.example.yaml`) and apply it idempotently:

```bash
./mailaroo admin initial-config mailaroo.example.yaml
```
