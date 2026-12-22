---
title: Validation Pipeline
slug: user/validation-pipeline
section: Using Mailaroo
order: 50
summary: Understand how MAILAROO inspects, authenticates, filters, and delivers every inbound and outbound email.
keywords:
  - pipeline
  - spf
  - dkim
  - dmarc
  - rbl
  - rspamd
  - quarantine
  - bounce
  - dsn
  - tracking pixels
  - outbound
---

When viewing any email in MAILAROO, open the **Validation Pipeline** view to inspect every check that ran when the message arrived (or every delivery attempt for an outbound email).

## Inbound Pipeline Stages

MAILAROO evaluates inbound SMTP mail across four stages, recording every step for full auditability:

| Stage | Steps (in order) | Purpose |
| --- | --- | --- |
| **Connect** | `ip_block`, `ip_rate_limit`, `rbl` | Blocks banned IPs, enforces per-IP connection rate limits, and checks DNS real-time blackhole lists (e.g., Spamhaus). |
| **RCPT TO** | *(greylisting)*, `from_address_block` | Optionally defers unknown sender triplets (SMTP `451`) and rejects mailbox-blocked envelope senders. |
| **DATA** | `validate_sender`, `check_spam`, `from_header_block`, `strip_tracking_pixels`, `deliver`, `parse_dsn`, `apply_filter_rules`, `finalize`, `notify` | Authenticates the sender, scores spam, strips tracking pixels, persists the email, runs filters, and pushes live notifications. |
| **Post-Accept (Async)** | `classify_email` | Optionally assigns an AI category using the configured LLM provider. |

### Step Status Meanings

- **Pass** — The check succeeded cleanly.
- **Neutral / None** — No policy was published (for example, a domain without a DMARC record) or the result was inconclusive.
- **Skipped** — The step did not apply (for example, `check_spam` when `MAILAROO_SPAM_RSPAMD_URL` is not configured).
- **Quarantined** — The check flagged the message for quarantine (for example, spam score at or above `MAILAROO_SPAM_QUARANTINE_THRESHOLD`, or failed DMARC with `p=quarantine`).
- **Fail** — The check rejected the message at SMTP time (typically SMTP `550`).

### Sender Authentication (`validate_sender`)

MAILAROO verifies three standard email authentication protocols:

1. **SPF** — Confirms the sending IP address is authorized by the envelope sender domain's SPF DNS record.
2. **DKIM** — Verifies the cryptographic signature(s) in the `DKIM-Signature` header against the sender's DNS public key.
3. **DMARC** — Checks alignment between SPF/DKIM and the `From:` header domain and enforces the published DMARC policy (`none`, `quarantine`, or `reject`).

### Quarantine-Until-Finalized Safety

During `deliver`, emails are initially persisted in `QUARANTINED` status. Only after `apply_filter_rules` completes does `finalize` atomically transition the email to its final status (`INBOX`, `ARCHIVED`, `DELETED`, or `QUARANTINED`). This guarantees partially processed messages never appear in your inbox if a step fails.

## Outbound Delivery & Bounces

For emails in your **Sent** folder, the pipeline view shows the outbound delivery queue status and attempt history:

- Outbound jobs retry automatically with exponential backoff (`5m`, `30m`, `2h`, `8h`, `24h`) on temporary failures.
- Each job uses a unique VERP envelope sender (`bounces+<jobID>@<domain>`) so asynchronous Delivery Status Notifications (bounces) are automatically matched back to the original sent email and recorded as a `BOUNCED` attempt.
