---
slug: storages-and-file-server
section: infra
order: 30
title: ISO Storages, SMB/NFS, and Local File Server
summary: Connecting SMB and NFS, downloading ISOs from URLs, SHA-256 indexing, moving images, the local file server, and maintenance mode.
keywords: [storages, smb, nfs, sftp, file server, migration, rescan, maintenance, drain, ISO upload, URL, SHA-256]
---

All ISO image sources are managed under [System → Storages](/storages). The same page shows detailed local disk usage across ISOs, `boot.wim`, Ubuntu and Linux (`linux-sources`) sources, answer files, OS drivers, and software packages (without double-counting deduplicated driver WIMs).

## Storage types

- **Local storage (`/var/lib/omb/images/iso`):** available out of the box with read/write access.
- **Host local folder (`local_dir`):** any mounted directory on the server (mounted at `/mnt/omb-local/<key>` without restarting services, with automatic `ro`/`rw` detection); deleting the storage entry keeps the original files on disk untouched.
- **SMB / CIFS (`//host/share/subdir`):** mounted via `cifs-utils` at `/mnt/omb-smb/<key>`. Credentials are stored in `/etc/omb/smb/<key>` with mode `0600`. Supports mounting a subdirectory directly and automatic recovery after NAS drops (including `stale file handle`).
- **NFSv4.1 and NFSv3 (`host:/export/path`):** defaults to NFSv4.1 (TCP `2049` only), with NFSv3 (RPC `111` + `2049`, `nolock`) available when needed. Write permissions (`ro` or `rw`) are detected automatically via a write probe as `omb-images`.

> [!NOTE]
> On NFS exports with `root_squash` enabled (such as Synology DSM), ISO files must be world-readable (`0644`) and directories traversable (`o+rx`).

## Adding images

On [Library → Images](/images), open the **ISO** tab and click “Upload ISO”. Choose a writable storage and a folder if the folder selector is available. The maximum file size is 32 GiB.

- **From computer.** The browser transfers the file to the server. Minimize the dialog to follow progress at the bottom of the page. Keep the tab open until the transfer finishes. The same applies to standalone `boot.wim` and `install.wim` / `.esd` uploads.
- **From URL.** Enter an HTTP(S) address, click “Query URL,” and check the suggested filename. If you have a checksum, select its algorithm (SHA-256, SHA-512, or MD5) and enter the value. OMB rejects the file on a mismatch. Click “Download” to let the server fetch the ISO in the background. You can close the tab and return later to track or cancel the job under “URL downloads.” On an isolated network, use an internal mirror on another server reachable from OMB. OMB blocks its own addresses as sources for URL downloads.

You can download up to three ISOs from URLs at once, including to the same storage. Use a distinct filename, folder, or storage for each active download. If a download already targets the file you need, check the result of that job. If all three slots are in use, wait for one download to finish before starting another.

## Storage background tasks

The **“Background tasks”** button in the [Storages](/storages) header opens settings for three jobs.

- **Connection recovery:** automatically reconnects dropped SMB/NFS shares on a schedule.
- **Automatic ISO rescan:** periodically scans directories (1 to 1,440 min interval). Automatically skips macOS metadata files (`._*`, `.DS_Store`) and recycle/trash folders (`#recycle`, `.trash`, hidden `.*` directories).
- **Image SHA-256 indexing.** OMB calculates missing checksums for ISO, WIM, and ESD files one at a time. You can turn off indexing or cap its read speed (0 MB/s means unlimited). Follow the “SHA-256 indexing” task in “Operations”. Both the checksum and the **Boot entries** field with links to every linked boot entry are shown in the **Image properties** dialog across all three tabs (`ISO`, `boot.wim`, `install.wim`).

If a storage goes offline, [Library → ISO Images](/images) shows an honest outage state, hides unavailable row actions, and `/menu` highlights affected items.

## Migrating ISOs between storages

An administrator can move any ISO image from one storage to another without recreating boots or republishing the menu:

1. On [ISO Images](/images), open the `☰` row menu and select **“Move to another storage…”**.
2. OMB checks free space, write access on the target storage, and confirms no active WinPE SMB sessions are reading the image.
3. The file streams to a temporary `.part` file preserving its relative path, renames atomically, `omb-control` transactionally rebinds `windows_profiles`, `ubuntu_sources`, `linux_sources`, `memtest_sources`, `image_names`, and `image_inspections`, `omb-agent` remounts active loop mounts, and the source file is then removed.

## Local file server (SMB `[iso]` / `[os-drivers]` / `[software]` and SFTPv3)

For convenient uploading of large images (Windows, Strelec, Ubuntu, Linux distributions), unpacked target Windows OS drivers, and software packages from admin workstations straight onto the server, OMB includes a local file server. Enable it from the `☰` menu on the local storage row in `/storages`:

- **Samba shares `[iso]`, `[os-drivers]`, and `[software]`:** managed via `/etc/omb/samba-usermap.conf` (`omb-fs-<id>` accounts). Strictly isolated from the boot-only RO share `[ombwinpe]`, which is restricted to the PXE subnet.
- **Built-in SFTPv3 (`:2022`, configurable in `1024–65535`):** runs inside `omb-control`, strictly jailed to `/var/lib/omb/images/iso` (root `/`) and the virtual `/os-drivers` directory (`/var/lib/omb/os-drivers`), blocks `../` traversal, symlinks, and junk uploads (`.DS_Store`, `._*`, `Thumbs.db`).

### Protocols, ports, and directories

| Protocol | Port (TCP) | Purpose | Address / directory |
| --- | --- | --- | --- |
| **SMB (Samba)** | `445` | ISO images (`/var/lib/omb/images/iso`) | `\\<server>\iso` (Windows) · `smb://<server>/iso` (macOS / Linux) |
| **SMB (Samba)** | `445` | OS drivers (`/var/lib/omb/os-drivers`) | `\\<server>\os-drivers` (Windows) · `smb://<server>/os-drivers` (macOS / Linux) |
| **SMB (Samba)** | `445` | Software & files (`/var/lib/omb/software`) | `\\<server>\software` (Windows) · `smb://<server>/software` (macOS / Linux) |
| **SFTPv3** | `2022` (configurable in `1024–65535`) | ISO images (`/var/lib/omb/images/iso`) | `sftp://<login>@<server>:2022/` (root `/`) |
| **SFTPv3** | `2022` (configurable in `1024–65535`) | OS drivers (`/var/lib/omb/os-drivers`) | `sftp://<login>@<server>:2022/os-drivers` |

Administrators grant per-user permissions (`none` / `ro` / `rw`) on [System → Users](/users). Each permitted user sets their own separate file-access password (12+ characters) in [Account](/account), which also displays ready-to-copy connection addresses for Windows, macOS, and Linux.

SFTP accepts up to 16 concurrent connections. If you reach the limit, close idle sessions or reduce your client’s number of parallel connections. For SFTP uploads, leave at least 512 MiB of free disk space in addition to the size of the file.

## Relocating OMB data to another disk

If the system disk is small, heavy OMB directories (`iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) can be moved to a separate mounted disk (e.g. `/data/omb`) via persistent systemd bind-mount units:

1. Partition, format, and mount the new disk via `/etc/fstab` (for example, at `/data`).
2. Relocate data in either way:
   - **Via Web UI:** once a mounted disk with enough free space is detected, a **“Relocate data…”** button automatically appears in the **Server local disk** card header on [Storages](/storages). Select the disk, confirm stopping services with the administrator password, and wait for the page to reload automatically.
   - **Via CLI:** run `sudo omb relocate-data /data/omb` (check status with `omb relocate-data --status`).
3. After relocation, the disk card shows both filesystems (the OMB data disk and the `/` system disk). Previous files are kept as a backup; once you verify everything works, remove them with **“Delete old backup…”** in the Web UI or `sudo omb relocate-data --cleanup-old`.

## Maintenance mode and Drain

Before planned NAS maintenance or replacing an image, enable **maintenance mode** via the `☰` menu on [Storages](/storages) or [ISO Images](/images):

- in-progress installations finish normally (**Drain** mode);
- new image download requests receive HTTP `503`, while `omb-boot` dynamically marks affected menu entries with `[MAINTENANCE]` and displays a pause screen without republishing the draft;
- a maintenance banner appears on the [Activity](/) page.
