---
slug: server-paths
section: architecture
order: 30
title: Server Directories and Ports
summary: Where configurations, encryption keys, ISO images, TFTP boot assets, and logs live on the server, and which network ports OMB uses.
keywords: [paths, directories, ports, /etc/omb, /srv/omb, /var/lib, /mnt, firewall]
---

Reference map of the OMB server filesystem layout and network ports for administration, backups, and firewall configuration.

## Core server directories

| Path | Purpose | Written by |
| --- | --- | --- |
| `/usr/bin/omb*` | OMB service binaries and CLI utilities (`/usr/local/bin/omb-*` for manual builds) | `omb` package (`.deb`) |
| `/usr/lib/systemd/system/omb-*.service` | OMB systemd unit files | `omb` package (`.deb`) |
| `/usr/share/omb/` | `windows-profiles/` templates and `release.json` release metadata | `omb` package (`.deb`) |
| `/etc/omb/` | Service configs (`boot.env`, `control.env`, `images.env`, `dnsmasq.conf`), encryption key `secrets.key` (`0600`), `omb-iso-password`, `samba-usermap.conf`, `smb/` and `nfs/` credentials, `windows-profiles/omb-setup.cmd.in` template | Administrator / `omb-agent` |
| `/var/lib/omb/` | Unified traversable root for OMB state directories (`root:root 0755`) | `omb` package (`.deb`) |
| `/var/lib/omb/agent/` | Network state, WinPE driver packages (`drivers/`), Secure Boot certificates (`secure-boot/`) (`root:omb-control 0750`) | `omb-agent` |
| `/var/lib/omb/control/` | Web panel TLS certificate and private key (`control.crt`, `control.key` `0600`, `omb-control:omb-control 0700`) | Administrator |
| `/var/lib/omb/boot/` | Published `menu.ipxe`, `access.json`, `maintenance.json`, `after-install.json`, `os-drivers-policy.json`, `software-policy.json`, `linux-installations.json`, `journal.json` (`omb-boot:omb-control 0750`) | `omb-boot` |
| `/var/lib/omb/dhcp/hosts` | Per-MAC/OUI UEFI driver rules and `<mac>,ignore` entries (`root:omb-control 0755`) | `omb-agent` |
| `/var/lib/omb/images/iso/` | Local ISO storage — root for SMB `[iso]` share and SFTP `/iso` (`root:omb-images 2770`) | `omb-images`, `omb-control`, `smbd` |
| `/var/lib/omb/os-drivers/` | Windows OS driver packs by model (`_common`, `<slug>`) — root for SMB `[os-drivers]` and SFTP `/os-drivers` (`root:omb-images 2775`) | `omb-agent`, `omb-control`, `smbd` |
| `/var/lib/omb/software/` | Post-install software and files repository (`<slug>/`) — root for SMB `[software]` (`root:omb-images 2775`) | `omb-agent`, `omb-control`, `smbd` |
| `/var/lib/omb/deployment/` | Package deployment state: `COMMIT`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `current.deb` (`root:root 0755`) | `offline-deploy.sh` |
| `/var/lib/omb/ubuntu-registry/` | Verified Ubuntu source registry (`root:root 0755`) | `omb-agent` |
| `/var/lib/omb/update/` | Staging directory for web-triggered offline updates (`root:root 0700`) | `omb-update` |
| `/srv/omb/tftp/` | TFTP and HTTP asset root (`root:root 0755`): `ipxeboot/` (incl. `autoexec.ipxe`), `windows/wimboot`, `windows-profiles/`, `windows-answers/`, `windows-driver-wims/`, `ubuntu-sources/`, `ubuntu-autoinstall/`, `memtest/`, `linux-sources/`, `linux-shim/` | `omb-agent`, `omb-boot` |
| `/var/lib/omb/windows-driver-configs/` | WinPE configurations for Windows and Strelec (`root:omb-control 0750`). `omb-boot` serves `omb-setup.cmd` over HTTP on the PXE subnet | `omb-agent` |
| `/mnt/omb-smb/<key>`, `/mnt/omb-nfs/<key>`, `/mnt/omb-local/<key>` | Mount points for network storages (`*-upload/<key>` for write access) and local host folders | `omb-agent` |
| `/mnt/omb-iso/profiles/<id>`, `/mnt/omb-iso/profiles/os-drivers`, and `/mnt/omb-linux/<id>` | Read-only loopback mounts of Windows/Strelec ISOs (`omb-winiso@`), RO bind-mount of OS drivers (`systemd`) for `[ombwinpe]`, and RO loop mounts of Linux ISOs for `/assets/linux-repo/` | `omb-winiso@`, `omb-agent`, `systemd` |
| `/var/backups/omb/` | Pre-update backups (binaries, configs, DB dumps) | `offline-deploy.sh` |

> [!WARNING]
> `/etc/omb/secrets.key` (32 bytes / 64 hex chars, mode `0600 omb-control:omb-control`) encrypts AD/LDAP and Keycloak secrets, Secure Boot certificate private keys, email connector (EWS/SMTP) secrets, device API connector tokens and HMAC secrets, plus 2FA TOTP keys (AES-256-GCM). Always include `/etc/omb/` in backups — losing this key requires re-entering integration credentials, re-importing or regenerating Secure Boot keys, and resetting user 2FA.

## Network ports

| Port & protocol | Service | Who needs access |
| --- | --- | --- |
| TCP `443` / `8443` (configurable) | `omb-control` | Management network — admin and operator web panel (HTTPS); configurable on **System → Overview** (“Services” card) or `/etc/omb/control.env` |
| TCP `8080` | `omb-boot` | PXE boot network — serves `menu.ipxe`, assets, `boot.wim`, Ubuntu ISOs, Autoinstall, Linux (`/assets/linux*`, `/boot/linux/*`), Memtest86+, and `/boot/software/*` |
| UDP `67` | `omb-dnsmasq` | PXE boot network — DHCP server (Full DHCP mode) |
| UDP `4011` | `omb-dnsmasq` | PXE boot network — Proxy DHCP |
| UDP `69` | `omb-dnsmasq` | PXE boot network — TFTP (`undionly.kpxe`, `ipxe-shim.efi`, `ipxe.efi`, `snponly.efi`) |
| TCP `445` | `smbd` | PXE boot network for RO share `[ombwinpe]` (restricted by `hosts allow`) and management network for `[iso]`, `[os-drivers]`, and `[software]` shares (if enabled) |
| TCP `2022` (configurable) | `omb-control` | Management network — built-in SFTPv3 server for ISO uploads (if enabled) |

## `omb-agent.service` sandboxing

`omb-agent` runs as `root` but is sandboxed by systemd `ProtectSystem=strict` with an explicit writable allowlist (`ReadWritePaths`). On manual deployments, `/etc/omb`, `/etc/omb/winiso`, `/mnt/omb-smb`, `/mnt/omb-smb-upload`, `/mnt/omb-local`, `/mnt/omb-iso/profiles`, `/mnt/omb-linux`, `/srv/omb/tftp/linux-sources`, and `/srv/omb/tftp/windows-*` subdirectories must exist before starting the agent. When installing via the `.deb` package, they are created automatically.

## Moving data to another disk and local folders

When the system disk is small, OMB's heavy directories (`iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) can be placed on a separate mounted disk (for example, `/data/omb`) via managed systemd bind-mount units:

- **During initial setup:** `omb-setup` automatically offers detected non-root mounted partitions (or pass `--data-dir /data/omb`).
- **On an existing server or OVA/QCOW2:** run `sudo omb relocate-data /data/omb`. The command checks free space, stops OMB services, copies and verifies the data, enables bind-mount units with `RequiresMountsFor=`, and rolls back on failure. Previous data is kept until `sudo omb relocate-data --cleanup-old`; check status with `omb relocate-data --status`.
- **Additional local folders:** on **Library → Storages** (`/storages`), choose **Connect storage ▾ → Local folder** to attach any mounted host directory (bind-mounted under `/mnt/omb-local/<key>` without restarting services, with automatic `ro`/`rw` detection). Removing the storage never deletes the underlying host files.

## Custom Samba shares (`/etc/samba/omb-custom.d/`)

`/etc/samba/smb.conf` is managed by `omb-agent`. To add custom Samba shares that persist across updates and network changes:

- Place a `*.conf` file in `/etc/samba/omb-custom.d/` (for example, `10-win.conf`) and apply it with `sudo omb samba-reload`.
- `[global]`, `[ombwinpe]`, `[ombisos]`, `[iso]`, `[os-drivers]`, `[software]` sections and nested `include` directives are disallowed in custom files so the internal `[ombwinpe]` PXE share stays isolated to the PXE subnet.
- When custom files are present, `omb-agent` automatically listens on the management IP as well, validates each file with `testparm -s`, and skips invalid files with warnings without breaking `smbd`.
