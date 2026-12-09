---
slug: monitoring-and-events
section: panel
order: 20
title: Activity Screen, Machines, and Logs
summary: Tracking live boots, period filters, dropping stale SMB/HTTP sessions, DHCP flood protection, machine inventory, system events, and ⌘K search.
keywords: [activity, now, monitoring, machines, log, events, dhcp, smb, sessions, search, badges]
---

OMB separates live operational visibility (“what is happening right now and over the past week”) from the full historical log.

## The “Activity” home page (`/`)

The [Activity](/) page refreshes automatically, provides “Now”, “Last 24 hours”, “Last 7 days”, and “Failed” filters (falling back automatically from “Now” to “Last 24 hours” and then “Last 7 days” when empty), and shows:

- **Active client activity:** which machines just requested DHCP, downloaded a bootloader, opened the menu, or picked an installation.
- **Secure Boot diagnostics:** if a client downloads shim but does not request the next EFI file within about 30 seconds, OMB shows “Firmware rejected the loader”. Check the client screen to confirm the cause. See [Secure Boot](/wiki/secure-boot).
- **Active SMB and HTTP transfers.** See which machines are reading images from `[ombwinpe]` or downloading Ubuntu ISOs. An operator or administrator can force-close a stuck SMB session or cancel an HTTP transfer from the `☰` row menu. Once the installation image has been copied and WinPE has closed the file, the panel stops counting the SMB session as active even if the connection remains open.
- **DHCP flood protection:** if a faulty NIC floods the server with requests, the DHCP event buffer caps entries at 50 per MAC, and the machine page lets you enable blocking (`<mac>,ignore` in `/var/lib/omb/dhcp/hosts`, applied via `SIGHUP` without restarting `dnsmasq`).
- **Maintenance alerts:** when maintenance mode is active on a storage or image, a warning banner appears on Activity.

### Confirming the first OS boot

On [Activity](/), find the machine and look for **✓ OS booted**. This appears when OMB receives a report from the installed OS. File copying and rebooting are earlier stages. DHCP requests from an already installed OS do not start a new network boot attempt.

If confirmation is missing, verify that the installation used Windows XML or Ubuntu Autoinstall, that reporting is enabled under [System → Network](/network) → **After installation**, and that the installed OS can reach the OMB HTTP address. Reporting is enabled by default.

## Machine inventory (`/machines` and `/events/machines/{id}`)

[Machines](/machines) stores known workstations (`machines` table) under [Machine list](/machines) and 3–5 byte MAC prefix rules (`mac_prefix_rules`, supporting multiple prefixes per rule) under [MAC prefix rules](/machine-rules).

- **Hardware identity (`machine_key`):** each machine is identified in priority order `SMBIOS UUID → SMBIOS serial → MAC`. When a laptop boots through different USB-Ethernet adapters or docks, all of its MAC addresses stay on a single card (`+N MAC`); when one adapter is shared across multiple machines, a **shared MAC** indicator and neighbor warnings appear on L2 settings (UEFI driver override and DHCP ignore).
- **Machine list table (`/machines`):** displays the attention status dot column on the left, machine name/model, **Processor** (sortable column shown when `OMBReport` is active), last boot, and actions. Includes **Needs attention** (`?attn=1`) and **Local disk** filters, live search (covering all MACs, CPU, RAM, disks, GPU, BIOS, motherboard, and OS), and CSV import/export (import previews expire after 30 minutes and match by UUID; CSV exports include 4 read-only hardware columns).
- **Machine card (`/events/machines/{id}`):** shows manufacturer, model, serial number, the **MAC addresses** section, the **Hardware** specification block (CPU, RAM with DDR type and DIMMs, disks with S.M.A.R.T. health, GPU with VRAM, BIOS, motherboard, OS edition/build, Secure Boot and TPM, battery wear, network adapters), the effective driver rule, and switchable **Boot history** (including live WinPE steps for each OS driver pack) and **Report history** tabs.
- **Extended installation report (`OMBReport`):** after the first boot of Windows or Ubuntu with automatic reporting enabled, OMB stores a structured snapshot. Under **Report history**, switch between past installations and inspect **Hardware**, **Installed OEM drivers** (with status, DISM attempt table, and expandable `omb-drivers.log`), **Problem devices**, **Software & files**, and `setuperr.log`, or download the report as JSON.
- **“Needs attention” marker:** if a new report detects hardware drift (“before → after”), problem PnP devices, `setuperr.log` errors, software deployment errors, S.M.A.R.T. warnings/failures, battery health below the configured threshold, or Secure Boot disabled, a badge appears on **Machines** in the top bar, a status dot appears in the table, and a banner with details and an **Acknowledge** button appears on the machine card. Configure enabled checks and the battery threshold (`10–95%`, default `80%`) under [System → Network](/network#tab-after).

## Logs (`/events`) — four tabs

| Tab | What it stores |
| --- | --- |
| **Machines** | Summary feed of recent boot activity per machine |
| **HTTP requests** | `omb-boot` events (`hello`, `menu`, `choice`, asset downloads) with 50-row server-side pagination |
| **DHCP and TFTP** | `omb-dnsmasq` events (IP leases, TFTP transfers), refreshed via the agent's cursor cache |
| **System events** | System incidents (`system_events`): unavailable services, storage mount failures, auth errors. Tracked as **Active** or **✓ Resolved** (`resolved_at`) |

Auto-cleanup retention and manual log clearing are grouped under “Log settings” in the `/events` header. Manual clearing affects the three network tabs only (“Machines”, “HTTP requests”, “DHCP and TFTP”); resolved system events are cleared separately via their dedicated button.

## Background operations

The **Operations** button on the right side of the top bar is the unified tracker for all long-running and background tasks in OMB: menu publishing and rollback, network apply, WinPE and profile preparation, ISO/WIM inspection, background URL downloads, SHA-256 indexing, storage recovery and rescanning, ISO migration between storages, driver imports, batch deletions, and browser file uploads.

- Running tasks appear at the top with live progress and cancellation where supported.
- Completed tasks and errors remain in history with completion date/time in the server's time zone and duration; finished entries can be dismissed per browser.

## Navigation badges, live refresh, and `⌘K` search

- **Problem badges:** the background `SystemEventMonitor` checks every 15 s for active system incidents, unavailable storages, and running migrations. A red or amber dot appears in the top bar, and a numeric pill appears on the relevant sub-tab.
- **Background live refresh:** tables on `/images`, `/installations`, and `/storages` refresh seamlessly every 15 s without full page reloads (pausing when the tab is hidden, a dialog is open, or a search field has focus).
- **Global search `⌘K` (or `Ctrl K`, or `/`).** Searches all MAC addresses and machine hardware (CPU, RAM, disks, GPU, BIOS, motherboard, OS), machine names, MAC rules, boots, images, installation scripts, post-scripts, software & file packages, SHA-256 checksums, WinPE and OS driver packs, authors, users, panel sections, and Wiki articles.

## Audit log (`/audit`) and server resources (`/system`)

- [System → Audit](/audit) (available to `admin`) records all system changes: menu publications, logins and password/2FA resets, network and storage changes, ISO migrations, and integration settings.
- [System → Overview](/system) displays CPU usage, RAM (split into processes and image disk cache), live network interface throughput (read from `/proc` with no external agents), uptime, service states, current OMB release and channel (`stable`/`dev`), PXE network summary, server time, and storage usage.
