---
title: Account, 2FA & Security
slug: user/account-and-security
section: Using Mailaroo
order: 40
summary: Manage your password, recovery email, two-factor authentication (TOTP), backup codes, active sessions, display names, and custom CSS.
keywords:
  - account
  - settings
  - password
  - 2fa
  - totp
  - backup codes
  - recovery email
  - sessions
  - custom css
  - display name
---

Click your username at the bottom of the webmail sidebar to open **User Settings** (`/user-info`).

## Display Names

Under **Mailboxes**, each of your authorized sending addresses lets you set a **Display Name** (for example, `Jane Doe`). Outbound messages use `"Jane Doe" <jane@example.com>` in the `From` header.

## Changing Your Password

Enter your current password and a new password to update your credentials. MAILAROO hashes passwords with **Argon2id**.

## Two-Factor Authentication (2FA / TOTP)

Protect your account with any standard authenticator app (1Password, Bitwarden, Google Authenticator, Authy, etc.):

1. Click **Set Up 2FA** to generate a QR code and secret key.
2. Scan the QR code with your authenticator app and enter the 6-digit verification code to enable 2FA.
3. **Save your backup codes** immediately in a safe place. Each backup code is single-use and stored hashed with bcrypt.

If you lose access to your backup codes or suspect they were exposed, you can **Regenerate Backup Codes** from User Settings (this invalidates all previous unused codes).

## Recovery Email

Set an external **Recovery Email** address so you can use **Forgot Password** on the login page if you are ever locked out.

- Changing your recovery email requires confirming your current password.
- Administrators can also set or clear a user's recovery email from [Admin: Users](/docs/admin/users#recovery-email).

> [!NOTE]
> Password reset links require `MAILAROO_WEB_BASE_URL` to be configured on the server so reset emails contain the correct public URL.

## Active Sessions

View all active webmail sessions for your account, including expiration details, and click **Revoke / Cancel** on any session to sign it out immediately.

## Custom CSS

Add custom CSS in User Settings to personalize how emails render inside the reading pane (for example, adjusting font sizes, link colors, or responsive image sizing):

```css
body {
  font-family: system-ui, sans-serif;
  line-height: 1.6;
}
img {
  max-width: 100%;
  height: auto !important;
}
```

Global Custom CSS applies across all emails you read and is combined with any per-contact CSS set in [Contacts](/docs/user/compose-and-contacts#per-contact-custom-css).
