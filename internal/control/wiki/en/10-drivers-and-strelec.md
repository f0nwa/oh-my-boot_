---
slug: drivers-and-strelec
section: os-scenarios
order: 30
title: WinPE Drivers and Strelec Service Image
summary: Uploading INF driver packages, SHA-256 deduplicated boot.wim builds, and network booting Strelec (SSTR) service images.
keywords: [drivers, winpe, inf, boot.wim, wimlib, strelec, sstr, virtio, vmd]
---

The stock `boot.wim` inside a Windows ISO often lacks drivers for modern NICs, USB-C adapters, or NVMe/RAID controllers (Intel VMD, VirtIO). OMB lets you upload driver packages once and attach them to any Windows or Strelec boot.

## Driver catalog (`/drivers`)

Under [Library → Drivers](/drivers), two upload methods are supported:

- **Driver folder** — pick a local directory on your workstation; the browser uploads the full structure with `.inf`, `.sys`, and `.cat` files.
- **ZIP archive** — upload a vendor driver pack (Dell WinPE Driver Pack, Lenovo, VirtIO, and others).

You can give the package a name and description when uploading it. Click its name in the catalog or choose “Properties and contents” from the card’s `☰` menu to view the `.inf` files. You can search by name or description with `⌘K` and in the driver picker when configuring a boot entry.

Administrators and operators can edit package properties and download driver packages as ZIP archives:

- **Single package** — choose “Download ZIP” in the card’s `☰` menu or inside “Properties and contents”.
- **Selected packages** — check the desired package cards and click “Download ZIP” in the bulk bar.
- **All at once** — click “Download all ZIP” in the `/drivers` page header. Each package is placed into its own clean subfolder inside the archive, ready for `DISM` or re-importing into OMB with the exact same `SHA-256`.

OMB allows up to two concurrent driver exports. If you see a message about the limit, wait for an export to finish and try again.

While a folder or ZIP file is uploading, click “Minimize” to follow its progress at the bottom of the page. Keep the tab open until the transfer finishes. The limit is 4 MiB per `.inf` file and 16 MiB for all `.inf` files in a package. If the total exceeds the limit, split the drivers you need into separate packages.

> [!NOTE]
> For WinPE network deployment, two driver classes are usually enough: **Net** (NIC driver so WinPE can connect to `[ombwinpe]`) and **SCSIAdapter / HDC** (storage controller so Windows Setup sees the drive).

## Attaching drivers and `boot.wim` deduplication

Drivers are selected on the [New boot](/installations/new) form using the **“WinPE drivers”** modal table dialog (`#dlg-winpe-drivers`, opened from the **“Advanced”** card):

- the table displays columns `[✓] Name | file.inf | Class`;
- multi-file packages expand an inline nested list where you can select the entire package or pick individual `.inf` files;
- the dialog footer shows the selected `.inf` counter alongside **“Reset”**, **“Cancel”**, and **“Apply”** buttons.

During the build, `omb-agent` injects the selected drivers into a copy of the active `boot.wim` using `wimlib-imagex` — this works identically for `boot.wim` from the base ISO, when swapping in `boot.wim` from another Windows ISO, or when using a standalone file from the **boot.wim** tab under [Library → Images](/images). Built `boot.wim` files are stored in `/srv/omb/tftp/windows-driver-wims/` with **SHA-256 deduplication** (source `boot.wim` + `.inf` set): if multiple boots share the same `boot.wim` and driver set, the image is neither duplicated on disk nor rebuilt.

Disk space used by configurations is shown in the WinPE configurations table and on [System → Storages](/storages) without double-counting shared `boot.wim` files.

## Strelec service image (`SSTR`)

OMB automatically detects Strelec x64 (`SSTR`) service ISOs during ISO inspection:

1. When creating a boot from a Strelec image, choose the **WinPE 11** or **WinPE 10** edition and optionally attach WinPE driver packages. XML answer file and Autoinstall fields are hidden for Strelec.
2. `omb-agent` adapts `BCD` and builds the connection script using the network wait settings from [System → Network](/network).
3. On the client, drivers load one by one — a single incompatible `.inf` does not abort the boot and is logged to `X:\omb-driver.log`.
4. Share connection and service image mounting steps are recorded in `X:\omb-strelec.log`.

> [!IMPORTANT]
> OMB stores Windows and Strelec configurations in `/var/lib/omb/windows-driver-configs/`. Test HTTP access to `/assets/windows-driver-configs/<ID>/omb-setup.cmd` from the PXE boot subnet. Requests from the management network return `404`.

## Target Windows OS Drivers (by Hardware Model)

In addition to WinPE drivers (network and storage during boot), OMB can automatically inject target Windows OS drivers (chipset, video, Wi-Fi, audio, touchpad) matched by hardware model — without Windows ADK, without PowerShell in WinPE, and preserving Secure Boot:

1. Open [Library → Drivers](/drivers?tab=os) → **OS Drivers (by model)** tab.
2. Upload driver packs (up to 4 GB each via the Web UI) in any way:
   - via the Web UI (**Upload OS drivers** — one or multiple ZIP archives or a folder; you can create an empty pack or upload additional archives into an existing pack, each ZIP extracts into its own subfolder; a built-in CP866 decoder handles Windows ZIP archives created without the UTF-8 flag);
   - via **SMB** (`\\<server>\os-drivers`) or **SFTP** (`sftp://<server>:<port>/os-drivers`) — enable the local file server in [System → Storages](/storages) first (write access requires the `operator` or `admin` role). Copy unpacked model folders into the `os-drivers/` root and click **Rescan** on `/drivers?tab=os`.
3. The `_common` folder is automatically marked for all models. For model-specific packs, assign SMBIOS model patterns (`*` wildcard supported, e.g. `21HD*` or `Latitude 5440`) or pick from models seen in Machines (both `Product` and `Version` are suggested).
4. Click a pack name (or its `☰` menu) to open `/drivers/os/{id}` in the **two-column layout**:
   - **Header:** **“Pack enabled”** toggle, **“Add drivers”** button, and the `☰` menu (`Enable/Disable pack`, `History`, `Download ZIP`, and `Delete pack` for `admin`).
   - **“Contents” workspace (left):** search across folders and the right-hand `.inf` table with an `N / M INF` counter, **“Duplicates”** button with count, subfolder list with toggles, **“New folder…”** button and folder `☰` menu, plus the `.inf` table with interactive chips that jump to duplicates with row highlighting.
   - **Sticky right sidebar:** **“Models & properties”** (the save button appears when edits are made; `_common` mode is chosen **only when creating a pack** and displayed as a read-only chip) and **“Usage”** (linked boot entries marked `manual`/`auto`, cumulative **“Applied”** statistics from `omb_boot.os_driver_pack_stats`, and a **“Recent machines”** button opening a detail dialog).
5. **Managing folders and `.inf` files inside a pack:**
   - create empty subfolders and upload files **into any folder** of the pack using three modes — **`ZIP archives | Folder | Files`** (no archiving required, with file-by-file merge);
   - **auto-disabling empty packs and folders:** an empty pack or subfolder with zero `.inf` files cannot be toggled on until drivers are added; once `.inf` files are uploaded, they are enabled automatically;
   - single and bulk `.inf` deletion: if a subfolder contains only one `.inf`, the subfolder is removed as a whole; otherwise only the selected `.inf` file is removed;
   - move `.inf` files between subfolders by dragging the `⋮⋮` handle, via the bulk bar (**“Select”** → **“Move (N)”**), or via the row menu `☰ → Move…`.
6. In the Windows boot settings, **Auto by model** selects the enabled common packs and all enabled packs with matching SMBIOS patterns. With **Select manually**, the selected enabled packs apply to every machine that starts that installation.

### How Windows drivers are installed

iPXE sends SMBIOS data to `/boot/hello` and fetches `omb-answer.xml` over HTTP when the boot entry provides one. WinPE reads the driver files over SMB. On the server, `/var/lib/omb/os-drivers` is bind-mounted read-only at `/mnt/omb-iso/profiles/os-drivers`. The `omb-setup.cmd` script maps `\\<server>\ombwinpe` as `Y:` and reads the packs from `Y:\os-drivers\<pack>`.

- **Standard Windows Setup.** When serving `omb-answer.xml`, `omb-boot` adds the paths under `offlineServicing → Microsoft-Windows-PnpCustomizationsNonWinPE → DriverPaths`. Setup reads the directories and their subdirectories and adds the INF packages to the target Windows Driver Store. For a standard boot with OS drivers enabled and no custom XML, OMB serves a minimal answer file from `/boot/os-drivers-answer.xml`. A boot with a separate WinPE driver configuration requires an attached answer file for OS drivers. When some pack subdirectories are disabled, Setup receives the enabled subdirectories. INF files in the pack root are skipped.
- **Automatic partitioning with `X:\pe.cmd`.** The script applies the Windows image with `DISM /Apply-Image`. OMB amends the answer file so `pe.cmd` calls `X:\omb-drv.cmd` before `wpeutil.exe reboot`. For a whole pack, the helper runs this command.

```bat
dism.exe /Add-Driver /Image:W:\ /Driver:"Y:\os-drivers\<pack>" /Recurse
```

`W:` is the standard target Windows partition letter in WinPE. When some subdirectories are disabled, DISM gets each enabled subdirectory separately. Root-level INF files are processed in a separate call without `/Recurse`.

### Where to check the result

- **WinPE driver loading.** For Windows Setup, the startup script loads each selected INF from `X:\Windows\System32\omb-drivers\<pack SHA-256>\…` with `drvload` before `wpeinit`. This step logs to `X:\omb-driver.log`.
- **Adding packages to the image.** During automatic partitioning, OMB captures the DISM output in `W:\Windows\Panther\omb-drivers.log`. After reboot, the file is available at `%WINDIR%\Panther\omb-drivers.log`. Status for a whole pack can appear in Boot history. The server rejects the `pack/subdirectory` label sent for an individual subdirectory, so check the DISM log for that result. When install reporting is enabled and `OMBReport` runs, the OEM driver list and the log tail appear in Report history.
- **OS drivers.** On the machine card (`/events/machines/{id}`), an **“OS drivers”** row displays link chips to applied `/drivers/os/{id}` packs and opens a dialog with the DISM exit code table and the full `omb-drivers.log`.
- **Driver selected for a device.** DISM exit code `0` confirms the package was added to the image. Windows Plug and Play selects an INF for the device when Windows starts. Check Device Manager and `%WINDIR%\INF\setupapi.dev.log` for that result. [Microsoft SetupAPI log documentation](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/setupapi-device-installation-log-entries)

### Folder Rules and Rescan Discovery

Example folder layout under `/var/lib/omb/os-drivers/` (root of SMB `\\<server>\os-drivers` and SFTP `/os-drivers`):

```text
os-drivers/
├── _common/                  # shared drivers for all models
│   ├── Chipset/
│   └── Network/
├── ThinkPad_T14_Intel/       # model/platform-specific pack
│   ├── Audio/
│   ├── Graphics/
│   └── WLAN/
└── Latitude_5440/
    └── ...
```

- **Top-level folder names (`slug`):** only ASCII letters, digits, `_`, `-`, and `.` are allowed (up to 120 characters; names starting with `.` are rejected). Folders containing spaces, non-ASCII characters, or symlinks are skipped during rescanning.
- **Subfolder names and non-ASCII paths:** the semantic name of a category subfolder (`Video`, `Audio`, `01_gpu`, etc.) does not matter to Windows Setup or `DISM` — they scan recursively for `.inf` files and resolve referenced files from inside each `.inf`, while pack matching uses SMBIOS model patterns. However, **characters and path length do matter**:
  - subfolders containing non-ASCII characters (in the folder name itself or in nested paths) are marked with an **amber dot** in the UI;
  - in English WinPE, `dism.exe` and `cmd.exe` may skip non-ASCII paths — especially when some subfolders are toggled off, causing OMB to pass explicit `Y:\os-drivers\<pack>\<subfolder>` paths to `X:\omb-drv.cmd` and `<DriverPaths>` instead of the pack root;
  - long non-ASCII names combined with deep nesting can push paths close to the Windows `MAX_PATH` limit (259–260 characters).
  - **Recommendation:** use short ASCII subfolder names without spaces (`video`, `audio`, `chipset`, `wlan`, `usb`, `firmware`, etc.). You can rename an existing top-level subfolder directly on the pack page via `☰ → Rename…` without breaking drivers. If the amber dot remains after renaming, nested subfolders inside still contain non-ASCII names.
- **Contents:** upload **unpacked** drivers (`.inf`, `.sys`, `.cat`, `.dll`). `.zip` archives and `.exe`/`.msi` installers are not extracted during `offlineServicing`. Verify unpacked `.inf` count on the server with:
  ```bash
  find /var/lib/omb/os-drivers/<slug> -iname '*.inf' | wc -l
  ```
- **Defaults on first discovery:**
  - the `_common` folder is automatically marked as **For all models (`_common`)**;
  - for all other folders, `_` and `-` are replaced with spaces for the display title (for example, `ThinkPad_T14_Intel` → `ThinkPad T14 Intel`), and `*<Title>*` is added as the initial SMBIOS model pattern (refine it via **Models & properties**).
- **Subsequent rescans:** refresh `.inf` counts, file counts, and sizes (keeping your custom title, description, and model patterns), while folders deleted over SMB or SFTP are automatically removed from the Web UI list.

### How to Write SMBIOS Model Patterns

During automatic matching, `omb-boot` compares each pattern line against the **entire string** (case-insensitive; `*` matches any sequence of characters) across these SMBIOS candidates from the machine:

1. `Product` (for example, `Latitude 5440`);
2. `Version` (when present in SMBIOS);
3. `Manufacturer` + space + `Product` (for example, `Dell Inc. Latitude 5440`);
4. `Manufacturer` + space + `Version`;
5. `Manufacturer` (for example, `Dell Inc.`).

Practical guidelines (using `Dell Inc. Latitude 5440` as an example):

- **Recommended — match `Product`:** `Latitude 5440` (or `Latitude 5440*` if suffixed variants like `Latitude 5440 Rugged` exist). This matches the exact model without catching neighboring models (`5450`, `5420`, `5521`) and does not depend on whether BIOS reports `Dell Inc.` or `Dell`.
- **A bare number without wildcards will not match:** `5440` does not match `Latitude 5440` because patterns match the full candidate string.
- **Avoid overly broad wildcards:** `*5440*` works, but may accidentally match an unrelated model or vendor that contains `5440`.
- **Same-series Intel/AMD variants:** on some vendors (such as Lenovo ThinkPad), SMBIOS `Version` is identical across Intel and AMD variants while the 4-character model prefix in `Product` differs (e.g., `21HD*` vs `21J3*`). Match against the actual `Product` value seen under Machines.

Below the pattern field, you can click suggestions from Machines and verify the live **Matches patterns: …** summary immediately.

### Fast Local Copy from a Mounted SMB Share

If unpacked drivers already live on an SMB share mounted on the OMB server (`/mnt/omb-smb/<key>`), copy them locally on the server instead of routing through a workstation:

```bash
# 1. Find the mounted SMB share path
mount -t cifs

# 2. Copy unpacked model folders into /var/lib/omb/os-drivers/
sudo rsync -rt --info=progress2 \
  --exclude='.DS_Store' --exclude='._*' --exclude='Thumbs.db' --exclude='desktop.ini' \
  /mnt/omb-smb/<key>/Drivers/ \
  /var/lib/omb/os-drivers/

# 3. Set OMB ownership and permissions (for WinPE, SFTP, and SMB)
sudo chown -R root:omb-images /var/lib/omb/os-drivers/
sudo find /var/lib/omb/os-drivers/ -type d -exec chmod 2775 {} +
sudo find /var/lib/omb/os-drivers/ -type f -exec chmod 0664 {} +
```

> [!NOTE]
> If non-ASCII subfolder names on an SMB share appear as `????????`, the server is missing the `nls_utf8` kernel module. Install `sudo apt-get install -y linux-modules-extra-$(uname -r)` and restart the share `.mount` unit — `omb-agent` automatically enables `iocharset=utf8`. OVA/QCOW2 appliances include `nls_utf8` out of the box.

## Comparing, searching, and deduplicating drivers

When indexing WinPE packages and OS driver packs, OMB automatically parses every `.inf` file and extracts its metadata:

- `DriverVer` (driver date and version), `Provider`, and `Class`;
- `SHA-256` checksum (rendered as an interactive `.sha-chip`) and file date;
- all supported `Hardware ID` entries (`PCI`, `USB`, `ACPI`, `HDAUDIO`, `INTELAUDIO`, `HID`, `SCSI`, `BTH`).

Click **“Compare & search”** in the `/drivers` header, or click **“Duplicates”** (with its match counter) on `/drivers/os/{id}`:

- **Duplicate grouping.** OMB identifies exact copies by SHA-256. To compare different version numbers, it requires a shared hardware ID, matching class and provider, and a matching `ExtensionId` for extensions. When these details are missing, OMB checks only for exact copies.
- **Side-by-side folder pair comparison:** lists only matching `.inf` files with their `.sha-chip` on a single line, versions and dates, and `● newer` / `● older` badges. Quick buttons **“Select older”**, **“Select newer”**, and **“Clear selection”** mark redundant copies in one click.
- **Targeted cleanup (`admin`):** remove duplicate `.inf` files, duplicate OS subfolders, or unused WinPE packages directly from the dialog.
- **Cross-catalog search:** search across all driver packs by `Hardware ID`, `SHA-256`, driver version, or `.inf` filename.
