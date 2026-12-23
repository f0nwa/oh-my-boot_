---
slug: pxe-network-and-drivers
section: infra
order: 20
title: PXE Network and UEFI Driver Settings
summary: Full DHCP vs Proxy DHCP modes, choosing between ipxe.efi and snponly.efi, MAC/OUI rule precedence, and safe zero-downtime reloads.
keywords: [network, dhcp, proxy dhcp, dnsmasq, snponly, ipxe.efi, mac, oui, sighup, tftp]
---

Go to [System → Network](/network). The **Network boot scenario** panel on the right shows which loader the client will receive with the current settings.

## DHCP modes

| Mode | When to use | How it works |
| --- | --- | --- |
| **Full DHCP** (`full`) | Isolated lab or dedicated deployment VLAN with no other DHCP server | `omb-dnsmasq` assigns IP addresses from the configured pool, subnet mask/gateway, and PXE options |
| **Proxy DHCP** (`proxy`) | Corporate network where a router or Windows DHCP already assigns IP addresses | DHCP pool fields are dimmed and disabled; `omb-dnsmasq` replies to PXE requests only (UDP `4011`) |

Before applying changes, OMB opens a confirmation preview at `/network/preview`, highlighting modified rows with an amber marker and a “changed” badge. On apply, `omb-agent` validates the new config with `dnsmasq --test` and rolls back on any error. The **“Version history”** button in the `/network` header keeps up to 20 network configuration snapshots (`network_config_revisions`) with parameter comparison and rollback.

Under **Access & endpoints**, keep `/srv/omb/tftp` as the TFTP directory unless your configuration requires a subdirectory. OMB accepts this path and its subdirectories.

## Choosing the UEFI network driver: `ipxe.efi` vs `snponly.efi`

Under UEFI, iPXE can drive the network adapter in two ways:

- **Built-in drivers (`ipxe.efi`)** — classic mode using iPXE's native NIC drivers. Works well on most desktops and VMs.
- **Firmware driver (`snponly.efi`)** — uses the UEFI firmware's own network stack (SNP). Recommended for modern laptops, USB-C docks, and NICs not yet supported by `ipxe.efi`.

### Driver rule precedence

| What to change | Where to configure it |
| --- | --- |
| One machine | Open [Machines → Machine list](/machines), select the machine, and click the **Network driver** row (`✎`) on its card to expand the inline selector. Add or save the machine first if it is missing from the list. |
| A group of machines or a shared adapter | Open [Machines → MAC prefix rules](/machine-rules) → **Add a rule**. Enter one or more prefixes, one per line or separated by commas. Use the first **3–6 bytes of each MAC address** (for example `bc:24:11`, `bc:24:11:52`, or a full 6-byte MAC), select a driver, and optionally enable **Shared adapter** (for USB-Ethernet dongles and docking stations; you can also create this rule in one click from the machine card via `☰ → Management → Mark as shared adapter…`). |
| The default for all machines | Open [System → Network](/network) → **Bootloader & WinPE** and change **Default UEFI driver**. Review and apply the configuration. |

OMB checks the machine's explicit choice first, then the longest matching prefix among rules with a driver, then the network default. A rule set to **inherit** skips driver selection. Clicking the **Network driver** row on the machine card expands a compact selector whose first option shows the inherited driver; select it and click **Save** to remove the override. When a MAC matches a **shared adapter** rule, its driver is managed from that rule.

The **Network driver** row shows the effective driver and its source. When a rule supplies the driver, its name opens the rule. OMB reports a conflict if two rules use the same prefix. In the rule editor, **Save** becomes available when a field changes.

## Opening the UEFI menu without a second DHCP (`autoexec.ipxe`)

A UEFI client first tries to open the menu using the IP settings obtained by the firmware. OMB generates `ipxeboot/x86_64-sb/autoexec.ipxe` for both DHCP modes and both UEFI drivers.

If the first request fails, iPXE falls back to DHCP (`autoboot`). If the menu is still unreachable, a prompt appears. Press any key within 10 seconds to open the iPXE shell. After the timeout, the client reboots. An intentional exit to the local disk returns control directly to the firmware.

**How to check.** Boot a machine over PXE and open [Activity](/). **iPXE reused firmware network settings** means the client requested `autoexec.ipxe`. The next menu step confirms that the menu opened. If it did not open, check the message on the client and the menu URL under **Access & endpoints**.

## “After installation” tab (`/network#tab-after`) and machine monitoring

The **After installation** tab controls post-install boot behavior and the **“Needs attention”** policy:

- **Reinstall protection:** pause before local disk boot and automatic return-to-menu window (`5–1440` min, default `60` min; manual local-boot marks on a machine card do not expire).
- **UEFI boot order:** “Set disk first in UEFI boot order” moves the installed OS disk ahead of PXE after setup.
- **Automatic post-install report (`OMBReport`):** enabled by default; required for hardware inventory, the **Processor** column on `/machines`, attention checks, and [Software & files](/wiki/post-scripts-and-software) delivery.
- **Machine monitoring policy (“Needs attention”):** independent toggles for hardware drift (“before → after”, including battery `S/N` changes), problem PnP devices and `setuperr.log` errors, software deployment errors, disk health (S.M.A.R.T.), Secure Boot disabled, and **battery wear** with a configurable threshold (`10–95%`, default `80%`). Saving the policy takes effect immediately without restarting `dnsmasq`.

## Network ports and firewall

On a clean Ubuntu Server installation, UFW is disabled by default so ports open automatically when OMB services start. If UFW or an external firewall is active, allow the ports below (you can check UFW status with `sudo omb status`):

| Segment | Port | Protocol | Purpose | Requirement |
| --- | --- | --- | --- | --- |
| **Management** | `443` *(default; configurable, e.g. `8443`)* | TCP | HTTPS web control panel (`omb-control`) | Required |
| **Management** | `2022` | TCP | Built-in SFTP server for ISO and OS driver uploads | Optional |
| **Management** | `445` | TCP | Samba `[iso]`, `[os-drivers]`, `[software]` shares | Optional |
| **PXE** | `67` | UDP | DHCP (`omb-dnsmasq`) | Required for PXE |
| **PXE** | `4011` | UDP | Proxy DHCP (`omb-dnsmasq`) | Required for Proxy DHCP |
| **PXE** | `69` | UDP | TFTP — stage-1 iPXE / shim bootloaders | Required for PXE |
| **PXE** | `8080` | TCP | iPXE boot menu and HTTP delivery of WinPE / ISO files (`omb-boot`) | Required for PXE |
| **PXE** | `445` | TCP | Samba `[ombwinpe]` share (Windows and Strelec installation media) | Required for Windows/Strelec |
| **Outbound** | `445` | TCP | External SMB storage (NAS) | Optional |
| **Outbound** | `2049` | TCP | External NFSv4.1 storage (NAS) | Optional |
| **Outbound** | `389`, `636` | TCP | Active Directory / LDAP (LDAPS) | Optional |
| **Outbound** | `443` | TCP | Keycloak (OIDC), Exchange Web Services (EWS, HTTPS), and external Device API connector (`omb.device.v1`) | Optional |
| **Outbound** | `587`, `465`, `25` | TCP | SMTP server (`STARTTLS` / Implicit TLS / `plain` relay) for mail notifications | Optional |
| **Outbound** | `123` | UDP | NTP time synchronization | Optional |
