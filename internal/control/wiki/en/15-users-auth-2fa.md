---
slug: users-auth-2fa
section: operations
order: 10
title: Users, External Auth (AD/LDAP, Keycloak), and 2FA
summary: Local accounts, password policy, TOTP two-factor authentication with trusted browsers, and corporate sign-in via Active Directory and Keycloak.
keywords: [users, passwords, 2fa, totp, ldap, active directory, keycloak, oidc, security, omb, omb-controlctl]
---

Access control is managed across [System → Users](/users), [System → Integrations](/integrations), and [Account](/account). All authentication mechanisms (LDAPv3, OIDC/JWT, TOTP, SVG QR encoder) are implemented inside OMB with no external dependencies.

## Local accounts and password policy

- Usernames are validated against `^[A-Za-z0-9_.-]{3,32}$`; passwords must be at least 12 characters long (the built-in password generator uses simple special characters `!@#$%^&*-_+=`).
- The **“Security policy”** dialog on `/users` configures maximum password age (`max_age_days`, `0–3650`) and warning period (`warn_days`, `0–90`). Individual users can be set via the `☰` menu to “Follow global policy”, “Never expires”, or “Custom age”.
- On first login, after an administrator password reset, or upon expiration, the session is restricted and redirects to the isolated `/change-password` page until a new password is set.
- The `/users` table supports **sorting by clicking any of the 7 column headers** (`Username`, `Source`, `Role`, `Status`, `Password`, `2FA`, `SMB / SFTP`) with domain-aware ordering (such as `admin → operator → observer`, password urgency and age, and `SMB / SFTP` `rw → ro → none`) while preserving the active search query.
- When you change your password in [Account](/account), OMB keeps you signed in to the current browser, ends other sessions, and revokes trust for all browsers.

## Two-factor authentication (2FA / TOTP)

Local accounts support 2FA with six-digit codes from an authenticator app. If OMB blocks verification after several wrong codes, wait five minutes and try again.

- **2FA policy** (under “Security policy” on `/users`): `Off` (`off`), `Required for administrators` (`admins`), or `Required for all` (`all`). When required, users are routed to the isolated `/setup-2fa` wizard on sign-in.
- **Setup in `/account`:** built-in QR code (SVG with issuer `oh my boot_`) and **8 single-use recovery codes** formatted as `XXXX-XXXX` (stored only as SHA-256 hashes).
- **Recovery codes.** In [Account](/account), click “Regenerate codes…” and enter your current password and either an authenticator code or an unused recovery code. Save the new set. Previous codes stop working.
- **Trusted browsers.** At sign-in, select “Trust this browser” to skip 2FA in that browser for 90 days from confirmation. To require a code in every browser again, use “Reset trusted browsers” in [Account](/account). Disabling or resetting 2FA also revokes trust.

## External sign-in: Active Directory (LDAP) and Keycloak (OIDC)

Configured by an administrator under [System → Integrations](/integrations). Integration secrets (bind password, client secret) are encrypted with `/etc/omb/secrets.key` (AES-256-GCM). Outbound notification and inventory connectors are configured on the same page — see [Mail Connector (EWS / SMTP) and Device API Connector](/wiki/integrations-mail-and-api).

### Direct Active Directory / LDAP

- Connects over **LDAPS** (`:636`) or **StartTLS** (`:389`) with strict corporate CA verification.
- Uses a read-only service bind account, tracks users by immutable `objectGUID`, and supports nested AD groups (`1.2.840.113556.1.4.1941`).
- An external account appears in `/users` only after the user's first successful sign-in with an authorized group.

### External Keycloak (OIDC)

- Supports OIDC Discovery, PKCE (`S256`), JWKS token signature verification (`RS256`, `ES256`, `ES384`), Admin REST API sync, and RP-Initiated plus Back-Channel Logout with `jti` replay protection.

### External session security

- **Hybrid permission checks:** 30 s cache for read-only requests (`GET`) and a mandatory live check against AD/Keycloak with no cache on every mutating action (`POST`). If a user is disabled in the directory or removed from a group, write access is revoked immediately.
- **Local SMB/SFTP for external users.** OMB checks the account with AD or Keycloak at every new SFTP sign-in. SFTP sign-in fails while the identity provider is unavailable. OMB revokes SMB/SFTP access when you disable the integration or when a check finds a disabled account or a lost role. The background check runs every 15 minutes. To restore revoked access, an administrator must grant access again and set a file-access password.
- **Last local administrator protection:** password and 2FA policies apply to local accounts only, and the last active local `admin` cannot be deleted or disabled — emergency panel access remains available even during a directory outage.

## Administrator confirmation for sensitive actions

Irreversible or high-impact administrator operations (managing Secure Boot certificates on `/certificates`, clearing menu version history, changing or toggling AD/LDAP, Keycloak, mail, or Device API integrations, rolling back PXE network snapshots on `/network`, clearing event logs or an individual machine's history, removing storages, enabling maintenance mode, relocating data to another disk) require explicit confirmation:

- **Local and LDAP administrators** must enter their current password and check the confirmation box.
- **OIDC (Keycloak) administrators** enter a confirmation value instead of a password (such as the first 8 SHA-256 characters of the certificate, `CLEAR` when clearing machine history, or the confirmation word shown in the dialog).

## Emergency CLI recovery (`omb` and `omb-controlctl`)

If a password or 2FA device is lost, use the unified `omb` CLI on the server (defaults to `admin` when no username is given):

```bash
# Reset a local user's password (defaults to admin)
sudo omb reset-password [username]

# Reset 2FA and revoke all trusted browsers for a user
sudo omb reset-2fa [username]
```

To create an additional local administrator or invoke low-level operations directly, `omb-controlctl` is also available:

```bash
# Create a new local administrator (password is read from stdin)
sudo -u omb-control omb-controlctl create-admin -username recovery-admin

# Reset a local user's password directly via omb-controlctl
sudo -u omb-control omb-controlctl reset-password -username admin

# Reset 2FA and revoke all trusted browsers directly via omb-controlctl
sudo -u omb-control omb-controlctl reset-2fa -username admin
```
