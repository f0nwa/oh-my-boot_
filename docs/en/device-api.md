# Outbound Device API Connector Contract (`omb.device.v1`)

[Русская версия](../device-api.md)

`omb-control` can reliably push structured device snapshots (identity, hardware, OS, installation results, hardware change diffs, and “Needs attention” markers) to an external HTTP/HTTPS endpoint such as a CMDB, asset registry, or inventory receiver.

Client machines still submit `OMBReport` only to `omb-boot`. All API tokens, HMAC secrets, and custom CA certificates are stored exclusively on `omb-control`, encrypted with `/etc/omb/secrets.key` (AES-256-GCM, AAD `"device_api"`). The connector is configured under **System → Integrations** (`/integrations`).

---

## 1. HTTP Transport, Headers, and Authentication

Every delivery is sent as an HTTP `POST` to the configured `endpoint_url` with `Content-Type: application/json; charset=utf-8`.

### Neutral Sender Headers

Headers are designed neutrally so a receiver can ingest events from multiple OMB instances and other tools:

| Header | Value | Purpose |
| --- | --- | --- |
| `X-Source-Service` | `omb` | Sender service type |
| `X-Source-Id` | `<source_id>` | Unique OMB instance / site identifier |
| `X-Timestamp` | `<RFC3339 UTC>` | Request dispatch timestamp (e.g., `2026-12-22T18:10:15Z`) |
| `X-Schema-Version` | `omb.device.v1` | JSON envelope schema version |
| `X-Event-Type` | `install_report` \| `scheduled_sync` \| `manual_sync` \| `test` | Event kind |
| `Idempotency-Key` | `<event_id>` | Idempotency key (unchanged across retries of the same delivery) |
| `User-Agent` | `OMB/<version>` | OMB server version |

### Authentication, TLS, and `X-Signature-256`

- **Auth modes (`auth_mode`):**
  - `bearer` (default): `Authorization: Bearer <auth_token>`;
  - `header`: `<auth_header_name>: <auth_token>` (default `X-API-Key`);
  - `none`: no authorization header.
- **TLS:** `https://` uses system root certificates plus an optional custom CA (PEM). `http://` is permitted for isolated lab environments.
- **Payload signature (`HMAC-SHA256`):** when `hmac_secret` is configured, each request includes:
  ```text
  X-Signature-256: sha256=<hex(HMAC-SHA256(hmac_secret, "<X-Timestamp>." + raw_body))>
  ```
  Signing both `X-Timestamp` and the raw body lets receivers verify payload integrity and defend against replay attacks.

Example signature verification on the receiver side (Go):

```go
mac := hmac.New(sha256.New, []byte(hmacSecret))
mac.Write([]byte(r.Header.Get("X-Timestamp")))
mac.Write([]byte("."))
mac.Write(rawBody)
expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
valid := hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Signature-256")))
```

---

## 2. Canonical `omb.device.v1` JSON Envelope

Empty optional fields are omitted (`omitempty`).

```json
{
  "schema_version": "omb.device.v1",
  "event_id": "omb:omb-lab-01:report:148",
  "event_type": "install_report",
  "observed_at": "2026-12-22T18:10:00Z",
  "sent_at": "2026-12-22T18:10:15Z",
  "source": {
    "type": "omb",
    "id": "omb-lab-01",
    "name": "OMB Lab 01",
    "version": "0.2.26",
    "machine_url": "https://omb.example.invalid:8443/events/machines/42"
  },
  "identity": {
    "fingerprint": "uuid:4c4c4544-0052-3210-8038-b5c04f583233",
    "smbios_uuid": "4c4c4544-0052-3210-8038-b5c04f583233",
    "serial": "ABC123456",
    "machine_key": "4c4c4544-0052-3210-8038-b5c04f583233",
    "primary_mac": "aa:bb:cc:dd:ee:ff",
    "macs": ["11:22:33:44:55:66", "aa:bb:cc:dd:ee:ff"],
    "hostname": "WS-042",
    "source_machine_id": 42
  },
  "device": {
    "display_name": "Lab-01",
    "custom_name": "Lab-01",
    "note": "Room 204",
    "manufacturer": "Lenovo",
    "model": "ThinkPad T14 Gen 4",
    "smbios_manufacturer": "LENOVO",
    "smbios_product": "21HD001CRT",
    "smbios_version": "ThinkPad T14 Gen 4",
    "firmware": "efi",
    "last_ip": "192.0.2.42",
    "first_seen_at": "2026-11-10T09:00:00Z",
    "last_seen_at": "2026-12-22T18:10:00Z"
  },
  "hardware": {
    "bios": { "version": "N3QET45W", "date": "2026-08-14" },
    "motherboard": { "manufacturer": "LENOVO", "product": "21HD001CRT" },
    "os": { "name": "Windows 11 Pro", "version": "24H2", "build": "26100.2033" },
    "security": { "secure_boot": "enabled", "tpm_present": true, "tpm_ready": true, "tpm_version": "2.0" },
    "cpu": { "model": "Intel Core i7-1365U", "cores": 10, "threads": 12, "sockets": 1 },
    "ram": {
      "total_bytes": 34359738368,
      "type": "DDR5",
      "speed_mhz": 4800,
      "modules": [
        {
          "slot": "DIMM 0",
          "capacity_bytes": 17179869184,
          "type": "DDR5",
          "speed_mhz": 4800,
          "manufacturer": "Samsung",
          "part_number": "M425R2GA3BB0-CQK",
          "serial": "01234567"
        }
      ]
    },
    "disks": [
      { "model": "Samsung PM9A1 512GB", "size_bytes": 512110190592, "bus_type": "NVMe", "media_type": "SSD", "health_status": "Healthy" }
    ],
    "gpus": [
      { "name": "Intel Iris Xe Graphics", "vram_bytes": 134217728 }
    ],
    "battery": {
      "name": "5B10W518",
      "serial": "BAT-9981",
      "design_mwh": 52500,
      "full_mwh": 49100,
      "health_pct": 94,
      "cycle_count": 42
    },
    "nics": [
      { "name": "Ethernet", "description": "Intel I219-LM", "mac": "aa:bb:cc:dd:ee:ff", "media_type": "Ethernet" }
    ]
  },
  "report": {
    "id": 148,
    "os_family": "windows",
    "reported_at": "2026-12-22T18:10:00Z",
    "problem_devices": [],
    "software": [],
    "os_driver_runs": []
  },
  "comparison": {
    "hardware_hash": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
    "hardware_diff": [
      { "category": "ram", "before": "16 GB", "after": "32 GB" }
    ],
    "attention": {
      "active": false,
      "reasons": []
    }
  }
}
```

### Event Types and Field Rules

- **`event_type` and `event_id` format:**
  - `install_report` — automatic delivery on new `OMBReport`: `omb:<source_id>:report:<report_id>`;
  - `scheduled_sync` — periodic fleet sync: `omb:<source_id>:sched:<machine_id>:<report_id>:<unix_ts>`;
  - `manual_sync` — manual push from `/events/machines/{id}` or “Sync all” under `/integrations`: `omb:<source_id>:manual:<machine_id>:<unix_nano>`;
  - `test` — test ping from the settings dialog (contains only `schema_version`, `event_id`, `event_type: "test"`, `sent_at`, `source`): `omb:<source_id>:test:<unix_nano>`.
- **`identity.fingerprint`** — deterministic cross-sender device key selected by priority:
  1. `uuid:<lowercase_smbios_uuid>`
  2. `serial:<lowercase_serial>`
  3. `mac:<lowercase_primary_mac>`
  4. `key:<machine_key>`
- **`identity.macs`** — merged, deduplicated, sorted list of all lowercase MAC addresses from `machines` and `hardware.nics[].mac`.
- **`comparison.hardware_hash`** — deterministic `sha256:<hex>` of the canonically serialized `hardware` object (`ram.modules`, `disks`, `gpus`, `nics` sorted by stable keys; battery includes `name`, `serial`, `design_mwh` and **excludes** dynamic wear fields `full_mwh`/`health_pct`/`cycle_count` so gradual battery wear does not trigger false hardware changes).
- **`comparison.hardware_diff`** — latest hardware changes across 9 categories (`cpu`, `ram`, `disks`, `gpus`, `bios`, `motherboard`, `nics`, `security`, `battery`).
- **Optional heavy fields under `report`:**
  - `report.drivers` (up to 200 OEM drivers) included only when `include_drivers = true`;
  - `report.setuperr_log` and `report.os_drivers_log` included only when `include_logs = true`.

---

## 3. Sync Modes, `outbox` Queue, and Retries

- **Safe initial start:** enabling the connector for the first time initializes the cursor to the current max `last_report_id` without flooding the receiver with historical reports.
- **Independent modes:**
  1. **On `OMBReport`** — enqueued immediately when a new installation report arrives;
  2. **Scheduled sync** — periodic fleet sync with an optional **`scheduled_only_changed`** filter (sends only machines whose `hardware_hash` / snapshot hash changed since the last successful delivery);
  3. **Manual** — **Sync all** in the `/integrations` dialog (`admin`) and **Send to API** in the report panel on `/events/machines/{id}` (`admin`/`operator`).
- **Delivery policy (`device_api_outbox`):**
  - Per-request timeout: `5–120` s (default `15` s).
  - **`2xx`** → marked `delivered` with `http_status` and `delivered_at`.
  - **Retryable errors** (network errors, timeouts, `408`, `429`, `5xx`) → up to **5 retries** with exponential backoff **`1m → 5m → 15m → 1h → 4h`**; `Retry-After` is respected (capped at `4h`).
  - **Non-retryable `4xx`** (other than `408`/`429`) or exhausted retries → marked `failed`, records an `api` system event under `/events?tab=system`, and can be retried manually via **Retry** on the **Delivery log** tab.
  - `device_api_outbox` records are retained for **30 days** and pruned automatically.
