---
title: Managing Mailboxes
slug: admin/mailboxes
section: Administration
order: 20
summary: Create personal or shared mailboxes, assign or remove user access, and connect inbound routing and outbound addresses.
keywords:
  - admin
  - mailboxes
  - shared mailbox
  - inbox
  - users
  - team
---

Use **Admin → Mailboxes** (`/admin/mailboxes`) to create mailboxes, manage which users can read them, and inspect their inbound routing rules and outbound sending addresses.

## How Mailboxes Work

A **Mailbox** is a container for emails, threads, contacts, filter rules, and sender block rules. Mailboxes are decoupled from login accounts:

- **One user → many mailboxes**: A user can have separate mailboxes (e.g., `Personal`, `Projects`, `Newsletters`) shown independently in the webmail sidebar.
- **Many users → one mailbox (Shared Mailboxes)**: Multiple users can be assigned to the same mailbox (e.g., `Support` or `Billing`). All assigned users see the same messages, contacts, and filter rules, and receive real-time SSE notifications when new mail arrives.

## Creating a Mailbox

1. Open **Admin → Mailboxes** and click **Add Mailbox**.
2. Enter the initial **Username** to assign the mailbox to and the **Mailbox name**.
3. Open the newly created mailbox to add [Address Mappings](/docs/admin/address-mappings) so incoming mail routes to it, and optionally add additional users.

## Managing Mailbox Members

Inside a mailbox detail view (`/admin/mailboxes/{id}`):

- **Add User**: Select any user not currently assigned to grant them access to this mailbox.
- **Remove**: Revokes that user's access to the mailbox. Removing a user does **not** delete emails stored in the mailbox.

> [!NOTE]
> Adding a user to a mailbox allows them to read mail, manage contacts, and edit filter rules for that mailbox. To let them **send** email from an address associated with the mailbox, also assign them a [Sending Address](/docs/admin/sending-addresses).

## CLI Equivalents

```bash
# Create a mailbox assigned to an existing user
./mailaroo admin mailbox add alice "Projects"

# List mailboxes for a user (shows mailbox UUIDs)
./mailaroo admin mailbox list alice

# Add another user to an existing mailbox
./mailaroo admin mailbox add-user <MAILBOX_ID> bob
```
