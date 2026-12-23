# Images: OMB image catalog and storage

[Русская версия](../images-installation.md). For boot entries and menu publishing, use the [Control guide](control-installation.md#boot-entries-and-menu).

Images catalogs ISO, WIM, and ESD files in `omb_images` and serves a local API at `/run/omb-images/images.sock`. To add an image to the menu, create a boot entry and publish the draft. Preparation starts when you save the entry.

## First installation

Prepare Boot, Agent and PostgreSQL using the [server guide](../installation.md). These commands are for a new server. Preserve the database, configuration and registered storage on the existing stand.

Build from the repository root:

~~~sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/omb-images ./cmd/omb-images
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/omb-imagesctl ./cmd/omb-imagesctl
~~~

Copy `dist` and `deploy` to the server. Run the server commands from their parent directory in Bash as root:

~~~sh
install -m 0755 dist/omb-images dist/omb-imagesctl /usr/local/bin/
useradd --system --user-group --home-dir /var/lib/omb/images --shell /usr/sbin/nologin omb-images
install -d -m 0750 -o root -g root /etc/omb
install -d -m 0750 -o omb-images -g omb-images /var/lib/omb/images
install -d -m 2770 -o root -g omb-images /var/lib/omb/images/iso
install -d -m 0755 -o root -g root /mnt/omb-smb-upload
runuser -u postgres -- psql -v ON_ERROR_STOP=1 -c 'CREATE ROLE "omb-images" LOGIN'
runuser -u postgres -- createdb --owner=omb-images omb_images
runuser -u omb-images -- psql -v ON_ERROR_STOP=1 --dbname=omb_images < deploy/sql/images.sql
~~~

The guard protects an existing configuration file:

~~~sh
(
  set -eu
  test ! -e /etc/omb/images.env
  cat > /etc/omb/images.env <<'ENV'
OMB_IMAGES_DATABASE_URL="host=/var/run/postgresql dbname=omb_images user=omb-images"
ENV
  chmod 0640 /etc/omb/images.env
)
install -m 0644 deploy/systemd/omb-images.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now omb-images.service
~~~

Install Control using [its guide](control-installation.md). Its unit includes `SupplementaryGroups=omb-images` for socket access. Restart an existing service after changing its unit groups.

## Registration and scanning

Register the local directory once:

~~~sh
runuser -u omb-images -- env OMB_IMAGES_DATABASE_URL='host=/var/run/postgresql dbname=omb_images user=omb-images' \
  /usr/local/bin/omb-imagesctl add-path -name Local -kind local -root /var/lib/omb/images/iso
~~~

Use `-kind mounted` for an already mounted filesystem, with an absolute path to a real mount point and no symlinks.

Administrators connect SMB and NFS network storages under **System → Storage** (via the **Connect storage ▾** menu button):
- **SMB:** a direct path such as `//nas.example.com/share/iso` and credentials (username, password, domain). SMB requires the `cifs-utils` package; Agent stores credentials under `/etc/omb/smb/<key>` with mode `0600`.
- **NFS:** server address (for example, `nas.example.com` or IPv4/IPv6) and absolute export path (e.g. `/volume1/iso` or `/export/iso`). Supported versions are **NFSv4.1** (default, TCP port 2049) and **NFSv3** (RPC portmapper 111, nfs 2049, `nolock` option). NFS requires the system package `nfs-common` (`mount.nfs`). Agent saves connection parameters in `/etc/omb/nfs/<key>.json` with mode `0600`.

**Access Modes and NFS Permission Auto-Detection:**
NFS evaluates access permissions by Unix process UID/GID rather than mount options. During connection and subsequent availability checks (**Refresh** in the `☰` row menu), Agent mounts the export read-only at `/mnt/omb-nfs/<key>` and automatically performs a write probe at a temporary mount point `/mnt/omb-nfs-upload/<key>` as the `omb-images` system user:
- If the NAS export permits writing and file creation for `omb-images`, the storage enters **read and write** mode (ISO upload and deletion are enabled).
- If the export is read-only or `omb-images` lacks write permissions on the NAS, the storage remains in **read-only** mode (catalog scanning, free space display, and boot entry preparation work normally; ISO upload and deletion are disabled).
- If NAS permissions change later, click **Refresh** in the storage's `☰` menu to re-detect the access mode without reconnecting.

**NAS Export Configuration Requirements and Recommendations:**

Because the `omb-images` catalog service runs under a local system UID/GID on the OMB server (which typically does not exist on an external NAS), choosing `No mapping` for Squash on ACL-enabled NAS systems (such as Synology DSM) causes `permission denied` errors during scans. Configure Squash according to the intended operating mode:

1. **Test and Read-Only Production Mode (ISOs are placed on the NAS externally; OMB only reads and serves them over PXE):**
   - **NAS export privilege:** `Read only` (`ro`).
   - **Squash / user mapping:**
     - On Synology DSM: `Map all users to admin` (if folder access is restricted by ACLs; the NFS rule itself remains `Read only`, so the client cannot modify any files) or `Map all users to guest` (if `guest` has read permissions on that folder).
     - On a Linux NFS server: `ro,all_squash` with `anonuid`/`anongid` of a user that can read the directory (`o+rx` on directories and `0644` on `.iso` files).
   - **Recommended on Synology DSM:** enable asynchronous mode and allow connections from non-privileged ports (above 1024).

2. **Read-Write Production Mode (full management: ISO upload and deletion from the OMB web interface):**
   - In production, dedicate a **separate shared folder / export** exclusively for OMB images (isolated from unrelated user files).
   - **NAS export privilege:** `Read/Write` (`rw`).
   - **Squash / user mapping:**
     - On Synology DSM: `Map all users to admin` (or map to a dedicated NAS service account that has write permissions only on this shared folder).
     - On a Linux NFS server: `rw,all_squash` with `anonuid`/`anongid` of the directory owner, or grant directory write permissions directly to the local `omb-images` UID/GID (check with `id omb-images`).
   - **Security and file modes:** in `root_squash` mode (default on most NAS devices), when `omb-agent` and `omb-winiso-prepare` (running as `root`) loop-mount ISOs, files on NFS are accessed as `nobody`; therefore, export directories must grant `o+rx` and `.iso` files must be `0644` (OMB sets `0644` automatically on uploaded ISOs). With `no_root_squash`, the OMB server root retains direct access.
   - After changing NAS permissions, click **Refresh** in the storage's `☰` menu so OMB re-runs the write probe and updates the access mode.

Operators and administrators can start scans; observers can view the catalog. Background availability checks preserve previous records on failure. Interrupted scans are marked as failed after a restart and can be retried. Managed mount recovery and storage unbinding are covered in the [Control manual](control-installation.md#storage-availability-and-recovery).

## ISO upload

On “Library → Images → ISO”, click “Upload ISO”. Choose a writable storage and a folder if the folder selector is available. The maximum file size is 32 GiB.

- **From computer.** Select a local file. You can minimize the dialog during the transfer. Keep the tab open until the upload finishes.
- **From URL.** Enter an HTTP(S) address that the OMB server can reach. Use another server for an internal mirror because OMB blocks its own addresses. “Query URL” suggests a filename. If you have a checksum, select SHA-256, SHA-512, or MD5 and enter the value. The server downloads the file in the background. Track or cancel the job under “URL downloads” above the table.

OMB downloads up to three ISOs from URLs at once, including to the same storage. Active downloads must use different filenames, folders, or storages. If a download already targets the file you need, check the result of that job. If all three slots are in use, wait for one download to finish before starting another.

OMB saves the new file's SHA-256 during upload. The upload fails if the target folder already contains a file with the same name. Cancellation removes the temporary file. An administrator can enable sequential SHA-256 indexing for files without checksums and cap the read speed under “Storages” → “Background tasks”.

SMB and NFS use separate mount points: `/mnt/omb-smb/<key>` or `/mnt/omb-nfs/<key>` for reading and `/mnt/omb-smb-upload/<key>` or `/mnt/omb-nfs-upload/<key>` for writing. The NAS account or directory permissions must permit writes. Local uploads use `/var/lib/omb/images/iso`; the `omb-images` group and service unit must permit writing there. Deleting an ISO from local, mounted, or network (SMB/NFS) storage also requires the `omb-images` user to have write permission in the corresponding directory. Free space refers to the selected storage filesystem.

## Windows images, XML and drivers

Under **Boot entries**, create an entry from a Windows x64 ISO. Preparation starts automatically after saving. Agent checks the source, mounts it read-only and prepares boot files under `/srv/omb/tftp/windows-profiles/<ID>/`. The full ISO stays on its storage. Clients read the installation media through the separate `ombwinpe` share using `omb-iso`; NAS credentials are not sent to WinPE.

Windows Setup delivery flow when using network storage:
`NAS (NFS export or SMB share) → OMB server (/mnt/omb-nfs/<key> or /mnt/omb-smb/<key>) → loop mount ISO (/mnt/omb-iso/profiles/<ID>) → local Samba ombwinpe share → WinPE client`. PXE and WinPE clients do not connect directly to the NAS and do not require client-side NFS support; the client runs standard SMB against the OMB server.

Preparation requires `omb-winiso-prepare`, the [profile unit](../../deploy/systemd/omb-winiso@.service), [templates](../../deploy/boot-assets/windows-profiles/) under `/usr/share/omb/windows-profiles`, [Samba configuration](../../deploy/samba/smb.conf) and `/etc/omb/omb-iso-password`. Mount and configuration directories are `/mnt/omb-iso/profiles` and `/etc/omb/winiso`. Install these through the [server bundle](offline-installation.md); installing Images alone does not supply them. Local source ISOs for Windows must be inside `/var/lib/omb/images` or on managed SMB or NFS storage.

Upload Windows XML under **Library → Installation scripts** and INF files with their dependencies under **Library → Drivers**. When creating or editing a boot entry, select the ISO and attach an XML script and drivers as needed. Wait for preparation, then publish the menu. [WinPE driver catalog](control-installation.md#winpe-driver-catalog).

Upload standalone Windows images from the `boot.wim` and `install.wim` tabs. You can select each independently in a boot entry. To boot without a base ISO, use a `boot.wim` that contains `sources\setup.exe` and a standalone `install.wim` or `install.esd`. [WIM override rules in the embedded Wiki](../../internal/control/wiki/en/08-windows-winpe.md).

XML may contain passwords and keys. Image startup scripts, driver configuration scripts and answer files are served only to the trusted PXE subnet `10.30.0.0/24`; requests from the management network receive 404.

The folder selector appears only when storage has subfolders; otherwise uploads go to its root. The catalog lists every ISO, but finding a file does not guarantee boot support. The type is a file-name hint; media contents are checked during preparation. Each verified Ubuntu Desktop amd64 ISO is selected separately; multiple images can be used at the same time. Strelec x64 images with the `SSTR` layout are supported: OMB selects WinPE 11, or WinPE 10 when 11 is absent, enables the WIM's native PXE startup, and connects the same ISO's application payload through `ombwinpe`. WIM contents are copied unchanged. BIOS/UEFI boot managers and `boot.sdi` come from the same ISO and are supplied explicitly; its BCD is adapted to the selected WIM and wimboot's virtual paths. WinPE drivers use the same package and individual INF choices in the boot-entry form; OMB prepares a derived WIM and loads the drivers before connecting SSTR. Windows Setup answers do not apply to this source. For custom WinPE ISOs (without `install.wim`/`.esd`) and standalone `boot.wim` files, **Custom WinPE (as-is)** mode boots the original `boot.wim` via `wimboot` without replacing `winpeshl.ini` or injecting `omb-setup.cmd`. Official 64-bit **Memtest86+** ISOs (`mt86plus_*_x86_64.iso` and `mt86plus_*_x86_64.grub.iso` from `memtest.org`) are also supported: during ISO inspection `omb-agent` extracts the ~200 KB hybrid binary once (no persistent ISO mount is kept), optional `cmdline` boot arguments can be configured on the boot entry, and on menu publish `omb-control` automatically signs `memtest64.efi` with the active UEFI CA certificate (when configured under `/certificates`) and stages both `memtest64.efi` (UEFI) and `memtest64.bin` (Legacy BIOS) to `omb-boot`. Other Linux distributions use the unified **`linux_iso`** (x86_64) pipeline: **Debian 12/13** (`mini.iso` + local HTTP repository from `DVD-1.iso`/`netinst.iso` or external mirror + Preseed), **service Live Linux** (SystemRescue, Clonezilla Live, GParted Live, Debian Live — single ISO loop-mounted read-only at `/mnt/omb-linux/<id>` with zero squashfs duplication), **RHEL-family** (Rocky Linux, AlmaLinux, Fedora, CentOS Stream — single ISO, Anaconda `inst.repo` + Kickstart), and **Russian distributions** (**RED OS** via Anaconda + Kickstart, **Astra Linux 1.7/1.8** from a single ISO + Preseed, and **ALT Linux** via `propagator` HTTP + Alterator `autoinstall.scm`). Kernel, initrd, and `bootx64.efi` are extracted into `/srv/omb/tftp/linux-sources/`, and on menu publish `bootx64.efi` is automatically dual-signed with the active OMB UEFI CA certificate in `/srv/omb/tftp/linux-shim/`. ARM64 is not supported yet.

## Target Windows OS drivers (SMB, SFTP, and local copy)

In addition to WinPE drivers (network and storage injected into `boot.wim`, uploaded via the Web UI only), OMB supports injecting target Windows OS drivers (chipset, graphics, Wi-Fi, audio, etc.) by SMBIOS hardware model.

Unpack the drivers before copying them over SMB or SFTP or directly on the server.

- via the Web UI in **Library → Drivers → OS drivers (by model)** (`/drivers?tab=os`) — upload a folder or a ZIP archive for OMB to extract.
- over **SMB** (`\\omb.example.invalid\os-drivers`) or **SFTP** (`sftp://omb.example.invalid:2022/os-drivers`) after enabling the local file server on **System → Storages** (`/storages`);
- locally on the server from an already mounted SMB share (`/mnt/omb-smb/<key>`):

~~~sh
sudo rsync -rt --info=progress2 \
  --exclude='.DS_Store' --exclude='._*' --exclude='Thumbs.db' --exclude='desktop.ini' \
  /mnt/omb-smb/<key>/Drivers/ \
  /var/lib/omb/os-drivers/

sudo chown -R root:omb-images /var/lib/omb/os-drivers/
sudo find /var/lib/omb/os-drivers/ -type d -exec chmod 2775 {} +
sudo find /var/lib/omb/os-drivers/ -type f -exec chmod 0664 {} +
~~~

Folder rules and example layout under `/var/lib/omb/os-drivers/`:

~~~text
os-drivers/
├── _common/                  # shared drivers for all models
├── ThinkPad_T14_Intel/       # model/platform-specific pack
│   ├── Audio/
│   └── WLAN/
└── Latitude_5440/
~~~

- top-level folder names (`slug`): ASCII letters, digits, `_`, `-`, `.` only (up to 120 characters, must not start with `.`; folders with spaces, non-ASCII characters, or symlinks are skipped);
- arbitrary nested subfolders inside each model pack are indexed recursively (non-ASCII paths on mounted SMB shares require the `nls_utf8` kernel module from `linux-modules-extra-$(uname -r)`, included in OVA/QCOW2 images); verify unpacked `.inf` count with `find /var/lib/omb/os-drivers/<slug> -iname '*.inf' | wc -l`;
- the `_common` flag (shared pack for all models) is set **only when creating** a pack; empty packs and empty OS driver subfolders are **automatically disabled** and cannot be enabled until `.inf` files are added;
- after copying, click **Rescan** on `/drivers?tab=os` and open the pack page `/drivers/os/{id}`. The page uses a two-column layout: **Contents** on the left and a sidebar with **Models & properties** (live SMBIOS match counts) and **Usage** (linked boot entries, cumulative **Applied** counter, and the **Recent machines** dialog) on the right. Pack actions live in the header **`☰`** menu, with built-in CP866 decoding for Windows ZIPs, non-ASCII path warnings, and ZIP export. For same-series Intel/AMD variants such as Lenovo ThinkPad, match by the 4-character `Product` prefix from Machines, e.g., `21HD*` vs `21J3*`.

### Managing folders and `.inf` files on `/drivers/os/{id}`

- **Folders:** inside **Contents**, you can create subfolders, rename existing ones, and upload files directly into any folder using three modes — **ZIP archives | Folder | Files** (including individual `.inf`/`.sys`/`.cat` files without archiving).
- **Deleting and moving `.inf` files:** single and bulk `.inf` deletion is supported, along with moving `.inf` files (and their companion files) between subfolders via drag-and-drop handles (**`⋮⋮`**), the bulk action bar, or **`☰ → Move…`**.

### `.inf` indexing and “Compare and search drivers”

OMB indexes metadata for every `.inf` in the library: `DriverVer`, `SHA-256` (displayed as an interactive `.sha-chip`), and `Hardware ID` entries. On `/drivers`, **Compare and search drivers** lets you:
- search across all packs by `Hardware ID`, `DriverVer`, filename, or `SHA-256`;
- compare two folders or packs side by side with **`● newer`** / **`● older`** badges and selectively remove duplicate or outdated versions.

In the Windows boot settings, **Auto by model** selects the enabled common packs and all enabled packs with matching SMBIOS patterns. With **Select manually**, the selected enabled packs apply to every machine that starts that installation.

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
- **Adding packages to the image.** During automatic partitioning, OMB captures the DISM output in `W:\Windows\Panther\omb-drivers.log`. After reboot, the file is available at `%WINDIR%\Panther\omb-drivers.log`. Status for a whole pack can appear in Boot history. The server rejects the `pack/subdirectory` label sent for an individual subdirectory, so check the DISM log for that result. When install reporting is enabled and `OMBReport` runs, the machine card (`/events/machines/{id}`) displays a dedicated row and dialog of **applied OS driver packages** (with the OEM driver list and `omb-drivers.log` tail).
- **Driver selected for a device.** DISM exit code `0` confirms the package was added to the image. Windows Plug and Play selects an INF for the device when Windows starts. Check Device Manager and `%WINDIR%\INF\setupapi.dev.log` for that result. [Microsoft SetupAPI log documentation](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/setupapi-device-installation-log-entries)

## Relocating OMB data to a separate disk

Heavy OMB directories (`iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) can be relocated to another mounted disk (for example, `/data/omb`):
- **Via Web UI:** once a mounted disk with sufficient free space is detected, **System → Storages** (`/storages`) displays a **“Relocate data…”** button in the **Server local disk** card header. After relocation, both the OMB data disk and the `/` system disk are shown, and the previous backup can be removed with **“Delete old backup…”**.
- **Via CLI:** `sudo omb relocate-data /data/omb`, status via `omb relocate-data --status`, cleanup via `sudo omb relocate-data --cleanup-old`.

## Diagnostics

Run as root. The explicit group is needed to check Control socket access outside systemd:

~~~sh
systemctl is-active omb-images omb-control omb-boot omb-agent omb-dnsmasq
runuser -u omb-images -- psql -XAt --dbname=omb_images -c 'SELECT 1'
runuser -u omb-control -g omb-images -- curl --fail --unix-socket /run/omb-images/images.sock http://unix/catalog
journalctl -u omb-images -u omb-agent -n 100 --no-pager
~~~

Save consistent database, configuration and file backups before updating. Package rollback is covered in the [offline release guide](offline-release.md).
