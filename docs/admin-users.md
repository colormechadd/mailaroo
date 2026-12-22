---
title: Managing Users
slug: admin/users
section: Administration
order: 10
summary: Create and manage user accounts, admin roles, active status, recovery emails, mailbox memberships, and sending addresses.
keywords:
  - admin
  - users
  - accounts
  - create user
  - deactivate
  - recovery email
  - privileges
  - password
---

Use **Admin → Users** (`/admin/users`) to create login accounts, manage roles, assign mailboxes, and grant outbound sending permissions.

## Creating a User

Click **Add User** on the Users page. MAILAROO offers two onboarding modes so you can provision everything in one step:

### New Mailbox Mode (Default)
Best for onboarding a new individual user. Enter a **Username** and **Password** — when you tab out of the username field, MAILAROO pre-fills sensible defaults:

- **Mailbox name**: `<username> Inbox`
- **Receive address mapping**: `<username>(\+.*)?@<domain>` (accepts both `alice@domain` and plus-addressed aliases like `alice+news@domain`)
- **Send address**: `<username>@<domain>`

### Existing Mailbox Mode
Best when adding a user to an existing shared mailbox (such as `Support` or `Family`). Select the existing mailbox and optionally grant the user a sending address linked to it.

> [!TIP]
> Make sure at least one domain is configured under [Domains & DNS](/docs/admin/domains-dns) so the domain dropdowns are populated when creating users.

## Managing an Existing User

Click any row in the Users table to open that user's detail page (`/admin/users/{id}`).

### Active Status & Admin Role
- **Deactivate / Activate**: Deactivating a user immediately prevents login and invalidates access for existing sessions without deleting their mailboxes or historical email.
- **Make Admin / Revoke Admin**: Controls access to the `/admin` portal.

### Recovery Email
Set a user's external **Recovery Email** so they can request self-service password resets from `/forgot-password`. Users can also update their own recovery email in [User Settings](/docs/user/account-and-security#recovery-email).

> [!IMPORTANT]
> Password reset emails require `MAILAROO_WEB_BASE_URL` to be set on the server (for example, `https://mail.example.com`) and outbound mail delivery to be working.

### Mailboxes & Sending Addresses
From a user's detail page you can:
- Create a new mailbox for the user or grant them access to an existing mailbox (and click **Manage →** to edit its [Address Mappings](/docs/admin/address-mappings)).
- Add, deactivate, or reactivate [Sending Addresses](/docs/admin/sending-addresses) tied to any mailbox the user belongs to.

## CLI Equivalents

```bash
# Create a standard user
./mailaroo admin user add alice "strong-password"

# Create an admin user
./mailaroo admin user add admin "strong-password" --admin

# List all users
./mailaroo admin user list
```
