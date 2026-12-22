---
title: Sending Addresses
slug: admin/sending-addresses
section: Administration
order: 40
summary: Authorize users to send outbound email from specific addresses via webmail or authenticated SMTP relay.
keywords:
  - admin
  - sending addresses
  - outbound
  - from address
  - smtp auth
  - relay
  - deactivate
  - aliases
---

**Sending Addresses** define which `From` addresses a user is permitted to send email from. Manage them globally in **Admin → Sending Addresses** (`/admin/sending-addresses`) or per-user in **Admin → Users → [User]**.

## Why Sending Addresses Are Separate

Unlike [Address Mappings](/docs/admin/address-mappings) (which can match regexes or catch-alls for inbound mail), every outbound email must originate from an explicit, active **Sending Address** authorized for the authenticated user:

- **Webmail Compose**: The composer's `From` selector only offers active sending addresses belonging to the logged-in user. Sent copies are saved in the associated **Mailbox**.
- **Authenticated SMTP Relay**: When `MAILAROO_SMTP_AUTH_ENABLED=true`, external email clients or scripts authenticating over SMTP `AUTH PLAIN` can only send from an active sending address belonging to that user.

## Adding a Sending Address

1. Open **Admin → Sending Addresses** and click **Add Sending Address** (or add directly from a user's detail page).
2. Choose the **User** who will be allowed to send from this address.
3. Choose the **Mailbox** where sent copies and drafts for this address will be stored.
4. Enter the exact email address (e.g., `support@example.com` or `alice+shop@example.com`).

> [!TIP]
> For shared mailboxes like `Support`, create one sending address per team member pointing to the same address (`support@example.com`) and the shared `Support` mailbox. That way each user sends with their own credentials and audit trail while all sent replies stay together in the shared mailbox.

## Deactivating vs. Reactivating

You can **Deactivate** a sending address at any time without breaking historical sent emails:

- Deactivated addresses disappear from the webmail **From** dropdown and are rejected by SMTP AUTH immediately.
- Click **Reactivate** to restore sending permissions whenever needed.

## Display Names

Each sending address can have a user-configured display name (e.g., `Alice Smith`). Users manage their own display names under [User Settings](/docs/user/account-and-security#display-names).

## CLI Equivalents

```bash
# Authorize a sending address
./mailaroo admin sending-address add alice <MAILBOX_ID> alice@example.com

# List sending addresses
./mailaroo admin sending-address list

# Deactivate a sending address
./mailaroo admin sending-address deactivate <SENDING_ADDRESS_ID>
```
