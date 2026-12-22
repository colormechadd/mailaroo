---
title: Welcome to MAILAROO
slug: overview
section: Getting Started
order: 1
summary: Overview of MAILAROO concepts — users, mailboxes, address mappings, sending addresses, domains, and the inbound validation pipeline.
keywords:
  - getting started
  - overview
  - architecture
  - concepts
  - help
---

MAILAROO is an all-in-one, self-hosted email platform that combines an SMTP server, a multi-stage inbound validation and filtering pipeline, an outbound DKIM-signing delivery queue, and a fast webmail interface in a single binary.

## Core Concepts

Understanding how MAILAROO models email accounts makes both day-to-day usage and administration straightforward:

| Concept | What it represents | Where to manage |
| --- | --- | --- |
| **User** | A login account with a username, password, optional 2FA (TOTP), and recovery email. | [Admin: Users](/docs/admin/users) |
| **Mailbox** | A folder of emails (Mail, Starred, Archive, Sent, Drafts, Trash, Quarantined) with its own contacts and filter rules. Multiple users can share a mailbox. | [Admin: Mailboxes](/docs/admin/mailboxes) |
| **Address Mapping** | A PostgreSQL regex rule that routes incoming SMTP recipients (`RCPT TO`) to a specific mailbox based on priority. | [Admin: Address Mappings](/docs/admin/address-mappings) |
| **Sending Address** | An authorized `From` address tied to a specific user and mailbox for outbound email (both webmail and SMTP AUTH). | [Admin: Sending Addresses](/docs/admin/sending-addresses) |
| **Domain & DKIM** | A domain configured with an encrypted RSA DKIM signing key and verified MX, SPF, and DKIM DNS records. | [Admin: Domains & DNS](/docs/admin/domains-dns) |

> [!TIP]
> Notice the separation between **receiving** (Address Mappings on a mailbox) and **sending** (Sending Addresses granted to a user). This makes catch-all addresses, plus-addressing (`alice+shop@example.com`), and shared team mailboxes (`support@example.com`) effortless to configure.

## Quick Links

### For Webmail Users
- [Reading Mail & Searching](/docs/user/mail-and-search) — Navigate folders, filter by category, use `from:`, `to:`, and `subject:` search queries, and run bulk actions.
- [Composing & Contacts](/docs/user/compose-and-contacts) — Send rich-text emails, manage drafts and attachments, save contacts, and apply per-contact custom CSS.
- [Filter Rules & Blocked Senders](/docs/user/filter-rules) — Automatically archive, star, mark read, quarantine, or delete incoming mail.
- [Account, 2FA & Security](/docs/user/account-and-security) — Update your password, set a recovery email, enable TOTP 2FA, manage sessions, and customize reader CSS.
- [Validation Pipeline](/docs/user/validation-pipeline) — Inspect SPF, DKIM, DMARC, RBL, rspamd, and filter decisions on every received message.

### For Administrators
- [Managing Users](/docs/admin/users) — Create accounts, link mailboxes, toggle active/admin status, and configure recovery emails.
- [Managing Mailboxes](/docs/admin/mailboxes) — Create personal or shared mailboxes and assign users.
- [Address Mappings & Regex Routing](/docs/admin/address-mappings) — Configure regex patterns, plus-addressing, aliases, catch-alls, and priority ordering.
- [Sending Addresses](/docs/admin/sending-addresses) — Authorize users to send from specific addresses via webmail or SMTP relay.
- [Domains, DKIM & DNS Setup](/docs/admin/domains-dns) — Generate DKIM keys, set up MX/SPF/DKIM records, run live DNS verification, and rotate keys.
- [Server Configuration & CLI](/docs/admin/configuration) — Environment variables, storage backends, spam controls, LLM categorization, and YAML bootstrapping.
