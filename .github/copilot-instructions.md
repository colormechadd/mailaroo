# GitHub Copilot Instructions — MAILAROO

Follow [AGENTS.md](../AGENTS.md) as the primary guide for architecture, conventions, build/test commands, and checklists.

Key subsystem guides:
- Web UI, HTMX, Templ, Tailwind, Security: [internal/web/AGENTS.md](../internal/web/AGENTS.md)
- SMTP & Ingestion Pipeline: [internal/pipeline/AGENTS.md](../internal/pipeline/AGENTS.md)
- Database, Migrations & SQL: [internal/db/AGENTS.md](../internal/db/AGENTS.md)

Quick reminders:
- Run `make generate` after editing `*.templ` or `static/css/input.css` (`*_templ.go` and `static/css/output.css` are gitignored and embedded via `static/embed.go`).
- Run `go test -short ./...` and `go vet ./...` to verify changes.
- Keep `db/postgres.sql` in sync with any new migration in `db/migrations/`.
- Singular table names, present-tense `_datetime` timestamps, UUIDv7 primary keys, and always double-quote `"user"` in SQL.
