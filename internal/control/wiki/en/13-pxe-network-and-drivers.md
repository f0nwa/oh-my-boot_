---
slug: pxe-network-and-drivers
section: infra
order: 20
title: PXE Network and UEFI Driver Settings
summary: Full DHCP vs Proxy DHCP modes, choosing between ipxe.efi and snponly.efi, MAC/OUI rule precedence, and safe zero-downtime reloads.
keywords: [network, dhcp, proxy dhcp, dnsmasq, snponly, ipxe.efi, mac, oui, sighup, tftp]
---

All PXE network parameters are configured under [System → Network](/network). The form is organized into four sections inside a single card, with a sticky **“Network boot scenario”** panel on the right showing in real time which file clients will receive and which options are active.

## DHCP modes

| Mode | When to use | How it works |
| --- | --- | --- |
| **Full DHCP** (`full`) | Isolated lab or dedicated deployment VLAN with no other DHCP server | `omb-dnsmasq` assigns IP addresses from the configured pool, subnet mask/gateway, and PXE options |
| **Proxy DHCP** (`proxy`) | Corporate network where a router or Windows DHCP already assigns IP addresses | DHCP pool fields are dimmed and disabled; `omb-dnsmasq` replies to PXE requests only (UDP `4011`) |

Before applying changes, OMB opens a confirmation preview at `/network/preview`, highlighting modified rows with an amber marker and a “changed” badge. On apply, `omb-agent` validates the new config with `dnsmasq --test` and rolls back on any error.

## Choosing the UEFI network driver: `ipxe.efi` vs `snponly.efi`

Under UEFI, iPXE can drive the network adapter in two ways:

- **Built-in drivers (`ipxe.efi`)** — classic mode using iPXE's native NIC drivers. Works well on most desktops and VMs.
- **Firmware driver (`snponly.efi`)** — uses the UEFI firmware's own network stack (SNP). Recommended for modern laptops, USB-C docks, and NICs not yet supported by `ipxe.efi`.

### Driver rule precedence

Driver selection works at three levels (the most specific non-empty rule wins):

1. **Individual machine** — configured on `/events/machines/{mac}` or in [Machines → Machine list](/machines).
2. **MAC prefix rule (OUI, 3–5 bytes)** — configured in [Machines → MAC prefix rules](/machine-rules) for an entire hardware line or dock family (when multiple prefixes match, the longest prefix wins).
3. **Global default driver** — configured under [System → Network](/network).

> [!NOTE]
> Per-machine and MAC-prefix rules are written to `/var/lib/omb-dhcp/hosts` and applied by sending `SIGHUP` to `omb-dnsmasq` — without restarting the service or dropping active DHCP/TFTP sessions.

## Opening the UEFI menu without a second DHCP (`autoexec.ipxe`)

For all UEFI clients, `omb-agent` automatically generates `ipxeboot/x86_64-sb/autoexec.ipxe` in the TFTP directory. It is always active—with no separate toggle—in both **Full DHCP** and **Proxy DHCP** modes and for both drivers (`ipxe.efi` and `snponly.efi`).

UEFI client boot sequence:

1. iPXE fetches `autoexec.ipxe` over TFTP from the OMB server, waits for link-up (`iflinkwait --timeout 5000`), and opens the HTTP menu using the IP address already obtained by UEFI firmware, skipping a second DHCP cycle. This speeds up boot and avoids second-DHCP failures after a warm reboot from Windows Setup (preventing Dell laptops from falling into SupportAssist OS Recovery).
2. If the menu cannot be reached with firmware network settings, iPXE falls back to ordinary DHCP via `autoboot`.
3. If the menu remains unreachable after the fallback, a 10-second prompt appears: pressing any key opens the iPXE shell, otherwise the machine reboots.
4. Intentional local-disk exits (`exit 1` under UEFI) return control to firmware immediately without running `autoboot` or rebooting.

## Network ports and firewall

On a clean Ubuntu Server installation, UFW is disabled by default so ports open automatically when OMB services start. If UFW or an external firewall is active, allow the ports below (you can check UFW status with `sudo omb status`):

| Segment | Port | Protocol | Purpose | Requirement |
| --- | --- | --- | --- | --- |
| **Management** | `8443` | TCP | HTTPS web control panel (`omb-control`) | Required |
| **Management** | `2022` | TCP | Built-in SFTP server for ISO uploads | Optional |
| **Management** | `445` | TCP | Samba `[iso]` share for ISO uploads | Optional |
| **PXE** | `67` | UDP | DHCP (`omb-dnsmasq`) | Required for PXE |
| **PXE** | `4011` | UDP | Proxy DHCP (`omb-dnsmasq`) | Required for Proxy DHCP |
| **PXE** | `69` | UDP | TFTP — stage-1 iPXE / shim bootloaders | Required for PXE |
| **PXE** | `8080` | TCP | iPXE boot menu and HTTP delivery of WinPE / ISO files (`omb-boot`) | Required for PXE |
| **PXE** | `445` | TCP | Samba `[ombwinpe]` share (Windows and Strelec installation media) | Required for Windows/Strelec |
| **Outbound** | `445` | TCP | External SMB storage (NAS) | Optional |
| **Outbound** | `2049` | TCP | External NFSv4.1 storage (NAS) | Optional |
| **Outbound** | `389`, `636` | TCP | Active Directory / LDAP (LDAPS) | Optional |
| **Outbound** | `443` | TCP | Keycloak (OIDC) | Optional |
| **Outbound** | `123` | UDP | NTP time synchronization | Optional |
