---
title: Domains, DKIM & DNS Setup
slug: admin/domains-dns
section: Administration
order: 50
summary: Configure domains, generate AES-encrypted DKIM signing keys, publish MX/SPF/DKIM DNS records, verify DNS live, and rotate keys.
keywords:
  - admin
  - domains
  - dkim
  - dns
  - mx
  - spf
  - dmarc
  - rotate key
  - verify dns
  - encryption key
---

Use **Admin → Domains** (`/admin/domains`) to register sending/receiving domains, generate DKIM signing keys, copy the exact DNS records for your registrar, verify propagation live, and rotate keys.

## Prerequisite: DKIM Encryption Key

MAILAROO encrypts DKIM private keys at rest in PostgreSQL using AES-256-GCM. Before adding domains or signing outbound mail, configure `MAILAROO_DKIM_ENCRYPTION_KEY` as a base64-encoded 32-byte key:

```bash
openssl rand -base64 32
```

> [!WARNING]
> Back up `MAILAROO_DKIM_ENCRYPTION_KEY` securely. If it is lost or changed without re-encrypting keys, MAILAROO will be unable to decrypt existing DKIM private keys in the database.

## Adding a Domain

1. Navigate to **Admin → Domains**.
2. Enter your domain name (for example, `example.com`) under **Set Up a Domain** and click **Generate Key**.
3. MAILAROO generates a fresh RSA DKIM keypair with the selector `mailaroo`, encrypts the private key, stores it in the database, and displays the required DNS records.

## DNS Records

Click **DNS Records** beside any domain to view the three records required for reliable inbound and outbound delivery:

| Record | Host / Name | Type | Purpose |
| --- | --- | --- | --- |
| **MX** | `example.com.` | `MX` | Routes incoming email to your MAILAROO SMTP host (`MAILAROO_SMTP_DOMAIN`) with priority `10`. |
| **SPF** | `example.com.` | `TXT` | Authorizes your mail server's IP/host to send email for this domain (e.g., `v=spf1 mx ~all` or `v=spf1 a:mail.example.com ~all`). |
| **DKIM** | `mailaroo._domainkey.example.com.` | `TXT` | Publishes the RSA public key (`v=DKIM1; k=rsa; p=...`) that receiving servers use to verify MAILAROO's outbound signatures. |

> [!TIP]
> **Recommended extra DNS records:**
> - **DMARC** (`_dmarc.example.com` TXT): Start with `v=DMARC1; p=none; rua=mailto:postmaster@example.com` while monitoring, then tighten to `p=quarantine` or `p=reject`.
> - **Reverse DNS (PTR)**: Ask your hosting provider to set your server IP's PTR record to match `MAILAROO_SMTP_DOMAIN`. Major mail providers strongly penalize missing or mismatched PTR records.

### Live DNS Verification

Click **Check DNS** on the DNS Setup page to run live DNS lookups directly from the server:

- **MX check**: Verifies an MX record points to your configured `MAILAROO_SMTP_DOMAIN`.
- **SPF check**: Recursively evaluates the domain's SPF record to confirm your server is authorized.
- **DKIM check**: Queries `<selector>._domainkey.<domain>` and compares the published public key against the active key in MAILAROO.

Each card turns green (**Verified**) once DNS has propagated, or red (**Not found**) with the current record value found in DNS to help you troubleshoot typos or TTL delays.

## Rotating a DKIM Key

Periodically rotating DKIM keys is good security hygiene:

1. Click **Rotate Key** next to the domain in **Admin → Domains** (or run `./mailaroo admin dkim rotate example.com`).
2. MAILAROO generates a new keypair and marks it active.
3. Immediately open **DNS Records** and update the `mailaroo._domainkey.<domain>` TXT record at your DNS provider with the new value.
4. Click **Check DNS** to verify the new public key is live.

## Bounce Handling (VERP)

Outbound emails signed and sent by MAILAROO use an envelope sender of `bounces+<jobID>@<domain>`. Make sure your domain's MX record routes to MAILAROO so asynchronous bounce DSNs are automatically received, matched to the outbound job, and logged without cluttering user mailboxes.

## CLI Equivalents

```bash
# Generate a DKIM key for a domain
./mailaroo admin dkim add example.com

# List all DKIM keys and fingerprints
./mailaroo admin dkim list

# Print the DNS TXT record value for a domain
./mailaroo admin dkim show-dns example.com

# Rotate a domain's DKIM key
./mailaroo admin dkim rotate example.com
```
