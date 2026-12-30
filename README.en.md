<p align="right">
  <a href="README.md">Русский</a> · <strong>English</strong>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/hero-en-dark.svg">
    <img src="docs/images/readme/hero-en-light.svg" width="100%" alt="oh my boot_ — network boot and OS deployment from one HTTPS control panel">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/releases"><img src="https://img.shields.io/github/v/release/f0nwa/oh-my-boot_?logo=github&color=F2A93B" alt="Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/f0nwa/oh-my-boot_?logo=go&logoColor=white" alt="Go version"></a>
  <a href="docs/en/installation.md"><img src="https://img.shields.io/badge/platform-Ubuntu%2024.04%20%7C%2026.04-E95420?logo=ubuntu&logoColor=white" alt="Ubuntu 24.04 / 26.04"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MITNC--1.1-2F81F7" alt="MITNC-1.1 License"></a>
  <a href="https://boosty.to/fonwa"><img src="https://img.shields.io/badge/Boosty-Support-F15F2C?logo=boosty&logoColor=white" alt="Support on Boosty"></a>
</p>

**oh my boot_ (OMB)** is a Linux network boot (PXE) server with an HTTPS control panel. It serves a unified boot menu for Legacy BIOS and UEFI machines (including UEFI Secure Boot via signed `shim` + iPXE) and manages Windows, Linux, WinPE, and memory diagnostics deployments — both on connected networks and in fully air-gapped environments.

---

## Web Panel & Boot Menu

The HTTPS web control panel (`omb-control`, port `443` by default) uses an instrument-console design with light and dark themes, English and Russian UI, and a built-in knowledge base (`/wiki`):

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/panel-en-dark.svg">
    <img src="docs/images/readme/panel-en-light.svg" width="100%" alt="oh my boot_ web control panel showing menu draft bar, service status strip, and 7-stage live PXE Activity screen">
  </picture>
</p>

Real iPXE boot menu on a test virtual machine:

<p align="center">
  <img src="docs/brand/stage-3/1-text-title.png" width="560" alt="oh my boot_ boot menu in iPXE on a test VM">
</p>

---

## Features

### Network Boot & Secure Boot
- **Unified draft-based menu with rollback:** shared entries and folders for Legacy BIOS and UEFI; edits stay in a draft until published, and previous snapshots restore in one click.
- **UEFI Secure Boot:** signed `shim 16.1 → iPXE` chain (Microsoft UEFI CA 2011 and 2023) plus OMB's own Secure Boot CA with multi-signing (`/certificates`, `omb sb-sign`). [Secure Boot guide](docs/en/secure-boot.md)
- **Flexible DHCP & UEFI drivers:** Full DHCP and Proxy DHCP, plus `ipxe.efi` / `snponly.efi` selection globally, per machine, or by MAC prefix (including shared USB-Ethernet adapters) without restarting DHCP.

### Windows, Linux & Service Deployment
- **Windows x64 & SMBIOS OS drivers:** automatic WinPE builds, independent `boot.wim` and `install.wim` / `.esd` overrides, visual `autounattend.xml` editor (CodeMirror 6), WinPE driver packs, automatic SMBIOS-matched Windows OS driver injection, and side-by-side `.inf` folder comparison and deduplication.
- **Ubuntu Autoinstall:** scenario editor and `user-data` upload with manual partitioning, automatic wipe, or disk selection by serial number.
- **Unified Linux pipeline (4 families over HTTP with zero ISO duplication):**
  - **Debian 12 / 13** (`mini.iso` + local HTTP repo from `DVD-1`/`netinst` or mirror, Preseed editor);
  - **RHEL family** — Rocky Linux, AlmaLinux, Fedora, CentOS Stream (single ISO + Kickstart editor);
  - **Russian distributions** — RED OS (Kickstart), Astra Linux 1.7 / 1.8 (Preseed), and ALT Linux (Alterator);
  - **Service Live Linux** — SystemRescue, Clonezilla Live, GParted Live, and Debian Live with distro-aware boot flags.
- **WinPE & memory diagnostics:** Strelec (`SSTR`), Custom WinPE (as-is) without overwriting `winpeshl.ini`, and official 64-bit **Memtest86+** ISOs (BIOS + UEFI with automatic `memtest64.efi` signing).

### Image Library, Software & Scripts
- **ISO catalog & storage:** local disk, SMB, and NFS; browser uploads, SMB and SFTP intake, ISO inspection, periodic scans, image migration between storages, and disk usage breakdown.
- **Post-scripts & software bundles:** reusable post-install scripts (`/scripts`) synced into answer files, centralized software repository (`/software`, `system` and `user` contexts), and **Software Bundles** with a unified queue delivered to Windows, Ubuntu, and Linux targets.

### Machine Inventory, Telemetry & Integrations
- **Live Activity & Operations Center:** 7-stage PXE progress trail, unified background task tracking, hardware machine identity (`SMBIOS UUID → serial → MAC`), HTTP / DHCP / TFTP logs, and CSV export.
- **`OMBReport` hardware inventory:** automatic collection of CPU, RAM, S.M.A.R.T., GPU, BIOS, Secure Boot/TPM, and battery (including `S/N`) on Windows and Linux, “Needs attention” drift alerts, and a permanent **Hardware Changes** tab on each machine card.
- **Mail & outbound Device API:** **Exchange EWS / SMTP** mail connector (report alerts, incidents, digests, and manual sends) and **Device API Connector (`omb.device.v1`)** with `HMAC-SHA256` signing, persistent `outbox` queue, and scheduled sync. [`omb.device.v1` contract](docs/en/device-api.md)

### Security & Day-2 Operations
- **Access & auth:** HTTPS, role-based access (`admin` / `operator` / `observer`), local accounts with password policy and TOTP 2FA (plus trusted browsers), Active Directory / LDAP, and Keycloak (OIDC).
- **Built-in Wiki & air-gapped lifecycle:** bilingual Wiki (`/wiki`) indexed in global search (`⌘K`), offline installation bundles, signed `.deb` updates, and self-contained rollback.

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

## Quick Install

Full step-by-step setup, UFW firewall rules, and `omb-setup` walkthrough — in [docs/en/installation.md](docs/en/installation.md).

### 1. Online one-line install *(recommended)*

Downloads `.deb`, verifies `SHA256SUMS`, installs dependencies, and launches `omb-setup`:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/install.sh | sudo bash
```

### 2. Manual `.deb` install

```sh
sudo apt update
sudo apt install ./omb_<version>_amd64.deb
sudo omb-setup
```

### 3. Offline installation (air-gapped)

Download the offline archive for fresh Ubuntu 24.04 or 26.04 LTS, transfer it to the server, and run the installer. [Step-by-step guide](docs/en/installation.md#method-3-offline-installation-from-a-ready-to-use-archive) · [Offline updates & rollback](docs/en/offline-release.md)

### 4. Ready-to-boot VM for Proxmox VE / ESXi (`.qcow2.xz` and `.ova`)

Each release ships pre-installed Ubuntu 24.04 LTS VM images with `omb`, PostgreSQL, Samba, `dnsmasq`, `wimtools`, `qemu-guest-agent`, and Cloud-Init. Deploy on a Proxmox VE host in one command:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/proxmox-create-vm.sh | bash -s -- \
  --vmid 200 --storage local-lvm --bridge vmbr0 --pxe-bridge vmbr1
```

*(For an offline node, pass `--image omb_<version>_ubuntu24.04_amd64.qcow2.xz`, or import the `.ova`. Default console login: `omb` / `omb` with password change on first sign-in, then run `sudo omb-setup`.)*

### First Sign-In & `omb` CLI

Once `omb-setup` completes, open `https://<server-ip>` (or your chosen port) and sign in as `admin`. For day-2 server operations, use the `omb` CLI:

```sh
sudo omb status                              # version, channel, 7 services, and UFW status
sudo omb channel [stable|dev]                # inspect or switch release channel
sudo omb update                              # online update with DB backup and SHA-256 check
sudo omb update --deb ./omb_<ver>_amd64.deb  # update from a local .deb (+ nearby SHA256SUMS)
sudo omb reset-password [user]               # reset a local account password
sudo omb reset-2fa [user]                    # reset a user's TOTP 2FA
sudo omb relocate-data [/data/omb]           # move heavy data to another disk
sudo omb samba-reload                        # rebuild smb.conf with /etc/samba/omb-custom.d/*.conf
sudo omb sb-sign <file.efi> [-o out.efi]     # sign an EFI file with OMB's Secure Boot certificate
sudo omb uninstall [--dry-run]               # cleanly remove OMB from the server
```

---

## Requirements & Ports

| Resource | Minimum *(external NAS for ISOs)* | Recommended *(local ISOs / concurrent installs)* |
| --- | --- | --- |
| **OS & architecture** | Ubuntu 26.04 LTS or 24.04 LTS (`amd64`) | Ubuntu 26.04 LTS (`amd64`) |
| **CPU** | 2 vCPU (`x86_64`) | 4+ vCPU *(faster `boot.wim` driver builds)* |
| **RAM** | 2 GB | 4–8 GB *(PostgreSQL + page cache for images)* |
| **Storage** | 20 GB *(OS, DBs, WinPE profiles)* | 60–100+ GB SSD *(headroom for local ISOs and artifacts)* |
| **Network** | 1 × 1 GbE, static IPv4 *(Proxy DHCP)* | 2 × 1 GbE+ *(dedicated Management and PXE NICs)* |

> **PXE client RAM:** 2–4 GB RAM is enough for WinPE and Windows Setup; Ubuntu Desktop PXE (`casper` loads the entire ISO into RAM) requires 8–16 GB.

| Segment | Core Ports | Purpose |
| --- | --- | --- |
| **Management** | `TCP 443` *(configurable)*, `TCP 2022` *(SFTP)*, `TCP 445` *(SMB)* | `omb-control` HTTPS panel and optional local file server |
| **PXE** | `UDP 67`, `UDP 4011`, `UDP 69`, `TCP 8080`, `TCP 445` | DHCP / Proxy DHCP (`omb-dnsmasq`), TFTP, HTTP menu (`omb-boot`), Samba `[ombwinpe]` |

For the complete port table (NAS, AD, Keycloak, EWS/SMTP, Device API `omb.device.v1`) and ready-to-use `ufw` rules, see [Network ports and firewall](docs/en/installation.md#network-ports-and-firewall).

---

## Documentation

Step-by-step guides are built right into the web panel (**Wiki**, `/wiki`) and available in the repository: [English Wiki](internal/control/wiki/en) · [Russian Wiki](internal/control/wiki/ru).

| Guide | English | Русский |
| --- | --- | --- |
| **Server installation, ports, `omb-setup`, and `omb` CLI** | [docs/en/installation.md](docs/en/installation.md) | [docs/installation.md](docs/installation.md) |
| **Control panel, menu, deployments, roles, 2FA, AD / OIDC, mail & API** | [docs/en/control-installation.md](docs/en/control-installation.md) | [docs/control-installation.md](docs/control-installation.md) |
| **ISO catalog, storages (Local / SMB / NFS), and Windows profiles** | [docs/en/images-installation.md](docs/en/images-installation.md) | [docs/images-installation.md](docs/images-installation.md) |
| **Answer file editor (`autounattend.xml`)** | [docs/en/answer-editor.md](docs/en/answer-editor.md) | [docs/answer-editor.md](docs/answer-editor.md) |
| **Architecture, services, databases, and boot pipeline** | [docs/en/architecture.md](docs/en/architecture.md) | [docs/architecture.md](docs/architecture.md) |
| **Codebase guide: Go packages, answer files, and runtime injections** | [docs/en/codebase.md](docs/en/codebase.md) | [docs/codebase.md](docs/codebase.md) |
| **Outbound Device API Connector (`omb.device.v1`)** | [docs/en/device-api.md](docs/en/device-api.md) | [docs/device-api.md](docs/device-api.md) |
| **UEFI Secure Boot: signing chain and troubleshooting** | [docs/en/secure-boot.md](docs/en/secure-boot.md) | [docs/secure-boot.md](docs/secure-boot.md) |
| **Network boot paths (with diagrams)** | — | [docs/secure-boot-boot-paths.md](docs/secure-boot-boot-paths.md) |
| **Unified Linux pipeline (Debian, Live, RHEL, RED OS / Astra / ALT)** | [docs/en/linux-pxe.md](docs/en/linux-pxe.md) | [docs/linux-pxe.md](docs/linux-pxe.md) |
| **Ubuntu Desktop PXE guide** | [docs/en/ubuntu-desktop-pxe.md](docs/en/ubuntu-desktop-pxe.md) | [docs/ubuntu-desktop-pxe.md](docs/ubuntu-desktop-pxe.md) |
| **Windows 10 WinPE guide** | [docs/en/windows-winpe-pxe.md](docs/en/windows-winpe-pxe.md) | [docs/windows-winpe-pxe.md](docs/windows-winpe-pxe.md) |
| **Windows 11 WinPE guide** | [docs/en/windows11-winpe-pxe.md](docs/en/windows11-winpe-pxe.md) | [docs/windows11-winpe-pxe.md](docs/windows11-winpe-pxe.md) |
| **Offline `.deb` releases, updates, and rollback** | [docs/en/offline-release.md](docs/en/offline-release.md) | [docs/offline-release.md](docs/offline-release.md) |
| **Offline air-gapped installation bundle** | [docs/en/offline-installation.md](docs/en/offline-installation.md) | [docs/offline-installation.md](docs/offline-installation.md) |
| **Dependencies and third-party components** | [docs/en/dependencies.md](docs/en/dependencies.md) | [docs/dependencies.md](docs/dependencies.md) |
| **Brand: mark, logos, and usage rules** | — | [docs/brand/README.md](docs/brand/README.md) |

---

## Tested So Far

- **Server installs & lifecycle:** verified on clean Ubuntu 24.04 / 26.04 LTS VMs for both online (`install.sh` + `omb-setup`) and air-gapped offline (`offline-deploy.sh install`) deployments, cumulative DB migrations, `stable` / `dev` channel switching, and self-contained `rollback`.
- **Client PXE boots on VMs:** verified Ubuntu Desktop in Legacy BIOS and UEFI (Secure Boot on and off), full unattended Windows 10 and Windows 11 installs with `autounattend.xml` and VirtIO drivers, UEFI driver overrides (`snponly.efi` / `ipxe.efi`), and `OMBReport` self-cleanup.
- **In progress:** full repeat client regression on physical laptops (including vendor-specific Secure Boot checks on Dell, Lenovo, and HP hardware).

---

## Development & Verification

```sh
go test ./...
go vet ./...
./scripts/validate-ubuntu-autoinstall.sh testdata/autoinstall/interactive-user-data testdata/autoinstall/serial-user-data
scripts/fetch-ipxe_test.sh
```

---

## Support & License

If `oh my boot_` saves you time and helps in your infrastructure, you can support ongoing development on [Boosty](https://boosty.to/fonwa).

The source code is released under the [MITNC-1.1](LICENSE) license (MIT + No Capture, source-available). Usage rules for the `oh my boot_` mark are documented in [docs/brand/README.md](docs/brand/README.md).
