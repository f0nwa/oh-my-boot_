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

## Machine inventory (`/machines` and `/events/machines/{mac}`)

[Machines](/machines) stores known workstations (`machines` table) under [Machine list](/machines) and 3–5 byte MAC prefix rules (`mac_prefix_rules`) under [MAC prefix rules](/machine-rules).

- Each machine can be given a readable name, a note, and an individual UEFI network driver (`ipxe.efi` or `snponly.efi`).
- In the machine list, choose **Import CSV**, review the changes, and click **Apply**. The preview expires after 30 minutes. Upload the file again if it expires. You can also export the full list as CSV.
- An individual machine card (`/events/machines/{mac}`) displays SMBIOS manufacturer/model, the effective driver rule, and a targeted history of its HTTP and DHCP events.
- After the first Windows boot with automatic reporting (`OMBReport`) enabled, a **Latest OS installation report** card appears beneath the machine summary showing problem PnP devices, installed OEM drivers, and `setuperr.log` status. Detailed tabs (“Problem devices”, “Installed OEM drivers”, `setuperr.log`) open in a modal dialog with a JSON download button.

## Logs (`/events`) — four tabs

| Tab | What it stores |
| --- | --- |
| **Machines** | Summary feed of recent boot activity per machine |
| **HTTP requests** | `omb-boot` events (`hello`, `menu`, `choice`, asset downloads) with 50-row server-side pagination |
| **DHCP and TFTP** | `omb-dnsmasq` events (IP leases, TFTP transfers), refreshed via the agent's cursor cache |
| **System events** | System incidents (`system_events`): unavailable services, storage mount failures, auth errors. Tracked as **Active** or **✓ Resolved** (`resolved_at`) |

Auto-cleanup retention and manual log clearing are grouped under “Log settings” in the `/events` header. Manual clearing affects the three network tabs only (“Machines”, “HTTP requests”, “DHCP and TFTP”); resolved system events are cleared separately via their dedicated button.

## Background operations

Open **Operations** in the top bar after publishing the menu, applying network settings, or preparing an image. History shows the completion date and time in the server's time zone alongside the duration. Older records without a completion timestamp omit it.

## Navigation badges, live refresh, and `⌘K` search

- **Problem badges:** the background `SystemEventMonitor` checks every 15 s for active system incidents, unavailable storages, and running migrations. A red or amber dot appears in the top bar, and a numeric pill appears on the relevant sub-tab.
- **Background live refresh:** tables on `/images`, `/installations`, and `/storages` refresh seamlessly every 15 s without full page reloads (pausing when the tab is hidden, a dialog is open, or a search field has focus).
- **Global search `⌘K` (or `Ctrl K`, or `/`).** Searches MAC addresses, machine names, boots, images, installation scripts, SHA-256 checksums, driver package names and descriptions, authors, users, panel sections, and Wiki articles.

## Audit log (`/audit`) and server resources (`/system`)

- [System → Audit](/audit) (available to `admin`) records all system changes: menu publications, logins and password/2FA resets, network and storage changes, ISO migrations, and integration settings.
- [System → Overview](/system) displays CPU usage, RAM (split into processes and image disk cache), live network interface throughput (read from `/proc` with no external agents), uptime, service states, current OMB release and channel (`stable`/`dev`), PXE network summary, server time, and storage usage.
