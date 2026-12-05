---
slug: secure-boot
section: infra
order: 10
title: Secure Boot, iPXE shim 16.1, and UEFI CA Keys
summary: How network booting works with Secure Boot enabled, why Microsoft UEFI CA 2011/2023 is required, and how to enable it via SCCM or a USB stick.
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

## Method 2. UEFI CA USB stick for non-domain machines

If a laptop is not domain-joined or has no Windows installed yet, open [Library → USB media](/usb).

Operators and administrators can build a new archive. Observers can download an archive that has already been built.

1. Select a prepared Windows profile (its WinPE `boot.wim` is used).
2. Choose the USB stick's own bootloader: **PCA 2011** (for most existing hardware) or **UEFI CA 2023** (if firmware has revoked the PCA 2011 loader). This selects the signature of `bootx64.efi` on the USB stick so it can boot with Secure Boot enabled, rather than the key enrolled into BIOS.
3. Download the generated archive `omb-uefica-<profile>-<2011|2023>.zip` (~600 MB) and extract it to the root of a standard FAT32 USB flash drive.

Boot from the USB stick and press Y to confirm. Enter the BIOS password if WinPE asks for it. If the setting changes, the machine reboots after 10 seconds. If the setting was already enabled or an error occurred, WinPE shows the result and offers a manual reboot. Select network boot after restarting.

## Method 3. Custom OMB Secure Boot certificate

If enabling the third-party **Microsoft UEFI CA** is not permitted in your environment, open [System → Certificates](/certificates) and configure an internal signing certificate:

1. Generate a self-signed RSA-3072 certificate, create a CSR for your corporate CA, or import an existing certificate and private key pair.
2. OMB automatically appends a second signature (dual-sign) to its TFTP bootloaders (`shimx64.efi`, `ipxe.efi`, `snponly.efi`, `wimboot`, `ubuntu/bootx64.efi`) while preserving original Microsoft/iPXE signatures and backups.
3. Download the public certificate (`.cer`, `.pem`, or `.esl`) and append it to the target machines' UEFI `db` database.
4. While a custom certificate is active, the [WinPE USB stick](/usb) archive automatically bundles `omb-secureboot.cer`, `omb-secureboot.esl`, and `omb-sbcheck.exe`, which checks whether the OMB certificate is already enrolled in UEFI `db` before offering to enable the third-party CA. The USB stick does not write your certificate into `db` automatically — `omb-secureboot.cer` is placed in the root of the stick so you can append it manually in BIOS, and with factory `PK`/`KEK` keys enrolled, writing to `db` from WinPE is not permitted even if Secure Boot is temporarily disabled.
5. To sign additional EFI binaries with the active OMB certificate from the server shell, run:

```bash
sudo omb sb-sign /path/to/file.efi -o /path/to/file-signed.efi
```

### Re-issuing, re-signing, and certificate archive

- When re-issuing a certificate (generating a new one, completing a CSR, or importing a pair), all managed TFTP bootloaders are automatically re-signed over the clean stock originals (old OMB signatures do not accumulate), and the [WinPE USB stick](/usb) cache is refreshed automatically. Laptops without the Microsoft 3rd-party CA will need the new `.cer` appended to `db`.
- Use **Re-sign all** if bootloaders under `/srv/omb/tftp/` were updated by a `.deb` package.
- Previous certificates are kept in the **Certificate archive** (in `omb_control.secure_boot_certs` with their encrypted private key), where you can download `.cer`, roll back to a previous certificate with automatic bootloader re-signing, or permanently delete the entry.

### Enrolling the certificate on laptops (Dell, Lenovo, HP)

With factory `PK`/`KEK` keys enrolled, `omb-secureboot.cer` can **only** be added to `db` through the BIOS setup menu: whether Secure Boot is enabled or disabled does not remove the write protection on `db` from WinPE or Windows. Disabling Secure Boot only helps if you need to boot the `/usb` stick itself when the firmware rejects both `PCA 2011` and `UEFI CA 2023` (or lacks Microsoft keys in `db`, e.g. to toggle the Microsoft UEFI CA WMI option), or to boot via PXE without any certificates if Secure Boot is left off.

Factory Windows keys must remain in `db` — always choose **Append**, never **Replace**. Before changing Secure Boot keys, back up `PK`/`KEK`/`db`/`dbx` using `Check-OMB-SecureBoot.ps1 -Backup` from the downloaded ZIP kit and make sure you have the BitLocker recovery key available.

- **Dell (Latitude / Precision):** BIOS → Secure Boot → Expert Key Management → `Custom Mode: On` → `db` → **Append from File** → `omb-secureboot.cer`.
- **Lenovo (ThinkPad / ThinkCentre):** BIOS → Security → Secure Boot → Key Management / Custom Mode → `db` → **Append** → `omb-secureboot.cer`.
- **HP (EliteBook / ProBook):** BIOS → Advanced → Secure Boot Configuration → Import Custom Secure Boot keys / Append `db` → `omb-secureboot.cer`.

After enrolling, boot from the [WinPE USB stick](/usb) — `omb-sbcheck.exe` inspects UEFI `db` and confirms readiness:

```text
Manufacturer:    LENOVO
Model:           21HM002CRT (ThinkPad T14 Gen 4)
Secure Boot:     on
OMB certificate: installed in db (sha256: <8 hex chars>)
This laptop is ready for oh my boot_ PXE with Secure Boot.
```
