<p align="right">
  <a href="README.md">Русский</a> · <strong>English</strong>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/hero-en-dark.svg">
    <img src="docs/images/readme/hero-en-light.svg" width="100%" alt="oh my boot_ — network boot, OS deployment, and machine maintenance from an HTTPS control panel">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/releases"><img src="https://img.shields.io/github/v/release/f0nwa/oh-my-boot_?logo=github&color=F2A93B" alt="Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/f0nwa/oh-my-boot_?logo=go&logoColor=white" alt="Go version"></a>
  <a href="docs/en/installation.md"><img src="https://img.shields.io/badge/platform-Ubuntu%2024.04%20%7C%2026.04-E95420?logo=ubuntu&logoColor=white" alt="Platform Ubuntu 24.04 / 26.04"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://img.shields.io/badge/linted-shellcheck-E6B800?logo=gnu-bash&logoColor=white" alt="ShellCheck"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/f0nwa/oh-my-boot_?color=2F81F7" alt="MIT License"></a>
  <a href="https://boosty.to/fonwa"><img src="https://img.shields.io/badge/Boosty-Support-F15F2C?logo=boosty&logoColor=white" alt="Support on Boosty"></a>
</p>

**oh my boot_ (OMB)** is a Linux network boot (PXE) server that serves a boot menu for BIOS and UEFI machines (including UEFI Secure Boot through signed `shim` + iPXE) and manages its contents from an HTTPS control panel: ISO libraries, Windows, Ubuntu, Debian, RHEL-family, and Russian Linux installers (RED OS, Astra Linux, ALT Linux), service WinPE and Live Linux environments, answer files, WinPE & OS drivers, and a log of every machine that booted. It works both on connected networks and in fully air-gapped environments.

---

## Table of Contents

- [Web Panel & Boot Menu](#web-panel--boot-menu)
- [Features](#features)
- [How It Works](#how-it-works)
- [Installation](#installation)
  - [Requirements & Ports](#requirements--ports)
  - [Install Methods](#install-methods)
  - [First Sign-In & `omb` CLI](#first-sign-in--omb-cli)
- [Documentation](#documentation)
- [Tested So Far](#tested-so-far)
- [Development & Verification](#development--verification)
- [Support the Project](#support-the-project)
- [License](#license)

---

## Web Panel & Boot Menu

The HTTPS web control panel (`omb-control`, port `443` by default, configurable) uses an instrument-console design with light and dark themes, English and Russian UI, and a built-in knowledge base (`/wiki`):

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/panel-en-dark.svg">
    <img src="docs/images/readme/panel-en-light.svg" width="100%" alt="oh my boot_ web control panel showing active PXE clients, menu draft bar, and service status">
  </picture>
</p>

Real iPXE boot menu screenshot on a test virtual machine:

<p align="center">
  <img src="docs/brand/stage-3/1-text-title.png" width="560" alt="The oh my boot_ boot menu in iPXE on a test VM">
</p>

---

## Features

- **Draft-based boot menu with rollback:** unified Legacy BIOS and UEFI menu, folders, an unpublished draft invisible to clients until published, version history, and snapshot rollback.
- **Image catalog and storage.** ISO, `boot.wim`, and `install.wim` / `.esd` on local, SMB, and NFS storage. Browser uploads, ISO intake over SMB and SFTP, ISO version inspection, bulk actions, automatic scans, image migration, and disk usage reporting.
- **Windows deployment (x64) & OS drivers:** automatic WinPE preparation when saving a boot entry, independent `boot.wim` and `install.wim` / `.esd` overrides, `autounattend.xml` editor with fullscreen CodeMirror 6, WinPE driver packages, and automatic SMBIOS-matched Windows OS driver injection (including `X:\pe.cmd`), `.inf` indexing (`DriverVer`, `SHA-256`, `Hardware ID`), side-by-side folder comparison and deduplication, `.inf` composition management (uploading `ZIP | Folder | Files` into any folder, moving and deleting `.inf` files, auto-disabling empty folders), and applied driver packs shown on the machine card.
- **Post-scripts, software repository & bundles:** shared post-install script library (`/scripts`) for Windows and Ubuntu with controlled syncing into answer files, centralized software & files repository (`/software`, `system` and `user` contexts via Active Setup / XDG autostart), **Software Bundles (`software_bundles`)** with a unified queue and deduplication, plus automatic `/software` delivery in unified Linux pipeline distributions.
- **Ubuntu Autoinstall:** an editor and `user-data` upload with manual partitioning, automatic disk wiping, or disk selection by serial number. [Control panel guide](docs/en/control-installation.md#ubuntu-autoinstall).
- **Unified Linux pipeline (`linux_iso`):** HTTP network install and live boot for four Linux families with zero squashfs/package duplication (read-only loop-mount at `/mnt/omb-linux` + automatic `bootx64.efi` signing with the active OMB UEFI CA):
  - **Debian 12/13 (`bookworm`/`trixie`):** `mini.iso` + local HTTP repository from `DVD-1.iso`/`netinst.iso` or an external mirror, **Preseed** editor with 3 starter templates, revision history, and automatic `OMBReport` + `/software` + `local_boot`;
  - **Service Live Linux:** SystemRescue (`archiso_http_srv`), Clonezilla Live, GParted Live, and Debian Live (HTTP `fetch=` squashfs, `IsService = true`, distro-aware quick `cmdline` flags);
  - **RHEL-family:** Rocky Linux, AlmaLinux, Fedora, CentOS Stream — single ISO (`inst.repo` over HTTP or external mirror), **Kickstart** (`ks.cfg`, 3 starter templates) with automatic `%post` (`OMBReport` + `/software` + `local_boot`);
  - **Russian distributions:** **RED OS** (Anaconda + Kickstart), **Astra Linux 1.7/1.8** (single ISO + Preseed + `OMBReport`/`/software`), and **ALT Linux** (`propagator` HTTP + **Alterator** `autoinstall.scm` editor with 2 starter templates).
- **Service & custom WinPE environments:** network boot for Strelec (`SSTR`) with WinPE drivers and Custom WinPE (as-is) mode for your own `boot.wim` / WinPE ISOs without replacing `winpeshl.ini`.
- **Memtest86+ memory diagnostics (x64):** supports official `mt86plus_*_x86_64.iso` and `mt86plus_*_x86_64.grub.iso` images for both Legacy BIOS and UEFI, one-time extraction of the hybrid binary with no persistent ISO mount, optional kernel command-line parameters (`cmdline`), and automatic `memtest64.efi` signing with the active OMB UEFI CA certificate on menu publish.
- **UEFI Secure Boot & network drivers:** signed `shim 16.1 → iPXE` chain (Microsoft UEFI CA 2011 and 2023), custom OMB Secure Boot certificate with multi-signing under **System → Certificates** (`/certificates`, `omb sb-sign`), and global, per-machine, and MAC-prefix UEFI driver selection (`ipxe.efi` vs `snponly.efi`) without restarting DHCP ([Secure Boot guide](docs/en/secure-boot.md)).
- **Machine inventory & live telemetry:** live **Activity** screen with stage-by-stage progress and a unified Operations Center, hardware machine identity (`SMBIOS UUID → serial → MAC`, `+N MAC`), extended `OMBReport` with hardware inventory (CPU, RAM/DDR, S.M.A.R.T., GPU, BIOS, battery including `S/N`, Secure Boot/TPM), “Needs attention” marker with hardware drift diff, permanent **Hardware Changes** tab on the machine card (9 categories including battery `S/N` swaps on Windows and Linux), shared-adapter / 6-byte MAC mode in MAC-prefix rules, HTTP/DHCP/TFTP and system event logs, and CSV import/export.
- **Outbound integrations (Mail & Device API):** **Mail Connector (Exchange EWS NTLMv2/Basic + SMTP)** for automatic `OMBReport` notifications, system incidents, scheduled digests, and manual sending from a machine card, plus **Device API Connector (`omb.device.v1`)** with universal sender headers, `HMAC-SHA256` signing, persistent `outbox` queue with retries, scheduled sync, and manual push ([`omb.device.v1` contract](docs/en/device-api.md)).
- **Security & enterprise auth:** HTTPS, role-based access (`admin` / `operator` / `observer`), administrator confirmation for sensitive actions, local accounts with password policy and TOTP 2FA (plus trusted browsers), Active Directory / LDAP and Keycloak (OIDC) sign-in, and built-in bilingual Wiki (`/wiki`).

> Detailed step-by-step guides for every section are built right into the web panel (**Wiki**, `/wiki`) and indexed in global search (`⌘K`).

---

## How It Works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/pipeline-en-dark.svg">
    <img src="docs/images/readme/pipeline-en-light.svg" width="100%" alt="oh my boot_ network boot pipeline: DHCP/Proxy, TFTP + Secure Boot, iPXE Menu, and OS Deployment">
  </picture>
</p>

For systemd services, Unix sockets, the three PostgreSQL databases, and server path layout, see the [architecture guide](docs/en/architecture.md).

---

## Installation

Full step-by-step setup, UFW firewall configuration, and `omb-setup` walkthrough are in [docs/en/installation.md](docs/en/installation.md).

### Requirements & Ports

**Minimum and recommended server specifications:**

| Resource | Minimum *(external SMB/NFS for ISOs)* | Recommended *(local ISOs / concurrent installs)* |
| --- | --- | --- |
| **OS & architecture** | Ubuntu 26.04 LTS or 24.04 LTS (`amd64`) | Ubuntu 26.04 LTS (`amd64`) |
| **CPU** | 2 vCPU (`x86_64`) | 4+ vCPU *(faster `boot.wim` driver builds)* |
| **Memory (RAM)** | 2 GB | 4–8 GB *(PostgreSQL + Linux page cache for images)* |
| **Storage** | 20 GB *(OS, DBs, WinPE profiles)* | 60–100+ GB SSD *(headroom for local ISOs and artifacts)* |
| **Network** | 1 × 1 GbE with static IPv4 *(Proxy DHCP)* | 2 × 1 GbE+ *(dedicated Management and PXE NICs)* |

> **For PXE client machines:** 2–4 GB RAM is enough for WinPE and Windows Setup; Ubuntu Desktop PXE (`casper` loads the entire ISO into RAM) requires 8–16 GB RAM depending on the ISO size.

**Core ports:**

| Segment | Ports | Purpose |
| --- | --- | --- |
| **Management** | `TCP 443` *(default, configurable)*, `TCP 2022` *(SFTP)*, `TCP 445` *(SMB `[iso]`, `[os-drivers]`, `[software]`)* | `omb-control` HTTPS web panel and optional local file server |
| **PXE** | `UDP 67`, `UDP 4011`, `UDP 69`, `TCP 8080`, `TCP 445` | DHCP / Proxy DHCP (`omb-dnsmasq`), TFTP, HTTP menu (`omb-boot`), Samba `[ombwinpe]` |

For the complete port table (including outbound NAS / AD / Keycloak / NTP ports, Mail Connector EWS HTTPS `443` / SMTP `587`, `465`, `25`, and Device API Connector `omb.device.v1` HTTP/HTTPS) and ready-to-use `ufw` rules, see [Network ports and firewall](docs/en/installation.md#network-ports-and-firewall).

### Install Methods

**1. Online one-line install** *(recommended — downloads `.deb`, verifies `SHA256SUMS`, installs dependencies, and launches `omb-setup`)*:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/install.sh | sudo bash
```

**2. Manual `.deb` install:**

```sh
sudo apt update
sudo apt install ./omb_<version>_amd64.deb
sudo omb-setup
```

**3. Offline installation on fresh Ubuntu 24.04 or 26.04 LTS.** Download the installer archive, transfer it over SFTP and run the installer. [Step-by-step instructions](docs/en/installation.md#method-3-offline-installation-from-a-ready-to-use-archive)

**4. Ready-to-boot VM for Proxmox VE / ESXi (`.qcow2.xz` and `.ova`, Ubuntu 24.04 LTS):**

Each release ships pre-installed VM images with `omb`, PostgreSQL, Samba, `dnsmasq`, `wimtools`, `qemu-guest-agent`, and Cloud-Init (ideal for both quick evaluation and air-gapped environments with no internet access). Deploy on a Proxmox VE host in one command:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/proxmox-create-vm.sh | bash -s -- \
  --vmid 200 --storage local-lvm --bridge vmbr0 --pxe-bridge vmbr1
```

*(For an offline Proxmox host, pass `--image omb_<version>_ubuntu24.04_amd64.qcow2.xz`, or import the `.ova` via the Proxmox VE / ESXi UI — see the step-by-step guide in [docs/en/installation.md](docs/en/installation.md#method-4-ready-to-boot-vm-for-proxmox-ve--esxi-qcow2xz-and-ova). Default console login: `omb` / `omb` with mandatory password change on first sign-in, then run `sudo omb-setup`.)*

> Building signed offline repositories, air-gapped updates, and rollback are covered in [docs/en/offline-release.md](docs/en/offline-release.md) and [docs/en/offline-installation.md](docs/en/offline-installation.md).

### First Sign-In & `omb` CLI

Once `omb-setup` completes, open `https://<server-ip>` (or your chosen port, e.g. `:8443`) and sign in as `admin` with the password you set.

For day-2 server operations from the terminal, use the `omb` CLI:

```sh
sudo omb status                              # version, channel, 7 services, and UFW status
sudo omb channel [stable|dev]                # inspect or switch release channel
sudo omb update                              # online update with DB backup and SHA-256 check
sudo omb update --deb ./omb_<ver>_amd64.deb  # update from a local .deb (+ nearby SHA256SUMS)
sudo omb reset-password [user]               # reset a local account password
sudo omb reset-2fa [user]                    # reset a user's TOTP 2FA
sudo omb relocate-data [/data/omb]           # move heavy data to another disk (--status, --cleanup-old)
sudo omb samba-reload                        # rebuild smb.conf with /etc/samba/omb-custom.d/*.conf
sudo omb sb-sign <file.efi> [-o out.efi]     # sign an EFI file with OMB's Secure Boot certificate
sudo omb uninstall [--dry-run]               # cleanly remove OMB from the server
```

---

## Documentation

Open **Wiki** in the control panel header (`/wiki`). The article sources are available in the repository. [English Wiki](internal/control/wiki/en) · [Russian Wiki](internal/control/wiki/ru)

| Guide | English | Русский |
| --- | --- | --- |
| **Server installation, ports, `omb-setup`, and `omb` CLI** | [docs/en/installation.md](docs/en/installation.md) | [docs/installation.md](docs/installation.md) |
| **Control panel, menu, deployments, roles, 2FA, AD / OIDC, EWS/SMTP mail & Device API (`omb.device.v1`)** | [docs/en/control-installation.md](docs/en/control-installation.md) | [docs/control-installation.md](docs/control-installation.md) |
| **ISO catalog, storages (Local / SMB / NFS), and Windows profiles** | [docs/en/images-installation.md](docs/en/images-installation.md) | [docs/images-installation.md](docs/images-installation.md) |
| **Answer file editor (`autounattend.xml`)** | [docs/en/answer-editor.md](docs/en/answer-editor.md) | [docs/answer-editor.md](docs/answer-editor.md) |
| **Architecture, services, databases, and boot pipeline** | [docs/en/architecture.md](docs/en/architecture.md) | [docs/architecture.md](docs/architecture.md) |
| **Codebase guide: Go packages, answer files, and runtime injections** | [docs/en/codebase.md](docs/en/codebase.md) | [docs/codebase.md](docs/codebase.md) |
| **Outbound Device API Connector (`omb.device.v1`)** | [docs/en/device-api.md](docs/en/device-api.md) | [docs/device-api.md](docs/device-api.md) |
| **UEFI Secure Boot: signing chain and troubleshooting** | [docs/en/secure-boot.md](docs/en/secure-boot.md) | [docs/secure-boot.md](docs/secure-boot.md) |
| **Network boot paths (with diagrams)** | — | [docs/secure-boot-boot-paths.md](docs/secure-boot-boot-paths.md) |
| **Unified Linux pipeline (`linux_iso`: Debian, Live, RHEL, RED OS / Astra / ALT)** | [docs/en/linux-pxe.md](docs/en/linux-pxe.md) | [docs/linux-pxe.md](docs/linux-pxe.md) |
| **Ubuntu Desktop PXE guide** | [docs/en/ubuntu-desktop-pxe.md](docs/en/ubuntu-desktop-pxe.md) | [docs/ubuntu-desktop-pxe.md](docs/ubuntu-desktop-pxe.md) |
| **Windows 10 WinPE guide** | [docs/en/windows-winpe-pxe.md](docs/en/windows-winpe-pxe.md) | [docs/windows-winpe-pxe.md](docs/windows-winpe-pxe.md) |
| **Windows 11 WinPE guide** | [docs/en/windows11-winpe-pxe.md](docs/en/windows11-winpe-pxe.md) | [docs/windows11-winpe-pxe.md](docs/windows11-winpe-pxe.md) |
| **Offline `.deb` releases, updates, and rollback** | [docs/en/offline-release.md](docs/en/offline-release.md) | [docs/offline-release.md](docs/offline-release.md) |
| **Offline air-gapped installation bundle** | [docs/en/offline-installation.md](docs/en/offline-installation.md) | [docs/offline-installation.md](docs/offline-installation.md) |
| **Dependencies and third-party components** | [docs/en/dependencies.md](docs/en/dependencies.md) | [docs/dependencies.md](docs/dependencies.md) |
| **Architecture & acceptance plan** *(historical, Oct 2026)* | [docs/en/omb-design.md](docs/en/omb-design.md) | — |
| **Brand: mark, logos, and usage rules** | — | [docs/brand/README.md](docs/brand/README.md) |

---

## Tested So Far

- **Server installs & lifecycle:** verified on clean Ubuntu 26.04.1 LTS VMs for both online (`install.sh` + `omb-setup`) and air-gapped offline (`offline-deploy.sh install` + `omb-setup`) deployments, cumulative DB migrations (`schema_migrations`), `stable`/`dev` channel switching, and self-contained `rollback`.
- **Client PXE boots on VMs:** verified Ubuntu Desktop in Legacy BIOS (SeaBIOS) and UEFI (Secure Boot on and off), Windows 10 and Windows 11 Setup with visible disks in UEFI, full Windows 11 unattended install with `autounattend.xml` and VirtIO network/SCSI drivers, and UEFI driver overrides (`snponly.efi` / `ipxe.efi`).
- **In progress:** full repeat client regression on physical hardware (including vendor-specific Secure Boot checks on Dell, Lenovo, and HP laptops).

---

## Development & Verification

Run local tests and validation checks:

```sh
go test ./...
go vet ./...
./scripts/validate-ubuntu-autoinstall.sh testdata/autoinstall/interactive-user-data testdata/autoinstall/serial-user-data
scripts/fetch-ipxe_test.sh
```

---

## Support the Project

If `oh my boot_` saves you time and helps in your infrastructure, you can support ongoing development on [Boosty](https://boosty.to/fonwa).

---

## License

The source code is released under the [MIT License](LICENSE). The `oh my boot_` mark and its usage rules are documented in [docs/brand/README.md](docs/brand/README.md).
