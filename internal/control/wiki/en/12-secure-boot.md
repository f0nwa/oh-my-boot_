---
slug: secure-boot
section: infra
order: 10
title: Secure Boot, iPXE shim 16.1, and UEFI CA Keys
summary: How network booting works with Secure Boot enabled, why Microsoft UEFI CA 2011/2023 is required, and how to configure trust via SCCM or a FAT32 USB stick with the OMB certificate.
keywords: [secure boot, shim, uefi, ca 2011, ca 2023, sccm, usb, bitlocker, db]
---

OMB boots UEFI machines over the network **without disabling Secure Boot**. It uses the official `iPXE shim 16.1`, dual-signed with both Microsoft third-party UEFI CA certificates.

## Trust chain and pinned versions

The server keeps the following pinned boot assets in `/srv/omb/tftp/` (checksums are verified during offline bundle builds and by `scripts/fetch-ipxe.sh`):

| Component | Version | Purpose |
| --- | --- | --- |
| `iPXE` | `v2.0.0` | `undionly.kpxe` (BIOS), `ipxe.efi` and `snponly.efi` (UEFI x64, signed with the iPXE key) |
| `iPXE shim` | `16.1` | Initial EFI binary (`ipxe-shim.efi` / `snponly-shim.efi`), dual-signed with **Microsoft Corporation UEFI CA 2011** and **Microsoft UEFI CA 2023** |
| `wimboot` | `v2.9.0` | Boots Windows WinPE and Strelec over HTTP |

On network boot, UEFI firmware verifies `shim` against its built-in `db` signature database. If third-party **Microsoft UEFI CA 2011** or **Microsoft UEFI CA 2023** is allowed in `db`, firmware executes `shim`, which in turn verifies and launches `ipxe.efi` or `snponly.efi`.

> [!NOTE]
> After migrating to dual-signed `iPXE shim 16.1` (2011 + 2023), the old experimental GRUB route became obsolete and was completely removed from OMB on 2026-11-23.

## Why “Firmware rejected the loader” happens

Some corporate laptops (Secured-core PCs and newer Lenovo, Dell, and HP models) ship with only Windows certificates enabled in `db` (`Windows Production PCA 2011` / `Windows UEFI CA 2023`), while the BIOS option for third-party Microsoft UEFI CA bootloaders is disabled.

OMB shows **Firmware rejected the loader** on [Activity](/) if the client downloaded `ipxe-shim.efi` or `snponly-shim.efi` and did not request the next EFI file within about 30 seconds. Check the client screen. `Access Denied` or `Security Violation` after the shim download points to a firmware signature check.

## Method 1. Enabling the key in a domain (SCCM / PowerShell)

For domain-joined Windows fleets, the repository provides `scripts/windows/Enable-MicrosoftUefiCA.ps1`:

- supports corporate **Lenovo** (ThinkPad/ThinkCentre), **Dell** (2018+), and **HP** laptops via standard BIOS WMI interfaces;
- checks whether Microsoft UEFI CA 2011 **or** 2023 is already present in `db`;
- suspends **BitLocker** for one reboot before changing BIOS settings;
- supports reading BIOS passwords from a CSV file keyed by `SerialNumber`;
- provides `-CheckOnly` (audit only) and `-Report` (fleet summary) modes;
- writes a detailed log to `C:\Windows\Temp\OMB-MicrosoftUefiCA.log`.

Main exit codes: `0` (already enabled), `3010` (enabled, reboot required), `2` (unsupported model/WMI), `3` (missing or wrong BIOS password), `4` (failed to suspend BitLocker), `1` (general error).

## Method 2. USB certificate stick (`/usb`)

If enabling the third-party **Microsoft UEFI CA** is not permitted in your environment, use the lightweight certificate kit in [Library → USB media](/usb) (`~6 KB`, with no WinPE images or server cache). The stick is not bootable as an OS — it only carries the certificate file for BIOS Setup.

1. Configure your custom certificate under [System → Certificates](/certificates).
2. Open [Library → USB media](/usb) and download `omb-usb-cert-<sha256>.zip` or individual `omb-secureboot.cer` / `omb-secureboot.esl` files.
3. Format a USB stick as **FAT32** (**MBR** or **GPT** — UEFI firmware file pickers only read FAT32) and extract the archive **directly to the root** without a nested folder.
4. Append `omb-secureboot.cer` (or `.esl`) to UEFI `db` via the target machine's BIOS Setup (see below) and boot over PXE.

### Contents of `omb-usb-cert-<sha256>.zip`

| File | Purpose |
| --- | --- |
| `omb-secureboot.cer` | Public certificate (DER) for most BIOS menus (Dell, Lenovo, HP) |
| `omb-secureboot.esl` | UEFI `EFI_SIGNATURE_LIST` with OMB Owner GUID (for firmware requiring `.esl`) |
| `omb-secureboot.pem` | Text PEM for scripts and auditing |
| `Check-OMB-SecureBoot.ps1` | Checks `db` and backs up `PK`/`KEK`/`db`/`dbx` (`-Backup`) from Windows |
| `README.txt` | Quick reference for FAT32 preparation and per-vendor BIOS enrollment |

### Preparing the FAT32 USB stick (MBR or GPT)

- **Windows:**
  - File Explorer: right-click the USB drive → **Format** → File system: **FAT32** → Start.
  - If the drive is larger than 32 GB and Explorer does not offer FAT32, run in an elevated Command Prompt: `diskpart` → `list disk` → `select disk N` → `clean` → `convert gpt` → `create partition primary size=1024` → `format fs=fat32 quick` → `assign`.
  - Extract the ZIP directly to the root of the drive (for example, `E:\omb-secureboot.cer`).
- **macOS:**
  - Disk Utility: select the drive → **Erase** → Format: **MS-DOS (FAT)**, Scheme: **GUID (GPT)** or **MBR**.
  - Or via Terminal: `diskutil list` → `diskutil eraseDisk FAT32 OMBUSB MBRFormat /dev/diskN`, then `unzip omb-usb-cert-*.zip -d /Volumes/OMBUSB/` and eject safely.
- **Linux:**
  - Identify the device: `lsblk -o NAME,SIZE,MODEL,TRAN`.
  - Format as FAT32: `sudo wipefs -a /dev/sdX && echo ',,0c,*' | sudo sfdisk /dev/sdX && sudo mkfs.vfat -F 32 -n OMBUSB /dev/sdX1`.
  - Mount and extract to the root: `sudo mount /dev/sdX1 /mnt && sudo unzip omb-usb-cert-*.zip -d /mnt && sudo umount /mnt`.

## Method 3. Custom OMB Secure Boot certificate

If enabling the third-party **Microsoft UEFI CA** is not permitted in your environment, open [System → Certificates](/certificates) and configure an internal signing certificate:

1. Generate a self-signed RSA-3072 certificate, create a CSR for your corporate CA, or import an existing certificate and private key pair.
2. OMB automatically appends a second signature (dual-sign) to its TFTP bootloaders (`shimx64.efi`, `ipxe.efi`, `snponly.efi`, `wimboot`, `ubuntu/bootx64.efi`) while preserving original Microsoft/iPXE signatures and backups.
3. Download the lightweight USB kit from [Library → USB media](/usb) (or `/certificates`) and append `omb-secureboot.cer` to the target machines' UEFI `db` database via BIOS Setup.
4. To sign additional EFI binaries with the active OMB certificate from the server shell, run:

```bash
sudo omb sb-sign /path/to/file.efi -o /path/to/file-signed.efi
```

### Re-issuing, re-signing, and certificate archive

- When re-issuing a certificate (generating a new one, completing a CSR, or importing a pair), all managed TFTP bootloaders are automatically re-signed over the clean stock originals (old OMB signatures do not accumulate). Laptops without the Microsoft 3rd-party CA will need the new `.cer` appended to `db`.
- Use **Re-sign all** if bootloaders under `/srv/omb/tftp/` were updated by a `.deb` package.
- Previous certificates are kept in the **Certificate archive** (in `omb_control.secure_boot_certs` with their encrypted private key), where you can download `.cer`, roll back to a previous certificate with automatic bootloader re-signing, or permanently delete the entry.

### Enrolling the certificate on laptops and PCs (Dell, Lenovo, HP, ASUS/MSI)

With factory `PK`/`KEK` keys enrolled, `omb-secureboot.cer` can **only** be added to `db` through the BIOS setup menu: whether Secure Boot is enabled or disabled does not remove the write protection on `db` from WinPE or Windows. Disabling Secure Boot only allows PXE booting without certificates while Secure Boot remains off.

Factory Windows keys must remain in `db` — always choose **Append**, never **Replace**. Before changing Secure Boot keys, back up `PK`/`KEK`/`db`/`dbx` using `Check-OMB-SecureBoot.ps1 -Backup` from the downloaded ZIP kit and make sure you have the BitLocker recovery key available.

- **Dell (Latitude / Precision):** BIOS (`F2`) → Secure Boot → Expert Key Management → `Custom Mode: On` (disabling `Custom Mode` discards custom changes) → `db` → **Append from File** → `omb-secureboot.cer`. Confirm `Secure Boot: Enabled`, save, and PXE boot (`F12`).
- **Lenovo (ThinkPad / ThinkCentre):** BIOS (`F1`) → Security → Secure Boot → Key Management → **Authorized Signature Database (DB)** → **Enroll DB** (on some models: `Custom Mode` → `db` → **Append**) → select the USB stick and `omb-secureboot.cer` (not `._omb-secureboot.cer` if prepared on macOS). Enabling `Custom Mode` beforehand is not required on ThinkPad. Do not run **Restore Factory Keys** afterward — it erases the added certificate.
- **HP (EliteBook / ProBook):** BIOS (`F10`) → Advanced → Secure Boot Configuration → custom key mode / Import Custom Secure Boot keys → **Append `db`** → `omb-secureboot.cer`. Save settings and PXE boot (`F9`).
- **ASUS / MSI / Other UEFI:** Security / Boot → Secure Boot → Key Management → switch to **Custom** mode → Authorized Signatures (`db`) → **Append / Update** → choose `Public Key Certificate` or `EFI Signature List` → select `omb-secureboot.cer` or `omb-secureboot.esl`.

#### The `GUID Setting` (`SignatureOwner GUID`) prompt on Lenovo ThinkPad

When enrolling a raw `.cer` file, ThinkPad firmware displays a **GUID Setting** (`SignatureOwner GUID`) dialog. Simply **press Enter** (leaving the field empty / zeros), or optionally enter the `Owner GUID` shown in [System → Certificates](/certificates) (`README.txt` in the ZIP kit) or any valid GUID.

- **Why firmware asks for it:** per the UEFI specification, every `EFI_SIGNATURE_DATA` entry in `db` consists of a 16-byte `SignatureOwner` GUID and the certificate payload. Packed `.esl` files already include the GUID; when importing a raw `.cer`, most BIOS implementations fill it silently, whereas Lenovo prompts the operator.
- **What it affects:** only the local administrative label in NVRAM (shown when listing or deleting `db` entries in BIOS or via `Get-SecureBootUEFI db` / `efi-readvar`). Reusing the same GUID across all laptops is standard UEFI practice (Microsoft keys use one fixed GUID worldwide).
- **What it does NOT affect:** `SignatureOwner GUID` is never sent over the network, is not part of cryptographic signature verification, has no effect on per-machine boot delivery in OMB, and introduces no collisions or security bypasses.

After enrolling and saving (**F10**), test network boot (**F12** → `PXE IPv4`) with Secure Boot enabled. From Windows you can also verify that the certificate is present in `db` using the script from the `/usb` kit:

```powershell
powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1
```
