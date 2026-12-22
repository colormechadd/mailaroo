---
title: Address Mappings & Routing
slug: admin/address-mappings
section: Administration
order: 30
summary: Route incoming SMTP email to mailboxes using PostgreSQL case-insensitive regex patterns and priority rules.
keywords:
  - admin
  - address mappings
  - regex
  - routing
  - catch-all
  - plus addressing
  - alias
  - priority
  - rcpt to
---

**Address Mappings** determine which mailbox receives an incoming email when an external server delivers a message over SMTP (`RCPT TO`). Configure them on any mailbox detail page under **Admin → Mailboxes → [Mailbox] → Address Mappings**.

## How Pattern Matching Works

MAILAROO matches the incoming recipient address against active address mappings in PostgreSQL using the case-insensitive regex operator `~*`:

- Patterns entered in the Admin UI are stored as full-address anchored patterns: `^<local-pattern>@<escaped-domain>$`.
- Matching is **case-insensitive** (`Alice@Example.com` matches `alice@example.com`).
- If **no** active mapping matches an incoming recipient, the SMTP server rejects the recipient during `RCPT TO` (`550`).

## Priority

> [!IMPORTANT]
> Address mappings evaluate in **descending priority order** (`ORDER BY priority DESC LIMIT 1`) — **higher numbers win**. Use a low priority such as `0` for catch-all rules and higher numbers (`10`, `20`, `50`) for specific addresses and prefixes.

*(Note: this is the reverse of [Mailbox Filter Rules](/docs/user/filter-rules#evaluation-order-priority), where lower numbers execute first.)*

### Example Routing Table

| Local Pattern | Domain | Priority | Target Mailbox | Why it works |
| --- | --- | --- | --- | --- |
| `alice\+github` | `example.com` | `20` | Projects | Specific tag matches first (higher priority) |
| `alice(\+.*)?` | `example.com` | `10` | Alice Inbox | Matches `alice` and all other `alice+...` tags |
| `support\|billing` | `example.com` | `10` | Support | Matches either `support@` or `billing@` |
| `.*` | `example.com` | `0` | CatchAll | Lowest priority fallback for unmatched addresses |

## Common Regex Patterns

When using the Admin UI form, you only type the **local part** (before `@`) — the `@domain` portion is escaped and appended automatically:

| Goal | Local Pattern | Matches |
| --- | --- | --- |
| Exact address | `alice` | Only `alice@example.com` |
| Plus-addressing (optional) | `alice(\+.*)?` | `alice@example.com` and `alice+shop@example.com` |
| Plus-addressing (required) | `alice\+.*` | `alice+anything@example.com` only |
| Multiple aliases | `support\|billing\|info` | `support@`, `billing@`, or `info@` |
| Prefix routing | `news-.*` | Any address starting with `news-` |
| Catch-all | `.*` | Any local part on the domain (set priority to `0`) |

> [!WARNING]
> Regex metacharacters such as `.`, `+`, `(`, `)`, `[`, and `?` have special meaning in PostgreSQL regexes. Escape literal characters with a backslash — for example, `first\.last` for a literal dot, or `alice\+shop` for a literal plus sign.

## CLI Equivalents

When adding mappings via the CLI, supply the full regex pattern including the domain:

```bash
# Add a specific mapping with priority 10
./mailaroo admin mailbox add-mapping <MAILBOX_ID> '^alice(\+.*)?@example\.com$' 10

# Add a catch-all mapping with priority 0
./mailaroo admin mailbox add-mapping <MAILBOX_ID> '^.*@example\.com$' 0

# Remove a mapping by ID
./mailaroo admin mailbox remove-mapping <MAPPING_ID>
```
