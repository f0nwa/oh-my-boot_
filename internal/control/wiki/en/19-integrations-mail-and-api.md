---
slug: integrations-mail-and-api
section: operations
order: 15
title: Mail Connector (EWS / SMTP) and Device API Connector
summary: Outbound delivery of OMBReport summaries, system incidents, and digests via Exchange EWS / SMTP, plus reliable hardware inventory push to external CMDBs using omb.device.v1.
keywords: [integrations, mail, ews, smtp, exchange, ntlm, notifications, digest, api, webhook, omb.device.v1, hmac, cmdb, outbox]
---

[System → Integrations](/integrations) groups four integration cards: sign-in via Active Directory (LDAP) and Keycloak (OIDC) (see [Users, Roles, AD/Keycloak, and 2FA](/wiki/users-auth-2fa)), **Mail (EWS / SMTP)**, and **Device API Connector**.

Both outbound connectors run inside `omb-control` in pure Go with zero new external dependencies. All passwords, tokens, and HMAC secrets are encrypted with `/etc/omb/secrets.key` (`SecretBox`, `AES-256-GCM`) and are never exposed in HTML, JSON, or audit logs.

## Mail connector (EWS / SMTP)

The mail connector delivers installation reports, system incident alerts, and scheduled digests via on-premises Microsoft Exchange Server (EWS) and/or an SMTP relay.

### Transport modes

The **“Transport”** tab in the settings dialog supports three modes:

| Mode | Behavior and options |
| --- | --- |
| **`ews`** | HTTPS `POST` with a SOAP `CreateItem` request to an endpoint such as `https://mail.example.invalid/EWS/Exchange.asmx`. Supports `NTLMv2` (`DOMAIN\user`, `user@domain`, `user`) and `Basic` auth, custom CA PEM, and `SendOnly` / `SendAndSaveCopy` disposition. |
| **`smtp`** | Three TLS options: **`STARTTLS`** (port `587` by default; mandatory upgrade without cleartext fallback), **`Implicit TLS`** (port `465`), and **`plain`** (port `25` for local corporate relays). Optional `PLAIN`/`LOGIN` auth; messages use `multipart/alternative` (`text/plain` + `text/html`). |
| **`ews_smtp`** | Sends through EWS first and automatically falls back to SMTP on failure. If EWS fails due to a network timeout after transmitting the request, the result is flagged as a possible duplicate. |

### Automatic triggers (`MailNotifier`) and manual sending

The background `MailNotifier` polls every 30 s. On initial enablement, cursors are initialized to the current DB maxima (`machines.last_report_id` and `system_events.id`) to prevent a storm of historical emails.

- **`OMBReport` reports:** send for all completed installations or only for machines flagged **“Needs attention”**.
- **System incidents (`system_events`):** alert at `error` or `warning` severity. Mail transport errors are recorded with `category='mail'` and ignored by the trigger to prevent recursion.
- **Digest:** daily (at a configured hour) or weekly (weekday and hour) summary of installations, “Needs attention” machines, and active incidents.
- **Manual send from a machine card:** on `/events/machines/{id}` (`admin` and `operator` when the connector is enabled), the **“Send by email…”** button lets you pick recipients and add a note for the latest or any historical report.

### Delivery log and testing

The **“Send test”** button verifies settings live without closing the dialog. Every delivery (tests, reports, incidents, digests, and manual emails) is stored in `mail_deliveries` for **30 days** and visible on the **“Delivery log”** tab.

## Outbound Device API connector (`omb.device.v1`)

The Device API connector reliably pushes structured device snapshots (identity, hardware, OS, install result, hardware drift diff, and attention status) to external CMDBs and asset systems over HTTP/HTTPS.

### Canonical `omb.device.v1` payload

- **`identity.fingerprint`:** deterministic cross-sender correlation key prioritized as `uuid:` → `serial:` → `mac:` → `key:`.
- **`comparison.hardware_hash`:** deterministic `sha256` of the canonically sorted `hardware` object (battery hashing includes `name`, `serial`, and `design_mwh`, excluding dynamic wear fields `full_mwh`/`health_pct`/`cycle_count` so normal battery aging does not trigger false hardware-change alerts).
- **Optional heavy fields:** OEM driver lists (`include_drivers`) and raw installation logs (`include_logs`) are toggled independently on the **“Sync & payload”** tab.

### Universal headers, authentication, and signing

Requests use `POST` with `Content-Type: application/json; charset=utf-8` and sender-neutral headers designed for multi-source ingestion:

- `X-Source-Service: omb` — sender service type;
- `X-Source-Id` — instance or site identifier (e.g. `omb-lab-01`);
- `X-Timestamp` — request timestamp in `RFC3339 UTC`;
- `X-Schema-Version: omb.device.v1` and `X-Event-Type` (`install_report`, `scheduled_sync`, `manual_sync`, `test`);
- `Idempotency-Key` — stable `event_id` preserved across retries of the same delivery.

Three authentication modes are supported: **`Bearer`** (`Authorization: Bearer <token>`), custom HTTP header (default **`X-API-Key`**), and **`none`**. When an HMAC secret is configured, OMB adds a request signature:

```text
X-Signature-256: sha256=<hex(HMAC-SHA256(hmac_secret, "<X-Timestamp>." + raw_body))>
```

Internal HTTPS endpoints can be verified with a custom **CA PEM** root certificate.

### Sync modes (`DeviceSyncWorker`) and `device_api_outbox` queue

- **On `OMBReport` (`send_on_report`):** automatically queues each new report as it arrives (initial enablement advances the cursor without flooding historical reports).
- **Scheduled (`scheduled_enabled`):** periodically scans machines with reports; when **`scheduled_only_changed`** is enabled, only machines whose `payload_hash` changed since the last delivered snapshot are queued.
- **Manual:** **“Sync all”** on `/integrations` (`admin`) for an explicit initial bulk export, and **“Send to API”** in the report header on `/events/machines/{id}` (`admin` and `operator`).
- **Durable `device_api_outbox` queue:** network errors, timeouts, `408`, `429`, and `5xx` responses trigger up to **5 automatic retries** with backoff `1m → 5m → 15m → 1h → 4h` (honoring `Retry-After` up to `4h`). Non-retryable `4xx` responses (other than `408`/`429`) transition directly to `failed`. Entries are retained for **30 days**; any failed delivery can be requeued via **“Retry”** on the **“Delivery log”** tab, and exhausted retries log a system event under category `api`.
