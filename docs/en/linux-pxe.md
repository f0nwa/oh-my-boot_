# Linux Distributions and Live Images over PXE (`linux_iso`)

[Русская версия](../linux-pxe.md)

Alongside Windows (`wimboot`) and Ubuntu Desktop (`ubuntu_iso` / `casper`, see [ubuntu-desktop-pxe.md](ubuntu-desktop-pxe.md)), OMB provides a unified **`linux_iso`** pipeline covering **4 Linux families** (Legacy BIOS and UEFI with Secure Boot) with zero ISO duplication on disk and without loading full DVD images into client RAM.

---

## 1. How the `linux_iso` Pipeline Works

1. **Preparation in `omb-agent`:** on ISO inspection/prepare, the kernel (`vmlinuz`), `initrd`, and optional `bootx64.efi` are extracted into `/srv/omb/tftp/linux-sources/<id>/<sha256>/`, while the ISO itself is loop-mounted read-only at **`/mnt/omb-linux/<id>`** and served by `omb-boot` over HTTP (`/assets/linux-repo/<id>/<sha256>/...`).
2. **Secure Boot:** on menu publish, `omb-control` automatically dual-signs the distribution's `bootx64.efi` (`shim`) with the active OMB UEFI CA certificate (when configured under **System → Certificates**) via `secureboot.SignPEAppend` and stages the signed copy in `/srv/omb/tftp/linux-shim/<id>/<sha256>/`.
3. **Integrity and migration:** `linux_sources` support SHA-256 verification, delete protection for in-use ISOs, seamless storage migration, and Maintenance / Drain mode.

---

## 2. Supported Families and Notes

| Family | Distributions | Required ISOs | Answer file | Post-install |
| --- | --- | --- | --- | --- |
| **Debian** (`debian_netboot` + `debian_repo`) | Debian 12 (`bookworm`), Debian 13 (`trixie`) | Boot `mini.iso` + local `DVD-1.iso` / `netinst.iso` (offline) or external HTTP mirror | **Preseed** (`preseed.cfg`) | `OMBReport` + `/software` + `local_boot` |
| **Service Live Linux** (`live_*`) | SystemRescue, Clonezilla Live, GParted Live, Debian Live | Single official ISO | Not required | `IsService = true` (returns to PXE menu on reboot) |
| **RHEL family** (`rhel_anaconda`) | Rocky Linux, AlmaLinux, Fedora, CentOS Stream | Single ISO (`DVD`/`minimal` for offline `inst.repo`, or `boot.iso` + mirror) | **Kickstart** (`ks.cfg`) | `OMBReport` + `/software` + `local_boot` |
| **Russian distributions** | **RED OS**, **Astra Linux 1.7 / 1.8**, **ALT Linux** (Server / Workstation) | Single install ISO | RED OS — **Kickstart**, Astra — **Preseed**, ALT — **Alterator** (`autoinstall.scm`) | RED OS & Astra — `OMBReport` + `/software` + `local_boot`; ALT — `propagator` + `autoinstall.scm` |

### Family-Specific Details

- **Debian 12 / 13:** upload `debian-*-mini.iso` (provides `debian-installer` and signed `shim` inside `efi.img`) and, for air-gapped installation, `DVD-1.iso` or `netinst.iso` of the same release. Under **Package source** on `/installations/new`, select the local repository ISO or an HTTP mirror (`mirror.example.invalid/debian`). For local `DVD-1.iso`, `omb-boot` automatically injects `debian-installer/allow_unauthenticated true` (official DVDs do not include `Release.gpg`).
- **Service Live Linux:** `squashfs` is served over HTTP (`archiso_http_srv=` for SystemRescue, `boot=live fetch=.../filesystem.squashfs` for Clonezilla / GParted / Debian Live). Quick kernel flags (`copytoram` / `toram`, `setkmap=us`, `nofirewall`, `dostartx`, `locales=en_US.UTF-8`, `nomodeset`, `console=ttyS0,115200`) are available under **More options → Kernel parameters**.
- **RHEL family and RED OS:** Anaconda receives `inst.repo=http://.../assets/linux-repo/...` and `inst.ks=http://.../boot/linux/.../ks.cfg`. Quick flags include `inst.text`, `inst.vnc`, `inst.sshd`, and `inst.graphical`.
- **Astra Linux 1.7 / 1.8:** single install ISO; `omb-boot` automatically appends `astra-license/license=true` and `debian-installer/allow_unauthenticated=true` when serving `preseed.cfg`.
- **ALT Linux:** single ISO via `propagator` over HTTP (`automatic=method:http,network:dhcp,server:...,directory:/assets/linux-repo/... stagename=altinst`) with optional Alterator automation (`ai curl=.../autoinstall.scm`).

---

## 3. Linux Script Editor and Post-Install Automation

- **Library (`/answers?tab=linux`):** built-in **CodeMirror 6** editor (`/linux-answers/new`, `/linux-answers/{id}`), 8 starter templates (3 Preseed, 3 Kickstart, 2 Alterator), file uploads (`.cfg` / `.ks` / `.scm`, up to 256 KiB), automatic **wipes disk** detection, version history with line-by-line diff and restore (`script_revisions`), and the cumulative **Applications** counter (`omb_boot.answer_script_stats`).
- **Automatic post-install (`omb-install-report.service`):** when serving `preseed.cfg` or `ks.cfg`, `omb-boot` dynamically injects `/boot/linux-postinstall.sh?token=<token>` (or `%post`), which installs the one-shot systemd unit `omb-install-report.service` and posts `POST /boot/linux-stage` (`stage=done`) to enable `local_boot`. On first OS boot, the unit collects hardware inventory (including battery `S/N` from `/sys/class/power_supply/*`), runs attached `/software` packages and bundles (`Ubuntu` or `Any`), submits `OMBReport`, and self-deletes.
