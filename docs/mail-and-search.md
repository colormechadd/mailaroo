---
title: Reading Mail & Searching
slug: user/mail-and-search
section: Using Mailaroo
order: 10
summary: Navigate mailboxes, folders, conversation threads, categories, search syntax, bulk actions, and privacy protections.
keywords:
  - inbox
  - search
  - folders
  - threads
  - categories
  - quarantine
  - trash
  - archive
  - image proxy
  - tracking pixels
---

MAILAROO organizes your email by **mailbox**, with real-time updates streamed over Server-Sent Events (SSE) so unread badges and new messages appear without reloading the page.

## Mailbox Views

Each mailbox you have access to appears in the left sidebar with these views:

- **Mail** — Active incoming messages (`INBOX`). The purple badge shows your unread count.
- **Starred** — Messages you have starred for quick reference.
- **Archive** — Messages moved out of your inbox while remaining searchable.
- **Sent** — Outbound emails sent from addresses linked to this mailbox.
- **Drafts** — Unsent drafts saved automatically or manually from the composer.
- **Trash** — Deleted emails. Emails left in Trash are automatically permanently deleted after **30 days**, or you can permanently delete selected messages or click **Empty Trash** at any time.
- **Quarantined** — Messages flagged as suspicious or spam by the [Validation Pipeline](/docs/user/validation-pipeline) or a quarantine filter rule.

> [!NOTE]
> Inside **Quarantined**, you can review a message safely and click **Release** to move it back into your inbox (and optionally mark it as ham to train rspamd).

## Searching Email

Use the search bar at the top of any mailbox to search messages in that mailbox. MAILAROO supports structured field prefixes combined with free-text search:

| Query example | Matches |
| --- | --- |
| `invoice` | Messages containing "invoice" in subject or body text |
| `from:billing@acme.com` | Messages from a matching sender address |
| `to:alice+shop@example.com` | Messages addressed to a matching recipient |
| `subject:receipt` | Messages whose subject matches "receipt" |
| `from:github.com subject:PR review` | Combines sender, subject, and body terms together |

Prefixes are case-insensitive (`from:`, `to:`, `subject:`) and can be mixed freely with plain keywords.

## Categories

If your administrator has enabled the optional LLM email classifier, incoming emails are tagged asynchronously with one of these categories:

- **Needs Response** — Messages likely requiring a reply
- **Personal** — Direct personal correspondence
- **Transactional** — Receipts, order confirmations, shipping updates, password resets
- **Notification** — Automated alerts and status updates
- **Newsletter** — Subscriptions and digests
- **Marketing** — Promotional campaigns
- **Spam** — Unsolicited bulk messages

Click any category pill above the email list to filter by that category; click it again to clear the filter. You can also change an email's category manually while reading it.

## Bulk Actions

Use the checkboxes on the left of the email list (or **Select All**) to perform bulk actions across multiple messages at once:

- Mark as read / unread
- Star / unstar
- Archive
- Delete (move to Trash, or permanently delete when viewing Trash)

## Reading Privacy & Security

MAILAROO protects you automatically when viewing HTML emails:

- **Sandboxed rendering**: Email HTML is sanitized with `bluemonday` and rendered inside a sandboxed `<iframe>` with scripts disabled.
- **Tracking pixel stripping**: Common 1x1 hidden tracking images are stripped during ingestion before delivery.
- **Signed image proxy**: External remote images are rewritten through MAILAROO's HMAC-signed `/proxy/image` endpoint so your browser's IP address is not leaked directly to remote senders, while blocking SSRF access to private networks.
- **One-click unsubscribe & sender blocking**: Emails with `List-Unsubscribe` headers offer an unsubscribe action, and you can block or delete-and-block unwanted senders directly from the message toolbar.
