# SMTP & Ingestion Pipeline Guide

Applies to `internal/pipeline/`, `internal/smtp/`, `internal/filterengine/`, `internal/classifier/`, and `internal/rspamd/`.

## Multi-Stage Architecture

`internal/smtp/server.go` drives `internal/pipeline/pipeline.go` across four SMTP stages:

| Stage | SMTP Hook | Execution Method | Registered Steps (in order) |
| --- | --- | --- | --- |
| `StageConnect` | `Backend.NewSession` | `RunStageBuffered` | `ip_block`, `ip_rate_limit`, `rbl` |
| `StageMailFrom` | `Session.Mail` | `RunStageBuffered` | *(available for sender-stage hooks)* |
| `StageRcptTo` | `Session.Rcpt` | `RunStageBuffered` | `from_address_block` |
| `StageData` | `Session.Data` -> `handleInbound` | `Process` (writes DB) | `validate_sender`, `check_spam`, `from_header_block`, `strip_tracking_pixels`, `deliver`, `parse_dsn`, `apply_filter_rules`, `finalize`, `notify` |
| *(async post-accept)* | Enqueued at end of `Process` | `classifyWorker` pool (4 workers, queue 256) | `classify_email` |

### Key Pipeline Invariants

1. **Buffered pre-data steps**: `StageConnect`, `StageMailFrom`, and `StageRcptTo` run via `RunStageBuffered` (no DB writes yet) so rejected connections/probing don't flood `ingestion`. When `StageData` runs `Process`, `ictx.PreDataSteps` are persisted alongside `StageData` steps into `ingestion_step`.
2. **Quarantine-until-finalized invariant**: `Deliver` (`step_deliver.go`) always calls `p.mail.Persist(...)` with `IsQuarantined: true` (status `QUARANTINED`). Later, `Finalize` (`step_finalize.go`) resolves matched filter actions + `ictx.Quarantined` and atomically updates `is_read`, `is_star`, and final `status` via `SetEmailFields`. This guarantees partially processed emails never leak into a user's inbox if a middle step fails.
3. **Quarantine vs. Delete precedence in `Finalize`**: If `ictx.Quarantined` is true (e.g., from `check_spam`), filter rules cannot promote the message to `INBOX` or `ARCHIVED`; only `FilterActionDelete` overrides quarantine.
4. **Step status semantics**:
   - `StatusPass`, `StatusNeutral`, `StatusQuarantined`, `StatusSkipped`, `StatusNone`: pipeline continues.
   - `StatusFail`: stops immediately, marks ingestion `rejected`, returns `*RejectError` (defaults to SMTP `550`, or step's custom `RejectError.Code`).
   - `StatusError`: stops immediately, marks ingestion `failed` (in `Process`) or returns SMTP `451` temporary failure (in `RunStageBuffered` / `handleInbound`).
5. **Lazy MIME parsing**: Use `ictx.GetParsedMessage()` whenever a step needs parsed `From`, `To`, `Subject`, `Body` (plain text or stripped HTML), or `HasAttachment`. It parses `ictx.RawMessage` once and caches the result on `ictx`.
6. **Async classification lifecycle**: If `classifier != nil`, `Process` enqueues a `classifyJob` after marking ingestion `accepted`. Always call `p.Close(ctx)` on shutdown to stop accepting new jobs and drain in-flight workers before closing the database.

## Special SMTP Flows (`internal/smtp/server.go`)

- **Authenticated SMTP relay**: When `MAILAROO_SMTP_AUTH_ENABLED=true`, `Session.Auth` supports SASL `PLAIN` against `GetUserByUsername` + Argon2id, `Mail` checks `IsAuthorizedSendingAddress`, and `Data` calls `handleOutbound` (rate-limited per user/hour) to insert an `outbound_job` instead of running the inbound pipeline.
- **Bounce DSN routing**: `Rcpt` recognizes `bounces+<jobID>@<domain>` via `pipeline.ExtractBounceJobID` + `LookupBounceJob` (verifying recipient domain matches the outbound job's sender domain). `handleInbound` routes these to `pipeline.ProcessBounce`, which updates the outbound job to `FAILED` and records a `BOUNCED` attempt without delivering to a user mailbox.
- **Greylisting**: Checked in `Rcpt` (skipped for loopback IPs) when `MAILAROO_RATE_LIMIT_GREYLIST_ENABLED=true`, returning SMTP `451 4.7.1` before running `StageRcptTo` hooks.
- **Implicit TLS**: Ports `:465` and `:4650` use `ListenAndServeTLS()`; all other ports listen plain and advertise `STARTTLS` when TLS cert/key are configured.

## Adding or Modifying a Step

1. Implement `Step`:
   ```go
   func MyStep(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error)
   ```
   Return a JSON-serializable `details` value (e.g., `map[string]any{...}`) for UI visibility in `/email/{id}/pipeline`.
2. Register in `NewPipeline` (`internal/pipeline/pipeline.go`) in the correct `Stage` and position relative to `Deliver` / `Finalize` / `Notify`.
3. If the step requires new DB queries, add them to `db.PipelineDB` (`internal/db/pipeline_db.go`) and update `MockDB` in `internal/pipeline/mocks_test.go`.
4. Add unit tests in `step_<name>_test.go` using `MockDB`, `MockStorage`, and `MockBroadcaster` from `mocks_test.go`.
