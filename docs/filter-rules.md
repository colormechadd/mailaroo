---
title: Filter Rules & Blocked Senders
slug: user/filter-rules
section: Using Mailaroo
order: 30
summary: Automatically organize incoming emails with mailbox filter rules and block unwanted senders.
keywords:
  - filters
  - rules
  - priority
  - block
  - blocked senders
  - regex
  - archive
  - quarantine
  - configure mailbox
---

Click the **gear icon** next to any mailbox in the webmail sidebar to open **Configure Mailbox**, where you can view mailbox members, sending addresses, **Filter Rules**, and **Blocked Senders**.

## Filter Rules

Filter rules run automatically during the `apply_filter_rules` step of the inbound [Validation Pipeline](/docs/user/validation-pipeline) right after an email is stored and before it is finalized into your inbox.

### Evaluation Order & Priority

> [!IMPORTANT]
> Filter rules run in **ascending priority order** — **lower numbers execute first** (for example, priority `1` runs before priority `10`). This is the opposite of [Address Mappings](/docs/admin/address-mappings#priority), where higher numbers win.

- Drag and drop or reorder rules in the Filter Rules list to adjust priority.
- Enable **Stop processing** on a rule if matching it should prevent lower-priority rules from running on the same email.
- Toggle a rule active/inactive without deleting it.

### Matching Conditions

Each rule has one or more conditions and a match mode:

- **Match ALL** (`AND`) — Every condition must match.
- **Match ANY** (`OR`) — At least one condition must match.

Supported condition fields:

| Field | What is checked |
| --- | --- |
| `from` | Parsed `From` header / sender address |
| `to` | Recipient address |
| `subject` | Email subject line |
| `body` | Plain-text body (or stripped HTML text) |
| `has_attachment` | Whether the email includes file attachments |

Supported operators:

| Operator | Behavior |
| --- | --- |
| `contains` | Case-insensitive substring match |
| `not_contains` | Matches when substring is absent |
| `is` | Exact case-insensitive match |
| `is_not` | Matches when value differs |
| `matches_regex` | Regular expression match |

### Available Actions

When a rule matches, MAILAROO applies its configured action during `finalize`:

- **Archive** — Moves the message directly to Archive (skips Inbox).
- **Delete** — Moves the message directly to Trash.
- **Mark Read** — Marks the message as read automatically.
- **Star** — Adds a star to the message.
- **Quarantine** — Sends the message to the Quarantined folder.

> [!WARNING]
> If the spam scanner (`rspamd`) or sender validation already flagged an email as **Quarantined**, filter rules **cannot** promote it back to `Inbox` or `Archive`. Only a **Delete** filter action overrides quarantine.

## Blocked Senders

The **Blocked Senders** section lets you reject mail from specific addresses for that mailbox.

- Block rules are checked both during `RCPT TO` (against the SMTP envelope `MAIL FROM`) and during `DATA` (against the message `From:` header).
- Blocked messages are rejected before reaching your inbox and recorded in the ingestion audit log.
- You can add an address manually in **Configure Mailbox**, or click **Block** / **Delete & Block** directly on any email or contact.
- Click **Unblock** at any time to immediately allow mail from that sender again.
