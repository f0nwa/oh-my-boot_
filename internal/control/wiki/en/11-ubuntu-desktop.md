---
slug: ubuntu-desktop
section: os-scenarios
order: 40
title: Ubuntu, Linux Distributions, and Live Images
summary: Ubuntu Desktop network boot with Autoinstall and the unified Linux pipeline (linux_iso) for Debian, RHEL/Rocky/Alma/Fedora, RED OS, Astra Linux, ALT Linux, and service Live images.
keywords: [ubuntu, linux, linux_iso, autoinstall, nocloud, preseed, kickstart, alterator, debian, rocky, almalinux, fedora, redos, astra, alt, live, sysrescue, clonezilla, gparted, casper, shim]
---

OMB supports two Linux network boot pipelines: the dedicated `ubuntu_iso` pipeline for **Ubuntu Desktop** (Live/Install + NoCloud Autoinstall) and the unified `linux_iso` pipeline for **Debian**, the **RHEL family**, Russian distributions (**RED OS**, **Astra Linux**, **ALT Linux**), and **service Live images**.

## Preparing an Ubuntu ISO image

1. Upload an Ubuntu Desktop ISO to a writable storage and run “Check ISO” on [Library → Images](/images).
2. When you create a boot, `omb-agent` extracts the following into `/srv/omb/tftp/ubuntu-sources/<id>/`:
   - the `vmlinuz` kernel and `initrd` initial ramdisk;
   - the signed Ubuntu `shim` (`ubuntu/bootx64.efi`) — required to pass Secure Boot when chaining from iPXE to the Linux kernel;
   - the list of available application presets for the editor.

To keep `/installations` and `/installations/new` fast, Ubuntu source readiness is cached in memory for 30 s (protected by `singleflight`), while publishing the menu or creating a new boot always performs a strict live file check.

> [!IMPORTANT]
> `casper` downloads the entire Ubuntu ISO over HTTP into client RAM. Modern Ubuntu Desktop images (~6.5 GB) require **more than 4 GB of RAM** on the client (verified on 16 GB RAM machines). Insufficient RAM causes the boot to fail at `initramfs`.

## Ubuntu Autoinstall editor

On [Library → Installation scripts](/answers), click “Add script… → Ubuntu: Create in editor”. The built-in editor generates valid NoCloud `user-data` (validated against JSON Schema) and `meta-data`, hashing passwords with `yescrypt`.

The editor is organized into **8 sections**:

1. **General:** language, keyboard layout, time zone, hostname.
2. **User account:** username, password (`yescrypt` hash), SSH keys, and enabling OpenSSH.
3. **Storage layout (3 modes):**
   - manual partitioning in the installer;
   - automatic wipe of the selected disk;
   - automatic wipe matched strictly by disk serial number (protects neighboring drives from being erased).
4. **Network and package mirrors:** local corporate `apt` mirror or **offline (no network)** installation mode.
5. **Packages and updates:** up to 128 additional packages.
6. **Application sets and environment.**
7. **Custom post-install script** (`/bin/sh -eu`, up to 16 KiB) — supports the fullscreen CodeMirror 6 editor and inserting/saving scripts via the shared [Post-scripts](/wiki/post-scripts-and-software) library.
8. **YAML preview** and downloading `user-data` before saving to the library.

You can also attach packages and bundles from the [Software & files repository](/wiki/post-scripts-and-software) to an Ubuntu boot entry — they are downloaded and executed on first boot alongside `OMBReport` (as `root` or on user login via XDG autostart).

To edit a saved script, click its title in the library. **“Save”** updates the current script. **“Save as new”** creates a separate one. If the password field is empty, the editor reuses the existing password hash. Republish the draft menu to serve the updated script to clients.

## Uploading an existing YAML file

On [Installation scripts](/answers), choose “Add script…” → Ubuntu → “Upload YAML…”. Use a UTF-8 NoCloud `user-data` file up to 64 KiB. It must contain one YAML document with a `#cloud-config` header and an `autoinstall` section with `version: 1`. OMB checks the structure, rejects duplicates, and identifies the disk layout mode when it recognizes it in the YAML.

Click the title to view, copy, or download the YAML. You can rename the script from its row menu. To replace the contents, upload the revised YAML as a separate script and select it in the relevant boot entry.

Select a saved script in an Ubuntu boot entry and publish the menu. OMB serves `user-data` and `meta-data` to clients over HTTP via `/assets/ubuntu-autoinstall/...`. Successful installations are automatically tracked in the **“Applied”** counter on `/answers` once first boot is confirmed via `OMBReport`.

## Unified Linux pipeline (`linux_iso`)

Unlike `ubuntu_iso` (where `casper` loads the entire ISO into client RAM), the unified **`linux_iso`** pipeline serves the distribution tree over HTTP without loading the full DVD into client memory:

1. When preparing a boot entry, `omb-agent` extracts the kernel, `initrd`, and `bootx64.efi` into `/srv/omb/tftp/linux-sources/<id>/<sha256>/`.
2. The ISO is mounted read-only at `/mnt/omb-linux/<id>` and served to clients over HTTP at `/assets/linux-repo/<id>/<sha256>/...`.
3. When the menu is published, `bootx64.efi` is automatically multi-signed with the active UEFI CA certificate (from [System → Certificates](/certificates)) into `/srv/omb/tftp/linux-shim/<id>/<sha256>/` so machines with Secure Boot enabled can boot seamlessly.

### Debian 12 / 13 (`debian_netboot` + `debian_repo`)

Network installation of Debian pairs two images:

- a netboot **`mini.iso`** (`debian_netboot`) providing the Debian Installer kernel and `initrd`;
- a local **`DVD-1.iso`** or **`netinst.iso`** (`debian_repo`) acting as a local HTTP package mirror (or an external HTTP mirror).

Automation uses **Preseed** (`preseed.cfg`) served over HTTP.

### Service Live Linux (`live_sysrescue`, `live_clonezilla`, `live_gparted`, `live_debian`)

Supported service images include **SystemRescue**, **Clonezilla Live**, **GParted Live**, and **Debian Live**:

- requires a single ISO — `squashfs` is served to the client over HTTP;
- entries are marked as service boots (`IsService = true`), so machines return to the PXE menu after reboot instead of switching to local disk boot;
- quick kernel flags for the selected Live image are available under **“Advanced → Kernel parameters”**.

### RHEL family (`rhel_anaconda`)

Supported distributions include **Rocky Linux**, **AlmaLinux**, **Fedora**, and **CentOS Stream**:

- requires a single ISO: OMB passes `inst.repo=` (pointing to the local HTTP ISO repository) and `inst.ks=.../ks.cfg` to **Anaconda**;
- automation uses **Kickstart**;
- quick flags (`inst.text`, `inst.vnc`, `inst.sshd`, `inst.graphical`) are available under **“Advanced → Kernel parameters”**.

### Russian distributions (RED OS, Astra Linux, ALT Linux)

- **RED OS:** single ISO, `inst.repo` + **Kickstart** automation.
- **Astra Linux 1.7 / 1.8:** single ISO, **Preseed** automation with automatic `astra-license/license=true` and `allow_unauthenticated=true`.
- **ALT Linux:** single ISO, `propagator` over HTTP (`stagename=altinst`) + **Alterator** (`autoinstall.scm`).

## Linux script editor and post-install

Automation scripts for `linux_iso` live under [Installation scripts → Linux](/answers?tab=linux) (`/linux-answers/new`, `/linux-answers/{id}`):

- built-in templates for **Preseed**, **Kickstart**, and **Alterator** edited in **CodeMirror 6**;
- automatic **`wipes disk`** marker for destructive partitioning layouts and full version history with diff and rollback;
- when serving a script to a client, OMB automatically injects the post-install hook (`/boot/linux-postinstall.sh` or Kickstart `%post`), which installs `omb-install-report.service`: on first OS boot it runs `OMBReport` and linked `/software` packages and bundles (target OS `Ubuntu` and `Any`), then sends `POST /boot/linux-stage` (`stage=done`) to switch the machine to `local_boot` and increment the **“Applied”** counter.
