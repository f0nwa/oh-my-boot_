# Secure Boot: why oh my boot_ boots without turning it off

## In short

With Secure Boot on, firmware runs only programs signed with a trusted key. The enrolled keys depend on the model and firmware settings: a Windows key may be present while the Microsoft key for third-party loaders is absent. oh my boot_ uses a signed chain in which each executable stage is verified before it runs. Secure Boot can stay on when the firmware trusts the third-party loader key.

Some other PXE tools, such as iVentoy, boot the machine with their own unsigned loader. The firmware refuses it, so Secure Boot has to be turned off or a key added by hand on each machine.

## The boot chain

Think of a relay: each loader's signature is checked before control passes to it.

```
UEFI firmware (trusts the third-party UEFI CA 2011 or 2023)
  └─ ipxe-shim.efi        signed by Microsoft (third-party UEFI CAs 2011 and 2023)
       └─ ipxe.efi        signed with the iPXE project key, built into the shim
            ├─ Windows:    wimboot       signed with the iPXE key
            │                └─ Windows boot loader from boot.wim, signed by Microsoft
            ├─ Ubuntu:     Ubuntu's shim  signed by Microsoft
            │                └─ kernel signed by Canonical; GRUB is not used
            ├─ Linux ISO:  distro shim (bootx64.efi) signed by Microsoft (+ OMB auto-sign when UEFI CA is active)
            │                └─ distro kernel (Debian, Live, RHEL/Fedora, RED OS, Astra, ALT)
            └─ Memtest86+: memtest64.efi auto-signed by OMB's active UEFI CA on menu publish
```

1. **Firmware → shim.** A UEFI machine gets `ipxeboot/x86_64-sb/ipxe-shim.efi` from the server over the network (`sb` stands for Secure Boot). It is a small intermediate loader from the official iPXE build, signed by Microsoft. The firmware checks the signature with its Microsoft key and runs it.
2. **shim → iPXE.** The shim carries the iPXE project certificate (“iPXE Secure Boot CA”). It loads the `ipxe.efi` next to it, checks that it is signed with that key and runs it. From here iPXE works: it shows the menu and downloads the installation files over HTTP.
3. **iPXE → Windows.** To install Windows, iPXE runs wimboot (`windows/wimboot`, version 2.9.0), also signed with the iPXE key. wimboot places boot.wim in memory and starts the Windows boot loader from it, signed by Microsoft itself.
4. **iPXE → Ubuntu.** iPXE downloads the kernel and initrd. Its `shim` command configures Ubuntu's Microsoft-signed shim (`ubuntu/bootx64.efi`) for kernel verification under Secure Boot, and iPXE then boots the kernel. The current menu item does not use GRUB. With Secure Boot off, the `shim` command does nothing and does no harm.
5. **iPXE → Unified Linux pipeline (`linux_iso`) and Memtest86+.** For Linux distributions (`Debian`, Live Linux, `RHEL`/`Rocky`/`AlmaLinux`/`Fedora`, `RED OS`, `Astra Linux`, `ALT Linux`), iPXE passes the distribution's signed `bootx64.efi` via `shim`; when a custom OMB UEFI CA certificate is active under **System → Certificates**, `omb-control` automatically appends its signature (`secureboot.SignPEAppend`) on menu publish and stages `/srv/omb/tftp/linux-shim/<id>/<sha>/bootx64.efi`. For `Memtest86+`, `memtest64.efi` is similarly auto-signed and staged under `/srv/omb/tftp/memtest/<id>/<digest>/`.

### Who decides whether each stage can run

```mermaid
flowchart TD
    A[PXE server: transfers ipxe-shim.efi over TFTP] --> B{Firmware: is the shim signature<br/>allowed by db and absent from dbx?}
    B -->|No| X[Rejected before shim starts:<br/>no menu]
    B -->|Yes: third-party CA 2011 or 2023| C{Running shim: does the ipxe.efi signature<br/>match its embedded iPXE certificate?}
    C -->|No| Y[Rejected before iPXE starts:<br/>no menu]
    C -->|Yes| D[iPXE: fetches the menu over HTTP]
```

| Stage | Checker | Trust used | If validation fails |
|---|---|---|---|
| First EFI image, `ipxe-shim.efi` | Laptop firmware | Its `db` and `dbx`; our shim has alternative signatures from the third-party Microsoft UEFI CAs 2011/2023 | The shim cannot start even if TFTP transferred the file |
| `ipxe.efi` | The running iPXE shim | The iPXE public certificate embedded in shim | iPXE cannot start; adding a certificate only inside shim cannot fix a failure at the previous stage |
| Windows, Ubuntu, Linux ISO, or Memtest86+ menu entry | The loaders in that branch | The iPXE chain for `wimboot`; the distribution's signed shim (plus OMB's UEFI CA signature if active) for Ubuntu and `linux_iso`; auto-signed `memtest64.efi` for `Memtest86+` | Failure occurs after the menu; its message depends on the stage |

`db` contains allowed certificates and hashes; `dbx` contains denials, which take precedence. `PK` establishes platform ownership and `KEK` authorizes changes to `db` and `dbx`: placing a certificate only in `PK` or `KEK` does not authorize an EFI image to run. Our shim needs a match for **one** of its signatures, not both. **Windows UEFI CA 2023** and the third-party **Microsoft UEFI CA 2023** are distinct certificates; the Windows certificate alone does not authorize the iPXE shim. [UEFI: image validation and signature databases](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: certificate roles](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/windows-secure-boot-key-creation-and-management-guidance?view=windows-11), [iPXE: shim and iPXE boot order](https://ipxe.org/secboot).

Secure Boot validates executable boot stages, but **not every file transferred over the network**: receiving a menu, `initrd`, ISO, or `boot.wim` does not by itself mean that firmware verified all of its contents. A TFTP failure is a transfer problem, not a Secure Boot rejection. [iPXE: TFTP, shim, and menu roles](https://ipxe.org/secboot).

For diagrams comparing this path with Debian shim → GRUB and a possible direct Windows boot manager path, see the [network boot paths guide (in Russian)](../secure-boot-boot-paths.md).

Legacy BIOS machines get `ipxeboot/x86_64/undionly.kpxe`. BIOS has no Secure Boot and checks no signatures.

## What this means in practice

- **The current deployment uses prebuilt signed files.** A custom UEFI loader can run with Secure Boot if we sign it with our private key and enroll the corresponding certificate in each machine's firmware `db`. Without that trust, firmware rejects a custom build. Deploying our own trust across the fleet would require key management and verification of the full boot chain.
- **For Legacy BIOS a custom build is fine**, since Secure Boot is not involved.
- **Everything started from the menu must also pass signature validation.** Windows and Ubuntu are signed in the current chain, and OMB automatically appends its active UEFI CA signature to `linux_iso` shims and `Memtest86+` on menu publish. For arbitrary third-party EFI utilities, use `sudo omb sb-sign`; Secure Boot rejects unsigned executables.
- **Drivers we add to WinPE do not affect booting.** Windows checks them, not the firmware.

### Threat model and choosing trust

Secure Boot checks whether loader signatures are acceptable, but it does not prevent OS reinstallation and does not replace physical access control, a BIOS password, or USB/PXE boot restrictions. Even with narrow internal trust, the remaining Windows keys usually allow a signed Windows installation medium to boot.

- **An internal certificate is preferable for a managed fleet.** Enroll its public part in each machine's `db` and sign the first EFI image with the corresponding private key. This narrows third-party loader trust to our infrastructure, but requires key management, certificate deployment, and validation of the full chain.
- **Trusting Microsoft's third-party UEFI CA is a practical compromise in the current OMB scheme.** Secure Boot stays on, but firmware accepts not only our shim: it also accepts other Microsoft-signed loaders that have not been revoked through `dbx`. For a long-term scheme with narrower trust, use an internal certificate.
- **Turning Secure Boot off temporarily is only a controlled servicing scenario.** While it is off, firmware does not check loader signatures at all, so this is not safer than trusting the third-party CA. Use it only with controlled physical access and turn protection back on after installation.

You can [choose a UEFI driver](#choosing-a-uefi-driver) for a network adapter or dock. Both options use a signed shim.

### Our own keys and exporting laptop keys

Windows can read `PK`, `KEK`, `db`, and `dbx`. These contain public certificates, hashes, and revocation lists, not the private keys used to sign EFI files. In an elevated PowerShell, save them to an accessible folder:

```powershell
foreach ($name in 'PK','KEK','db','dbx') {
    $path = Join-Path $env:TEMP "secureboot-$name.bin"
    [IO.File]::WriteAllBytes($path, (Get-SecureBootUEFI -Name $name -ErrorAction Stop).Bytes)
    Write-Host $path
}
```

For our own boot chain, we can generate a key pair, enroll its **public certificate** in each laptop's firmware `db`, and sign the **first EFI image** on the server with its private key. A custom shim can embed a certificate to verify the second stage. Modifying the current shim invalidates its Microsoft signatures, so a custom build needs a signature already trusted by firmware. A certificate embedded in shim does not replace firmware `db` trust for shim itself. Changing `db` on a deployed machine requires a permitted firmware procedure or an authenticated update; the method depends on the model. Preserve the Windows keys and the `db`/`dbx` update path. Before changing Secure Boot settings, make sure the BitLocker recovery key is available and suspend protection when needed. [Microsoft: Secure Boot key model](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/windows-secure-boot-key-creation-and-management-guidance?view=windows-11), [Get-SecureBootUEFI](https://learn.microsoft.com/en-us/powershell/module/secureboot/get-securebootuefi), [UEFI: updating `db`](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: BitLocker and Secure Boot database changes](https://learn.microsoft.com/en-us/windows/security/operating-system-security/data-protection/bitlocker/bitlocker-overview-and-requirements-faq).

**Appending to `db` and replacing it are different operations.** Append keeps the existing entries, producing `Windows keys + vendor keys + our certificate`. Replace installs the supplied set instead: if it contains only our certificate, Windows may stop booting. `Set-SecureBootUEFI -AppendWrite` requests an append, but the flag alone does not authorize a change to a protected variable: a deployed machine needs an authenticated update or a permitted action in firmware setup. [UEFI: updating `db`](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: `-AppendWrite`](https://learn.microsoft.com/en-us/powershell/module/secureboot/set-securebootuefi).

| Vendor | Confirmed by documentation / hardware testing | Remaining checks |
|---|---|---|
| Dell | Some Latitude manuals distinguish `Append from File` from `Replace from File`; turning off `Custom Mode` discards custom changes | Menu labels, certificate format, and whether the entry persists across a reboot |
| Lenovo (ThinkPad) | **Verified on real ThinkPad hardware (2026-12-07):** `Security → Secure Boot → Key Management → Authorized Signature Database (DB) → Enroll DB` → pick FAT32 USB stick → `omb-secureboot.cer` (not `._omb-secureboot.cer` if prepared on macOS). Enabling `Custom Mode` beforehand is not required; enrollment appends without replacing factory keys; the **GUID Setting** (`SignatureOwner GUID`) dialog accepts an empty `Enter`; after `F10`, PXE boot with Secure Boot enabled succeeds. `Restore Factory Keys` erases the added key | Verify other lines (ThinkCentre) and BitLocker impact as needed |

**Why Lenovo ThinkPad prompts for `GUID Setting` (`SignatureOwner GUID`):** per the UEFI specification, every `EFI_SIGNATURE_DATA` entry in `db` stores a 16-byte `SignatureOwner` GUID alongside the certificate. Packed `.esl` files already include this GUID; when enrolling a raw `.cer`, ThinkPad firmware prompts the operator (pressing **Enter** with an empty field works, or you can enter the `Owner GUID` from **System → Certificates** / `README.txt` or any valid GUID). This is purely a local administrative label in NVRAM: it **never leaves the machine over the network**, is **not part of cryptographic signature verification**, **does not affect per-machine boot delivery in OMB**, and **creates no collisions or security bypasses** (using the same GUID across all laptops is standard UEFI practice).

[Example Dell Latitude manual](https://www.dell.com/support/manuals/en-us/latitude-15-5590-laptop/latitude_5590_om/secure-boot-screen-options?guid=guid-10e2d556-4d8c-40f5-a192-a95aa791e1a1&lang=en-us), [Lenovo ThinkPad Secure Boot paper](https://download.lenovo.com/pccbbs/mobiles_pdf/lenovo_thinkpad_x250_bios_security_white_paper.pdf). These documents establish behavior for the **named models**, not every Dell or Lenovo.

### Custom OMB Secure Boot certificate

Under **System → Certificates** you can configure an internal signing certificate for OMB bootloaders:

- **Three provisioning modes:** generate a self-signed RSA-3072 certificate directly in the panel, create a CSR to be signed by an internal CA, or import an existing certificate and private key pair.
- **Dual-signing (append):** activating a certificate backs up the original managed bootloaders (`ipxeboot/x86_64-sb/shimx64.efi`, `ipxe.efi`, `snponly.efi`, `windows/wimboot`, `ubuntu/bootx64.efi`) under `/var/lib/omb/agent/secure-boot/originals` and appends the OMB Authenticode signature while keeping existing Microsoft and iPXE signatures intact. On every menu publish, `omb-control` also automatically dual-signs `linux-shim/<id>/<sha>/bootx64.efi` and `memtest/<id>/<digest>/memtest64.efi`. Machines trusting Microsoft UEFI CA and machines with the OMB certificate in `db` both boot seamlessly. Disabling the certificate restores the stock files.
- **Key protection:** the private key is encrypted with AES-256-GCM using `/etc/omb/secrets.key` and stored only in `omb_control`. The agent persists only public metadata (`/var/lib/omb/agent/secure-boot/state.json`).
- **Re-issuing, re-signing, and certificate archive:** when replacing a certificate (via generation, CSR completion, or key pair import), all managed TFTP bootloaders are automatically re-signed on top of the clean stock originals from `/var/lib/omb/agent/secure-boot/originals` (previous OMB signatures do not accumulate); laptops without the Microsoft 3rd-party CA will need the new `.cer` appended to `db`. Use **Re-sign all** if bootloaders under `/srv/omb/tftp/` were updated by a `.deb` package. Previous certificates remain in the **Certificate archive** (in `omb_control.secure_boot_certs` with their encrypted private key), where you can download `.cer`, roll back to an earlier certificate with automatic bootloader re-signing, or permanently delete the entry.
- **USB kit export:** directly under **System → Certificates** (`/certificates`) you can download the lightweight `omb-secureboot-kit.zip` (~6 KB, with no WinPE images or server cache) containing `omb-secureboot.cer`, `omb-secureboot.esl`, `omb-secureboot.pem`, `Check-OMB-SecureBoot.ps1`, and `README.txt`, or individual `.cer`, `.esl`, and `.pem` files to append to client `db` databases. With factory `PK`/`KEK` keys enrolled, writing to `db` from WinPE/Windows is not permitted even with Secure Boot disabled — the certificate is enrolled manually via *Append* in BIOS.
- **Signing arbitrary EFI binaries from the CLI:**

```bash
sudo omb sb-sign /path/to/loader.efi -o /path/to/loader-signed.efi
# or sign in place:
sudo omb sb-sign /path/to/loader.efi
```

The command appends a signature using the active OMB certificate, preserves existing signatures, and verifies the signed output before writing it atomically.

## If a machine does not boot

### What it looks like

On the machine's screen, after the lines about downloading the loader:

```
NBP file downloaded successfully.
BdsDxe: failed to load Boot0001 "UEFI PXEv4 ..." : Access Denied
```

The machine then tries IPv6 or the next boot device, and our menu never appears. Other models say “Security Violation” or “Image authorization failed” instead of “Access Denied”.

On **Activity**, **Firmware rejected the loader** appears if the client received `ipxe-shim.efi` or `snponly-shim.efi` and did not request the next EFI file within about 30 seconds. Check the client screen. If the firmware reports `Access Denied` or `Security Violation` after downloading shim, check the keys in `db` and the revocation list `dbx`.

### Why

With Secure Boot on, the firmware starts a file only if its signature is allowed by its trust database (`db`) and not blocked by `dbx`. Since 29 October 2026 our `ipxe-shim.efi` has two signatures, **Microsoft Corporation UEFI CA 2011** and **Microsoft UEFI CA 2023**, both for third-party loaders. Firmware that trusts only Windows keys still rejects it before the shim starts.

A certificate embedded in the shim does not make firmware trust that shim: firmware checks it before it can run. Trust for the first EFI image must be in firmware `db`; using our own signature means enrolling its public certificate in each machine's `db`. A Ventoy loader signed only by a third-party UEFI CA gets the same refusal on a laptop without that CA. Ventoy's “Enroll key” works only after the shim has started, so it does not help here.

### What to do

Any one of the three, once per machine.

**1. Allow Microsoft's key for third-party loaders (practical for the current scheme).** In the Secure Boot settings turn on the option about “3rd party” or “Microsoft UEFI CA”. Secure Boot stays on, and the machine trusts signed shims: ours and Linux ones. Names depend on the model and BIOS version; examples:

| Vendor | Where to look |
|---|---|
| Lenovo (ThinkPad, ThinkCentre) | Security → Secure Boot → “Allow Microsoft 3rd Party UEFI CA” → On |
| Dell | Secure Boot → “Enable Microsoft UEFI CA” (on some models under Expert Key Management) |
| HP | Advanced → Secure Boot Configuration → “Enable MS UEFI CA key” |
| Microsoft Surface | UEFI → Security → Secure Boot → “Microsoft & 3rd party CA” |

When enabling the third-party Microsoft UEFI CA is not permitted or the BIOS option is unavailable, use the custom OMB Secure Boot certificate with a lightweight FAT32 USB stick using the kit from **System → Certificates** (see [below](#preparing-a-fat32-usb-stick-with-the-omb-certificate)).

If there is no such option, look for a key mode like “Factory Keys” or “Restore Factory Keys”: on some models the standard set already contains the key.

**2. Add our loader to the trusted list by hand.** Some BIOSes offer “Enroll EFI Image”, “Add Trusted File” or “Append Image Hash”. Copy `ipxe-shim.efi` from the server (`/srv/omb/tftp/ipxeboot/x86_64-sb/`) to a FAT32 USB stick, pick it in that BIOS option and save. The firmware remembers the fingerprint of exactly this file; if the shim on the server is updated, repeat this. Not every vendor has the option, and it usually works only from a USB stick or disk, not over the network.

**3. Turn Secure Boot off.** Use this only on a test bench or for controlled servicing: it turns the protection off completely, and firmware stops checking loader signatures. Turn Secure Boot back on after installation; Windows boots with it. This is not a safer alternative to trusting the third-party CA.

### Preparing a FAT32 USB stick with the OMB certificate

**System → Certificates (`/certificates`)** generates a lightweight ZIP kit `omb-secureboot-kit.zip` (~6 KB, with no WinPE images and no server cache), and also provides direct downloads for `omb-secureboot.cer`, `omb-secureboot.esl`, and `omb-secureboot.pem`. The USB stick is not bootable as an OS — it only carries the certificate file for BIOS Setup.

**Archive contents:**

| File | Purpose |
|---|---|
| `omb-secureboot.cer` | Public certificate (DER) for most BIOS menus (Dell, Lenovo, HP) |
| `omb-secureboot.esl` | UEFI `EFI_SIGNATURE_LIST` with OMB Owner GUID (for firmware requiring `.esl`) |
| `omb-secureboot.pem` | Text PEM for scripts and auditing |
| `Check-OMB-SecureBoot.ps1` | Checks `db` and backs up `PK`/`KEK`/`db`/`dbx` (`-Backup`) from Windows |
| `README.txt` | Quick reference for FAT32 preparation and per-vendor BIOS enrollment |

**Formatting the USB stick (FAT32, MBR or GPT):** UEFI firmware file pickers only read FAT32 partitions (either MBR or GPT works). Extract the archive directly to the root of the stick without creating an extra nested folder.

- **Windows:**
  - File Explorer: right-click the USB drive → **Format** → File system: **FAT32** → Start.
  - If the drive is larger than 32 GB and Explorer does not offer FAT32, run in an elevated Command Prompt: `diskpart` → `list disk` → `select disk N` → `clean` → `convert gpt` → `create partition primary size=1024` → `format fs=fat32 quick` → `assign`.
  - Extract the ZIP archive to the root of the drive (for example, `E:\omb-secureboot.cer`).
- **macOS:**
  - Disk Utility: select the drive → **Erase** → Format: **MS-DOS (FAT)**, Scheme: **GUID (GPT)** or **MBR**.
  - Or via Terminal: `diskutil list` → `diskutil eraseDisk FAT32 OMBUSB MBRFormat /dev/diskN`, then `unzip omb-secureboot-kit.zip -d /Volumes/OMBUSB/` and eject safely.
- **Linux:**
  - Identify the device: `lsblk -o NAME,SIZE,MODEL,TRAN`.
  - Format as FAT32: `sudo wipefs -a /dev/sdX && echo ',,0c,*' | sudo sfdisk /dev/sdX && sudo mkfs.vfat -F 32 -n OMBUSB /dev/sdX1`.
  - Mount and extract to the root: `sudo mount /dev/sdX1 /mnt && sudo unzip omb-secureboot-kit.zip -d /mnt && sudo umount /mnt`.

**Enrolling the certificate in BIOS Setup (always Append, never Replace):**

With factory `PK`/`KEK` keys enrolled, writing the OMB certificate to `db` from WinPE or Windows is not permitted — even with Secure Boot disabled. On BitLocker-protected machines, keep your recovery key handy and back up `PK`/`KEK`/`db`/`dbx` first with `powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1 -Backup`.

- **Dell (Latitude / Precision):** BIOS (`F2`) → Secure Boot → Expert Key Management → `Custom Mode: On` (disabling `Custom Mode` discards custom changes) → `db` → **Append from File** → `omb-secureboot.cer`. Confirm `Secure Boot: Enabled`, save, and PXE boot (`F12`).
- **Lenovo (ThinkPad / ThinkCentre):** BIOS (`F1`) → Security → Secure Boot → Key Management → **Authorized Signature Database (DB)** → **Enroll DB** (on some models: `Custom Mode` → `db` → **Append**) → select the USB stick and `omb-secureboot.cer` (not `._omb-secureboot.cer` if prepared on macOS). In the **GUID Setting** (`SignatureOwner GUID`) dialog, pressing **Enter** with an empty field works. Do not run **Restore Factory Keys** — it erases the added certificate. Save (`F10`) and boot via PXE (`F12`).
- **HP (EliteBook / ProBook):** BIOS (`F10`) → Advanced → Secure Boot Configuration → custom key mode / Import Custom Secure Boot keys → **Append `db`** → `omb-secureboot.cer`. Save settings and PXE boot (`F9`).
- **ASUS / MSI / Other UEFI:** Security / Boot → Secure Boot → Key Management → switch to **Custom** mode → Authorized Signatures (`db`) → **Append / Update** → choose `Public Key Certificate` or `EFI Signature List` → select `omb-secureboot.cer` or `omb-secureboot.esl`.

After enrolling and rebooting, you can also verify that the certificate is present in `db` from Windows by running `powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1`.

### Other causes

- **Firmware with empty keys.** Virtual machines sometimes use firmware without Microsoft's keys. In Proxmox, “Pre-Enroll keys” must be ticked when creating the EFI disk.
- **The TFTP step is red, not iPXE.** Then the loader never reached the machine and Secure Boot is not involved: check the network and DHCP settings.

### How to reproduce on a virtual machine

Strict “Secured-core” firmware can be built for a test VM in Proxmox, which helps to check the panel or a new loader version. On the Proxmox host:

```
# a diskless VM booting from the network only; use the bridge PXE runs on
qm create 950 --name sb-strict-test --machine q35 --bios ovmf --cores 2 --memory 4096 \
  --net0 virtio,bridge=vmbr0 --boot order=net0 \
  --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=1
qm set 950 --rng0 source=/dev/urandom

# a fresh virt-firmware: the Proxmox package lacks the needed flags
apt install -y python3-venv
python3 -m venv /root/vf-26.10
/root/vf-26.10/bin/python -m pip install 'virt-firmware==26.10'

# Windows-only keys: no Microsoft UEFI CA
/root/vf-26.10/bin/virt-fw-vars --input /usr/share/pve-edk2-firmware/OVMF_VARS_4M.fd \
  --output /root/sb-windows-only.fd \
  --enroll-microsoft --microsoft-db win11 --microsoft-kek all --sb

# write it to the stopped VM's EFI disk and start it
dd if=/root/sb-windows-only.fd of=$(pvesm path local-lvm:vm-950-disk-0) bs=1M conv=notrunc
qm start 950
```

The VM gets “Access Denied”, like a Secured-core laptop. In `virt-firmware` 26.10, the `win11` profile includes the Windows 2011 and 2023 certificates but excludes the Microsoft UEFI CA certificates for third-party loaders. To check fix 1, build the keys with `--microsoft-db all` instead of `win11`, write them with the same `dd` command and start the VM: the menu loads with Secure Boot on. Verified on 23.10.2026. On the test host on 28.10.2026, VM 950 also needed VirtIO RNG for OVMF to expose network boot.

## The 2011 and 2023 keys

Microsoft is rotating its Secure Boot keys: **Microsoft UEFI CA 2023** is replacing **Microsoft Corporation UEFI CA 2011**, both for third-party loaders. Firmware does not check key expiry, so loaders signed with the 2011 key keep working wherever that key is in db.

What was checked on the test server:

- **Since 29 October 2026** the server serves the [official iPXE shim 16.1](https://github.com/ipxe/shim/releases/tag/ipxe-16.1), signed by Microsoft Corporation UEFI CA 2011 and Microsoft UEFI CA 2023. SHA-256: `5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf`. Both signatures were checked with `sbverify --list`. Its loaded sections and embedded iPXE certificate matched the previous shim. The iPXE-signed `ipxe.efi` and `snponly.efi` from v2.0.0 were not changed.
- **TFTP and VM boots were checked:** `ipxe-shim.efi` and `snponly-shim.efi` serve that SHA-256 (`5eecca27…`). On 1–2 December 2026, all three `db` key sets were verified on VM 950 (`sb-strict-test`, OVMF with Secure Boot enabled, built with `virt-fw-vars` 26.10): third-party **Microsoft UEFI CA 2023** only (SHA-256 `72094621…`) booted the `oh my boot_` menu; third-party **Microsoft Corporation UEFI CA 2011** only (SHA-256 `a6bd6174…`) booted the `oh my boot_` menu; **Windows-only** (`win11`) received `Access Denied` with no `snponly.efi` request and showed “Firmware rejected the loader” in OMB after 30 s.
- **We cannot add a Microsoft signature ourselves.** Microsoft signs with its private key. Modifying an already signed shim invalidates its existing signatures. We can sign our own build with our own key, but its public certificate must be enrolled in firmware `db` for the first boot stage.
- **The new shim does not help a Windows-only `db`.** Such firmware has Windows keys but neither third-party CA. It still needs the BIOS option or the custom OMB Secure Boot certificate enrolled in `db`.
- The dual signature matters for firmware that trusts only the 2023 third-party CA. Certificate expiry alone does not force rejection; the firmware checks `db` trust and `dbx` revocations.

Both pinned download sources are in the [boot assets guide](../../deploy/boot-assets/README.md).

## Choosing a UEFI driver

`ipxe.efi` uses iPXE network card drivers. `snponly.efi` uses the firmware driver. If a machine cannot open the menu, try the other driver on its machine page and check the result in **Activity**. See [setting the driver for a machine, group, or network](control-installation.md#uefi-network-driver).

## How to check what the server serves

The signatures can be seen in the files themselves, for example with `strings -a`:

- `/srv/omb/tftp/ipxeboot/x86_64-sb/ipxe-shim.efi` contains `Microsoft Corporation UEFI CA 2011` and `iPXE Secure Boot CA`;
- `/srv/omb/tftp/ipxeboot/x86_64-sb/ipxe.efi` contains `iPXE Secure Boot Automatic Code Signing`;
- `/srv/omb/tftp/windows/wimboot` is `wimboot v2.9.0` with a signature in the file.

More: [iPXE — UEFI Secure Boot](https://ipxe.org/secboot), [the shim command](https://ipxe.org/cmd/shim).
