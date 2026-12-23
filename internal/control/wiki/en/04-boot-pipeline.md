---
slug: boot-pipeline
section: architecture
order: 20
title: Network Boot Pipeline
summary: End-to-end journey of a client machine from the first DHCP packet to starting Windows, Ubuntu, Linux distributions, Live service images, Strelec, or Memtest86+.
keywords: [pipeline, pxe, ipxe, dhcp, tftp, wimboot, casper, strelec, boot]
---

Understanding the boot stages helps pinpoint failures quickly: simply check the [Activity](/) screen to see which step the client reached.

## Stage 1. DHCP and TFTP bootloader delivery

1. The client sends `DHCPDISCOVER` advertising its firmware architecture (Legacy BIOS or UEFI x64).
2. `omb-dnsmasq` replies:
   - in **Full DHCP** mode — assigns an IP address from the pool, gateway/mask, and boot filename;
   - in **Proxy DHCP** mode — an external DHCP server assigns the IP address, while `omb-dnsmasq` responds on UDP `4011` with PXE options only.
3. The client downloads the initial file over TFTP (UDP `69`) from `/srv/omb/tftp/`:
   - **Legacy BIOS:** `ipxeboot/x86_64/undionly.kpxe`;
   - **UEFI x64:** `ipxeboot/x86_64-sb/ipxe-shim.efi` (for the `ipxe.efi` driver) or `ipxeboot/x86_64-sb/snponly-shim.efi` (for the `snponly.efi` firmware driver).
4. On UEFI machines, firmware verifies the `shim` signature (iPXE shim 16.1 is dual-signed with Microsoft UEFI CA 2011 and 2023), and `shim` then launches the iPXE-signed `ipxe.efi` or `snponly.efi`.

## Stage 2. Loading the iPXE menu

On UEFI, iPXE fetches `autoexec.ipxe` over TFTP and tries to open the menu using the firmware network settings. If that fails, it retries with DHCP. See [PXE network and UEFI driver settings](/wiki/pxe-network-and-drivers) for how to check those steps.

Next, iPXE contacts `omb-boot` over HTTP (`:8080`):

- sends `/boot/hello` with MAC address, SMBIOS UUID, serial number, BIOS version, platform (`pcbios` or `efi`), manufacturer, model (`product`), and SMBIOS model version (`version`, critical for Lenovo ThinkPad); from `UUID → serial → MAC` the server computes a hardware `machine_key`;
- downloads the published `/boot/menu.ipxe` script.

The client displays the oh my boot_ text menu with a fallback timer to the local disk. Operator selections are recorded via `/boot/choice` in `boot_events`.

> [!NOTE]
> If [maintenance mode](/wiki/storages-and-file-server#maintenance-mode-and-drain) is enabled on the selected image or its storage, `omb-boot` tags the item with `[MAINTENANCE]` on the fly and shows a pause screen instead of starting installation, without changing the published menu version.

## Stage 3. Starting the selected scenario

The next steps depend on the chosen boot type:

### Windows 10 / 11 (WinPE)

1. iPXE downloads `/assets/windows/wimboot`, `BCD`, `boot.sdi`, `boot.wim` (base or with injected WinPE drivers), and `omb-setup.cmd` over HTTP.
2. `wimboot` hands off execution to WinPE in RAM.
3. `omb-setup.cmd` waits for network readiness (90 s timeout, 2 s retry interval by default), maps the read-only Samba share `\\<OMB-IP>\ombwinpe` as drive `Y:` (share root with OS driver packs under `Y:\os-drivers\...`), and maps the selected ISO profile directory as drive `I:`.
4. If the boot entry uses an answer file, iPXE fetches it over HTTP. `omb-boot` adds the paths for the selected packs. Standard Windows Setup reads them during `offlineServicing`. In automatic partitioning mode, `X:\pe.cmd` calls `X:\omb-drv.cmd` after applying the image and before rebooting. [Driver installation and verification](/wiki/drivers-and-strelec).
5. OMB can also add the UEFI boot-order change and the `OMBReport` task to a custom answer file. After reboot, the task downloads and installs any attached [software packages and bundles](/wiki/post-scripts-and-software) using a temporary token (8 h TTL, SHA-256 verified), sends the extended JSON report (hardware inventory including RAM `PartNumber`/`S/N` and battery `S/N`, problem PnP devices, OEM drivers, DISM log, software results, `setuperr.log` tail) to the machine card, and removes itself. Receiving the report automatically triggers background notifications (`MailNotifier` by email and `DeviceSyncWorker` to the external `omb.device.v1` API when enabled).

### Custom WinPE (as-is)

For standalone `boot.wim` files and WinPE ISOs (without `install.wim`/`.esd`), iPXE loads clean `wimboot` + `boot.wim` without replacing `winpeshl.ini` or running `omb-setup.cmd`.

### Strelec service image (`SSTR`)

Follows the same `wimboot` flow, booting the chosen WinPE 11 or WinPE 10 edition from the Strelec image, loading any injected WinPE drivers (`X:\omb-driver.log`), and mounting the composite image from the `[ombwinpe]` share (`X:\omb-strelec.log`).

### Ubuntu Desktop amd64

1. On UEFI with Secure Boot, iPXE chains to the signed Ubuntu `shim` (`ubuntu/bootx64.efi`), which boots `vmlinuz` and `initrd` from `/srv/omb/tftp/ubuntu-sources/`.
2. `casper` downloads the ISO over HTTP into client RAM (an image around 6.5 GB requires more than 4 GB of RAM).
3. If an Autoinstall scenario is attached, the installer fetches the NoCloud `user-data` and `meta-data` pair from `/assets/ubuntu-autoinstall/...`, runs unattended installation, and on first boot runs the one-shot `omb-install-report.service` to submit `OMBReport` (hardware including RAM `PartNumber`/`S/N` and battery `S/N`, plus software results).

### Memtest86+ memory diagnostics (x64)

1. Uses an official 64-bit ISO from `memtest.org` (`mt86plus_*_x86_64.iso` or `mt86plus_*_x86_64.grub.iso`). During ISO inspection `omb-agent` extracts the ~200 KB hybrid binary once; no persistent ISO mount is kept.
2. When publishing the menu, `omb-control` signs `memtest64.efi` with the active UEFI CA certificate (if configured under [System → Certificates](/certificates)) and stages both `memtest64.efi` and `memtest64.bin` under `/srv/omb/tftp/memtest/<id>/<digest>/`.
3. In iPXE, clients automatically load `memtest64.efi` on UEFI or `memtest64.bin` on Legacy BIOS with any optional `cmdline` arguments configured on the boot entry. `local_boot` is never set for Memtest86+, so the machine returns to the PXE menu on reboot.
4. On virtual machines (Proxmox/QEMU), if virtual memory-controller or USB probing stops the VM, set fail-safe boot parameters `nosmp nosm nomch keyboard=legacy` (and `efidebug` to trace UEFI GOP initialization).

### Unified Linux pipeline (`linux_iso`)

1. **Preparation in `omb-agent`:** on ISO check/prepare, kernel, initrd, and optional `bootx64.efi` are extracted into `/srv/omb/tftp/linux-sources/<id>/<sha256>/`, while repository ISOs and Live/Anaconda/Astra/ALT images are loop-mounted read-only at `/mnt/omb-linux/<id>` and served over HTTP (`/assets/linux-repo/<id>/<sha256>/...`) with zero disk duplication.
2. **Secure Boot:** on menu publish, `omb-control` dual-signs `bootx64.efi` with the active UEFI CA certificate (when configured under `/certificates`) via `SignPEAppend` and stages the signed copy to `/srv/omb/tftp/linux-shim/<id>/<sha256>/`.
3. **Boot, answer routes, and reporting by family:** answer files are served via per-machine routes `/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/{preseed.cfg|ks.cfg|autoinstall.scm}`. At the end of installation, `/boot/linux-postinstall.sh` installs the one-shot `omb-install-report.service` (sends `OMBReport` and installs software packages/bundles on first boot) and posts `POST /boot/linux-stage` (`stage=done`) to mark completion and enable `local_boot`:
   - **Debian 12/13 (`debian_netboot` + `debian_repo`):** `mini.iso` boots `debian-installer` with `url=.../preseed.cfg` and a local HTTP mirror from `DVD-1.iso`/`netinst.iso` (or an external mirror); `preseed/late_command` automatically injects `/boot/linux-postinstall.sh`.
   - **Service Live Linux (`live_sysrescue`, `live_clonezilla`, `live_gparted`, `live_debian`):** single ISO, HTTP squashfs delivery (`archiso_http_srv=` / `fetch=`), `IsService = true` (returns to the PXE menu after reboot).
   - **RHEL-family and RED OS (`rhel_anaconda`):** single ISO with `inst.repo=.../linux-repo/...` (or an external mirror) and `inst.ks=.../ks.cfg`; `%post` automatically injects `/boot/linux-postinstall.sh`.
   - **Astra Linux (`astra_installer`) and ALT Linux (`alt_propagator`):** single ISO via `/assets/linux-repo/...`; Astra uses `preseed.cfg` and `astra-license/license=true`, ALT uses `automatic=method:http,... stagename=altinst` and `ai curl=.../autoinstall.scm`.
