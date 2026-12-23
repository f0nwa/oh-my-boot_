---
slug: services-and-databases
section: architecture
order: 10
title: Services, Unix Sockets, and Databases
summary: "How OMB is built internally: seven systemd units, privilege separation, local Unix sockets, and three isolated PostgreSQL databases."
keywords: [architecture, systemd, postgresql, sockets, omb-control, omb-boot, omb-images, omb-agent, dnsmasq]
---

OMB runs on a single Ubuntu Server host with no containers and no external message brokers. The system is split into least-privilege services so the web interface never performs privileged operations directly.

## systemd services

| Service | System account | Entry point | Responsibility |
| --- | --- | --- | --- |
| `omb-control.service` | `omb-control` (`CAP_NET_BIND_SERVICE`) | HTTPS `:443` (or `:8443`), SFTP `:2022` | Web panel, users, 2FA, AD/LDAP, Keycloak, menu draft, audit log, embedded Wiki, SFTP (`/iso`, `/os-drivers`), background workers for email notifications (`MailNotifier`, EWS/SMTP) and device API connector (`DeviceSyncWorker`, `omb.device.v1`) |
| `omb-boot.service` | `omb-boot` | HTTP `:8080` | Serves `menu.ipxe`, assets, Autoinstall, Linux (`/assets/linux/...`, `/assets/linux-repo/...`, `/boot/linux/...`, `/boot/linux-postinstall.sh`), Memtest86+ (`/assets/memtest/...`), and software packages (`/boot/software/...`), dynamic OS driver (`offlineServicing` / `X:\omb-drv.cmd`) & `OMBReport` injection, script and OS driver usage stats, boot log, maintenance mode |
| `omb-images.service` | `omb-images` | Unix socket | ISO and local folder (`local_dir`) catalog, periodic rescan, streaming uploads (up to 32 GiB), ISO migration, SHA-256 indexing |
| `omb-agent.service` | `root` (`ProtectSystem=strict`) | Unix socket | The only privileged runtime service: `dnsmasq` & `autoexec.ipxe`, SMB/NFS/local mounts, `boot.wim` builds, Linux ISO preparation & RO loop mounts under `/mnt/omb-linux/<id>` and `/srv/omb/tftp/linux-sources/`, Memtest86+ extraction, `.inf` operations in `/var/lib/omb/os-drivers` and `/var/lib/omb/software`, Secure Boot signing, Samba (`omb-custom.d`), HTTPS port switching, NAT, NTP |
| `omb-dnsmasq.service` | `dnsmasq` | UDP `67`, `69`, `4011` | Full DHCP or Proxy DHCP, TFTP delivery (`autoexec.ipxe`, loaders), and per-MAC driver rules |
| `omb-winiso@.service` | `root` (oneshot) | Triggered by agent | Prepares and mounts (`mount -o loop,ro`) Windows/Strelec ISOs under `/mnt/omb-iso/profiles/<id>` |
| `omb-update.service` + `.socket` | `root` | `/run/omb-update/update.sock` | Installs signed offline updates uploaded via the web UI with rollback |

Alongside the OMB units, the server runs system `postgresql` and `smbd` (Samba serves the read-only boot share `[ombwinpe]`, plus `[iso]`, `[os-drivers]`, `[software]`, and custom `/etc/samba/omb-custom.d/*.conf` shares).

> [!IMPORTANT]
> Stopping `omb-control` does not interrupt network booting: serving the published menu and images to clients is handled by `omb-boot`, `omb-dnsmasq`, and `smbd`.

## Internal communication over Unix sockets

Services communicate over HTTP via local Unix sockets without exposing extra TCP ports:

| Socket | Owner | Callers and purpose |
| --- | --- | --- |
| `/run/omb/agent.sock` | `omb-agent` | `omb-control` and `omb-images` — network config, SMB/NFS/local mounts, WinPE builds, `os-drivers`, Samba, HTTPS port, NTP, session metrics |
| `/run/omb-boot/control.sock` | `omb-boot` | `omb-control` — publishing/rolling back `menu.ipxe`, software and Linux policies, HTTP boot logs, `local_boot`, `OMBReport` reads, and `/os-drivers/stats`, `/answers/stats` statistics |
| `/run/omb-images/images.sock` | `omb-images` | `omb-control` — storage and ISO catalog, scans, uploads, deletions, and migrations |
| `/run/omb-update/update.sock` | `omb-update.socket` | `omb-control` — triggering offline updates from the web UI |

## Three isolated PostgreSQL databases

All databases connect locally using peer authentication, with no database passwords in environment files:

1. **`omb_control`** (role `omb-control`) — users, sessions, password policy, TOTP 2FA and trusted browsers, AD/LDAP and Keycloak integrations, email connector (`mail_connector_config`, `mail_deliveries`) and device API connector (`device_api_config`, `device_api_outbox`), menu draft and versions, boots and their revision history, Windows profiles, custom WinPE, Ubuntu, Linux (`linux_sources`, `linux_answers`, `linux_installation_options`), and Memtest86+ (`memtest_sources`, `memtest_installation_options`) sources, answer files, post-scripts library (`post_scripts`, `post_script_sync_batches`) and unified script revision history (`script_revisions`), software and bundle repository (`software_packages`, `software_bundles`, `software_bundle_packages`, `installation_software_items`), WinPE drivers and OS driver packs (`windows_os_driver_packs`), Secure Boot certificates (`secure_boot_certs`), machine inventory (`machines`, `machine_macs`, `mac_overrides`, `machine_hardware_changes`, attention policy), MAC prefix rules and network config snapshots (`network_config_revisions`), maintenance locks, system events, file server settings, and audit log.
2. **`omb_images`** (role `omb-images`, 3 tables) — connected storages (`storages`: `local`, `local_dir`, `smb`, `nfs`), discovered image files (`images`), and background task schedule (`catalog_settings`).
3. **`omb_boot`** (role `omb-boot`) — client boot event log (`boot_events`), local-disk boot marks (`machine_local_boot`), single-use report tokens (`install_report_tokens`), structured first-boot installation reports (`install_reports`), and usage statistics for OS driver packs (`os_driver_pack_stats`) and installation scripts (`answer_script_stats`).

## Command-line utilities

In addition to the services, the `.deb` package ships CLI tools in `/usr/bin/` (or `/usr/local/bin/` when built manually from source):

- `omb` — main CLI (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`).
- `omb-setup` — initial setup wizard (HTTPS port, `--data-dir`, databases, and initial administrator).
- `omb-controlctl` — create administrator (`create-admin`), reset password (`reset-password`), and reset 2FA (`reset-2fa`).
- `omb-agentctl`, `omb-imagesctl`, `omb-winiso-prepare` — diagnostic and profile preparation helpers.

## Quick health check

```bash
systemctl is-active omb-control omb-boot omb-images omb-agent omb-dnsmasq postgresql smbd
ss -xl | grep /run/omb
```
