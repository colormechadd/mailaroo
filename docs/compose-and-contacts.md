---
title: Composing & Contacts
slug: user/compose-and-contacts
section: Using Mailaroo
order: 20
summary: Compose rich-text emails, manage sending addresses, drafts, attachments, contacts, and per-contact custom CSS.
keywords:
  - compose
  - send
  - markdown
  - rich text
  - plain text
  - drafts
  - attachments
  - contacts
  - display name
  - block sender
  - custom css
---

## Composing & Sending Email

Click **Compose** in the top-left of the webmail sidebar to start a new message, or reply/forward from any email view.

### Composer Modes & Markdown Composer

Switch between three writing formats above the message input — MAILAROO remembers your preferred format for new messages:

- **Plain Text** — Sends a clean `text/plain` message with no HTML markup.
- **Rich Text** — WYSIWYG formatting powered by Trix (`text/html`).
- **Markdown** — Write in Markdown with a lightweight toolbar, keyboard shortcuts (`Ctrl/Cmd+B` for bold, `Ctrl/Cmd+I` for italic, `Ctrl/Cmd+K` for links), and a live **Preview** tab rendered by the server.

When you send a **Markdown** email, MAILAROO builds a standard `multipart/alternative` message containing both your readable Markdown as `text/plain` and inline-styled HTML as `text/html`, so it renders cleanly across both rich and plain-text email clients. Saved Markdown drafts preserve your raw Markdown source so you can pick up editing right where you left off.

Supported Markdown syntax includes headings (`#`), **bold**, *italic*, ~~strikethrough~~, blockquotes (`>`, with automatic continuation when pressing Enter), ordered and unordered lists, checklists (`- [ ]` / `- [x]`), dividers (`---`), tables, `[links](https://...)`, and **embedded images** — either by clicking **Image**, pasting/dropping PNG, JPEG, GIF, or WebP images directly into the editor (sent as inline `cid:` MIME attachments), or referencing external URLs with `![alt](https://...)`. Single line breaks inside paragraphs are preserved as line breaks so signatures format naturally.

### Choosing a Sending Address

The **From** dropdown lists every active [Sending Address](/docs/admin/sending-addresses) assigned to your account. Outbound messages are queued reliably in the background with automatic retries and DKIM signing when configured for the domain.

To customize the friendly name shown beside your address (e.g., `Alice Smith <alice@example.com>`), update the display name in [User Settings](/docs/user/account-and-security#display-names).

### Drafts

Save unfinished messages as drafts at any time. Drafts appear under the **Drafts** view of the mailbox associated with the selected sending address, and can be resumed or deleted later.

### Attachments & Safety Checks

You can attach files to outbound messages directly from the composer. For security, MAILAROO validates uploaded attachments by both file extension and sniffed content type (`MIME` inspection), blocking executable and active script file types such as `.exe`, `.bat`, `.sh`, `.js`, `.html`, and `.svg`.

> [!NOTE]
> Outbound message size is governed by the server's `MAILAROO_SMTP_MAX_MESSAGE_SIZE` setting.

## Contacts

Each mailbox maintains its own **Contacts** directory, accessible from the sidebar link.

- **Autocomplete**: Typing in the To/CC/BCC fields searches your contacts automatically.
- **Add from email**: While reading any message, click **Add Contact** to save the sender to that mailbox's address book.
- **Favorites**: Mark important contacts as favorites to highlight them in the contact list.
- **Recent emails**: Selecting a contact shows your recent message history with that address.
- **Block / Unblock**: Toggle blocking directly on a contact card to create or remove a mailbox sender block rule.

### Per-Contact Custom CSS

In addition to your global reader CSS in [User Settings](/docs/user/account-and-security#custom-css), you can attach **Custom CSS** to an individual contact. This is useful for fixing dark-mode readability or layout quirks on recurring newsletters from a specific sender without affecting other emails.

> [!TIP]
> Custom CSS is validated for balanced braces and quotes before saving and is applied safely inside the sandboxed email iframe.
