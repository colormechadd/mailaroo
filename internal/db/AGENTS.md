# Database & Migrations Guide

Applies to `internal/db/`, `db/migrations/`, and `db/postgres.sql`.

## Schema & Migration Rules

1. **PostgreSQL 18 + Embedded In-Process Migrations + `sqlx`**:
   - Migrations live in `db/migrations/<YYYYMMDDHHMMSS>_<name>.sql` with `-- migrate:up` and `-- migrate:down` blocks (optional `transaction:false` supported on either directive).
   - They are embedded into the binary via `db/migrations/embed.go` and executed by `internal/db/migrate.go` (`MigrateUp`, `MigrateDown`, `MigrationStatus`), tracking applied versions in `schema_migrations` (compatible with existing `dbmate`-migrated databases).
2. **Test Database Setup**:
   - `internal/db/test_helper_test.go` creates `mailaroo_test` and runs `db.MigrateUp` directly using the embedded migrations.
3. **Naming Conventions**:
   - **Singular table names**: `user`, `mailbox`, `email`, `thread`, `contact`, `draft`, `ingestion`, `ingestion_step`, `outbound_job`, etc.
   - **Present-tense `_datetime` timestamps**: `create_datetime`, `update_datetime`, `receive_datetime`, `read_datetime`, `star_datetime`, `expires_datetime`, `delivery_datetime`, `attempt_datetime`, `next_attempt_datetime`, `purged_datetime`. Use `timestamp with time zone`.
   - **UUIDv7 primary keys**: `id uuid DEFAULT uuidv7() NOT NULL` (PostgreSQL 18 built-in `uuidv7()`). In Go, pre-generate IDs with `uuid.Must(uuid.NewV7())`.
4. **Reserved identifier quoting**:
   - Always quote `"user"` (table) and `"references"` (column on `email` and `draft`) in SQL statements.

## Narrow Interface Design

`*db.DB` embeds `*sqlx.DB` and satisfies domain-specific interfaces defined across `internal/db/`:

| File | Interface(s) | Primary Consumers |
| --- | --- | --- |
| `web_db.go` | `WebDB` (composes `UserAuthStore`, `MailboxStore`, `EmailStore`, `SendingAddressStore`, `OutboundStore`, `DraftStore`, `ContactStore`, `FilterStore`) | `internal/web` |
| `pipeline_db.go` | `PipelineDB` | `internal/pipeline` |
| `admin_db.go` | `AdminDB` | `internal/web` (admin), `cmd/mailaroo` |
| `mail_db.go` | `MailDB` | `internal/smtp` |
| `ratelimit_db.go` | `RateLimitDB` | `internal/smtp`, `internal/web`, `cmd/mailaroo` |
| `purge_db.go` | `PurgeDB` | `internal/trashpurge` |
| `outbound_db.go` | *(methods satisfy `outbound.QueueDB`, `smtp.SMTPOutboundDB`, `db.OutboundStore`)* | `internal/outbound`, `internal/smtp`, `internal/web` |
| `contact_db.go`, `draft_db.go`, `filter_db.go` | *(implement `ContactStore`, `DraftStore`, `FilterStore`, `PipelineDB`)* | `internal/web`, `internal/pipeline` |

When adding a query, add its method to the narrowest sub-interface and update any test mocks that implement that interface.

## Query Patterns & Subtle Details

- **Transactions**: Use `db.WithTx(ctx, func(tx *sqlx.Tx) error { ... })` (`internal/db/db.go`) for multi-statement writes; it handles rollback on error/panic and commit on success.
- **Regex matching in Postgres**: Both `address_mapping` (`mail_db.go`) and `mailbox_block_rule` (`pipeline_db.go`) evaluate patterns in PostgreSQL using `$1 ~* address_pattern` (POSIX case-insensitive regex, not Go RE2). Validate user-provided patterns against PostgreSQL (`SELECT '' ~* $1`) before saving.
- **Priority ordering**:
  - `address_mapping`: `ORDER BY priority DESC LIMIT 1` (higher number = higher precedence).
  - `mailbox_filter_rule`: `ORDER BY priority ASC` (lower number = evaluated first).
- **Full-text search**: `email.search_vector` is a `GENERATED ALWAYS AS (...) STORED` `tsvector` column indexed with GIN (`idx_email_search_vector`), queried via `SearchEmails` (`web_db.go`) using keyset cursor pagination (`(receive_datetime, id)`).
- **Ownership scoping**: Webmail queries that fetch or mutate user data (`GetEmailByIDForUser`, `GetAttachmentByIDForUser`, `MarkEmailRead`, `UpdateEmailStatus`, `GetDraftByIDForUser`, etc.) enforce `mailbox_user` membership directly in SQL. Preserve this pattern on all new user-facing queries.

## Running DB Integration Tests

```bash
# Skips DB integration tests (safe without Postgres)
go test -short ./internal/db/...

# Runs full DB integration tests (requires running Postgres)
# WARNING: drops and recreates the `mailaroo_test` database!
MAILAROO_TEST_DATABASE_URL="postgres://mailaroo:mailaroo_pass@localhost:5432/mailaroo_test?sslmode=disable" \
  go test -v ./internal/db/...
```
