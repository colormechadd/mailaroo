# Database & Migrations Guide

Applies to `internal/db/`, `db/migrations/`, and `db/postgres.sql`.

## Schema & Migration Rules

1. **Dual-Dialect Support (SQLite + PostgreSQL 18) + Embedded Migrations + `sqlx`**:
   - PostgreSQL migrations live in `db/migrations/<YYYYMMDDHHMMSS>_<name>.sql`; SQLite migrations live in `db/migrations/sqlite/<YYYYMMDDHHMMSS>_<name>.sql`. Both use `-- migrate:up` and `-- migrate:down` blocks (optional `transaction:false` supported on either directive).
   - They are embedded into the binary via `db/migrations/embed.go` and executed by `internal/db/migrate.go` (`MigrateUp`, `MigrateDown`, `MigrationStatus`), automatically selecting the right dialect and tracking applied versions in `schema_migrations`.
   - `db.Connect` auto-detects SQLite (`sqlite://...`, `file:...`, `:memory:`) vs PostgreSQL (`postgres://...`). SQLite connections enable `WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`, `_txlock=immediate`, `_time_format=sqlite`, `_timezone=UTC`, and `SetMaxOpenConns(1)` to serialize in-process writes cleanly without `SQLITE_BUSY`.
2. **Test Database Setup**:
   - `internal/db/test_helper_test.go` provides `forEachTestDB`, which always runs every test against a temporary SQLite database (even in `-short` mode) and also runs against PostgreSQL (`mailaroo_test`) when `!testing.Short()` and a Postgres URL is configured.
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
- **Portability conventions**: Always use `?` placeholders with `db.Rebind(...)` / `tx.Rebind(...)`, generate UUIDv7 IDs in Go (`uuid.Must(uuid.NewV7())`) on `INSERT`, pass `time.Now().UTC()` from Go instead of `NOW()` / `INTERVAL` / `date_trunc`, and use `sqlx.In` instead of `pq.Array`.
- **Regex matching**: `address_mapping` (`mail_db.go`) and `mailbox_block_rule` (`pipeline_db.go`) evaluate patterns with `$1 ~* pattern` on PostgreSQL and Go `regexp.Compile("(?i)" + pattern)` on SQLite. Validate user-provided patterns with `db.ValidateAddressPattern(ctx, pattern)`.
- **Priority ordering**:
  - `address_mapping`: `ORDER BY priority DESC LIMIT 1` (higher number = higher precedence).
  - `mailbox_filter_rule`: `ORDER BY priority ASC` (lower number = evaluated first).
- **Full-text search**: `SearchEmails` (`web_db.go`) uses `email.search_vector @@ plainto_tsquery('english', ?)` (GIN-indexed `tsvector`) on PostgreSQL and an external-content FTS5 virtual table (`email_fts` with `porter unicode61` tokenizer, kept in sync by triggers) on SQLite, both with `(receive_datetime, id)` keyset cursor pagination.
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
