# OMB Control and the HTTPS dashboard

Current OMB control panel operations guide. The initial setup commands below are for a new server; do not recreate accounts, databases, certificates, or configuration on an already running server.

[Русская версия](../control-installation.md). Past rollout reports and previous-version instructions are preserved in the repository commit history. The technical transition is recorded in the project documentation.

## Services and paths

`omb-control` handles HTTPS, users, roles, installations, the menu draft and menu versions. It runs as the `omb-control` system account and uses the matching PostgreSQL role through local peer authentication.

| Purpose | Current name or path |
| --- | --- |
| Program and service | `/usr/local/bin/omb-control`, `omb-control.service` |
| Administrative command | `/usr/local/bin/omb-controlctl` |
| Database | `omb_control` |
| Startup configuration | `/etc/omb/control.env` |
| Secrets encryption key | `/etc/omb/secrets.key` |
| Certificate and key | `/var/lib/omb/control/control.crt`, `control.key` |
| Boot API | `/run/omb-boot/control.sock` |
| Agent API | `/run/omb/agent.sock` |
| Images API | `/run/omb-images/images.sock` |
| Update API | `/run/omb-update/update.sock` |
| Published menu snapshot | `/var/lib/omb/boot/menu.ipxe` |

Boot serves `http://10.30.0.10:8080/boot/menu.ipxe` to clients. Agent manages the boot network and mounts; Images manages the ISO catalog. Stopping Control does not stop these services or replace the published menu.

## First Control installation

Prepare Boot and Agent using the [server guide](../installation.md), install Images using the [storage guide](images-installation.md), and start PostgreSQL first. The `omb-images` group must exist: the Control unit names it in `SupplementaryGroups`. These examples use `ens19` for boot traffic and `192.0.2.10` for management; use your own values on another server.

Build from the repository root:

~~~sh
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/omb-control ./cmd/omb-control
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/omb-controlctl ./cmd/omb-controlctl
~~~

If you built on another machine, transfer the `dist` and `deploy` directories to the server. Run the following server commands from their parent directory as root in Bash, only for the first installation:

~~~sh
install -m 0755 dist/omb-control dist/omb-controlctl /usr/local/bin/
useradd --system --user-group --home-dir /var/lib/omb/control --shell /usr/sbin/nologin omb-control
install -d -m 0700 -o omb-control -g omb-control /var/lib/omb/control
install -d -m 0750 -o root -g root /etc/omb

runuser -u postgres -- psql -v ON_ERROR_STOP=1 -c 'CREATE ROLE "omb-control" LOGIN'
runuser -u postgres -- createdb --owner=omb-control omb_control
runuser -u omb-control -- psql -v ON_ERROR_STOP=1 --dbname=omb_control < deploy/sql/control.sql
~~~

On the existing stand, preserve the complete schema and data, including additional tables. Do not replace the working database with an empty schema.

### TLS

For a lab server, a self-signed certificate can include the management IP in its SAN. This block refuses to overwrite an existing certificate or key:

~~~sh
(
  set -eu
  umask 077
  test ! -e /var/lib/omb/control/control.crt
  test ! -e /var/lib/omb/control/control.key
  openssl req -x509 -newkey rsa:3072 -sha256 -nodes -days 90 \
    -subj '/CN=omb-control' \
    -addext 'subjectAltName=IP:192.0.2.10' \
    -keyout /var/lib/omb/control/control.key \
    -out /var/lib/omb/control/control.crt
  chown omb-control:omb-control /var/lib/omb/control/control.crt /var/lib/omb/control/control.key
  chmod 0600 /var/lib/omb/control/control.key
  chmod 0644 /var/lib/omb/control/control.crt
)
~~~

If your infrastructure provides a certificate, install it and the matching key at the same paths. It must cover the address or name used to open the dashboard. A self-signed certificate needs browser trust.

### Configuration and startup

Create `/etc/omb/control.env` on the first installation. The initial check protects an existing file from replacement:

~~~sh
(
  set -eu
  test ! -e /etc/omb/control.env
  cat > /etc/omb/control.env <<'ENV'
OMB_CONTROL_LISTEN=192.0.2.10:443
OMB_CONTROL_INTERFACES=ens19
OMB_CONTROL_DATABASE_URL="host=/var/run/postgresql dbname=omb_control user=omb-control"
OMB_CONTROL_BOOT_BASE_URL=http://10.30.0.10:8080
ENV
  chmod 0640 /etc/omb/control.env
)
install -m 0644 deploy/systemd/omb-control.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now omb-control.service
~~~

The dashboard listens on the management address. Only the boot interface is allowed for network changes. Starting Control does not change DHCP mode or the external DHCP server.

## First administrator and access recovery

There is no default password. `create-admin` creates the initial administrator only when the users table is empty. Run this block as root in Bash and replace `admin` with the desired username. Input is hidden and the password is passed over stdin:

~~~sh
set +x
set -a
. /etc/omb/control.env
set +a
read -r -s -p 'New password: ' omb_admin_password
printf '\n'
printf '%s\n' "$omb_admin_password" |
  runuser -u omb-control -- env OMB_CONTROL_DATABASE_URL="$OMB_CONTROL_DATABASE_URL" \
  /usr/local/bin/omb-controlctl create-admin -username admin
unset omb_admin_password
~~~

To reset an existing user's password, replace `admin` with that username in this block:

~~~sh
set +x
set -a
. /etc/omb/control.env
set +a
read -r -s -p 'New password: ' omb_admin_password
printf '\n'
printf '%s\n' "$omb_admin_password" |
  runuser -u omb-control -- env OMB_CONTROL_DATABASE_URL="$OMB_CONTROL_DATABASE_URL" \
  /usr/local/bin/omb-controlctl reset-password -username admin
unset omb_admin_password
~~~

A reset ends that user's previous sessions. Roles are `admin`, `operator` and `observer`. Users choose RU/EN and a theme in My account. The technical rename requires a new sign-in; existing password hashes were preserved.

## Boot entries and menu

Upload source ISO images, answer files and drivers in Library. Select Create boot entry on an image, or open New boot entry (`/installations/new`) under Boot entries. In addition to Windows, Ubuntu Desktop, and Strelec, OMB supports four **`linux_iso`** families (Debian 12/13, service Live Linux, RHEL-family, and RED OS / Astra Linux / ALT Linux — see [linux-pxe.md](linux-pxe.md)), **Custom WinPE** (booting an unmodified `boot.wim` as-is), and **Memtest86+** (UEFI + Legacy BIOS).

The create (`/installations/new`) and edit (`/installations/{id}/edit`, heading `Edit boot entry · <name>`) form has three source tabs — **ISO image** (with built-in search and `All / Windows / Linux / Service` filters), **Windows build (WIM)**, and **Custom WinPE** — plus an **Advanced** card where answer scripts, drivers, software bundles, and `cmdline` options are selected via modal dialogs. A sticky right-hand panel holds **Title** and **Folder** (without a PXE screen preview). The image and selected drivers are prepared automatically; the application creates one internal source record per image and reuses it. Strelec starts its native recovery environment and applications from the ISO; Windows Setup options are hidden for this source.

A preparation failure retains the saved entry: its row shows the cause and Retry preparation. Edit changes its title, folder, answer file and drivers while keeping the entry ID. To use a different ISO, create a new entry or duplicate an existing one. Component changes appear in the draft even when the title stays the same. Published versions retain their own component references, so restoring a version uses its previous components as long as the files are still available.

To create an entry from an existing one, choose **Duplicate** from its row menu or editor. Review the prefilled settings and change the ISO if needed. **Create and prepare** saves the copy to the library. **Create, prepare and add to menu** also adds it to the draft.

If the entry is missing from the menu draft, add it after preparation. Review titles and folders on the Menu page (a boot entry uses one unified title across the library and the menu). Clients do not see the draft before publication. Control validates dependencies, creates a version and sends the matching snapshot to Boot. Saving a draft alone does not change the client menu.

After starting a publication or rollback, check the result in **Operations**. If the draft bar says WinPE is still being prepared, wait for the build to finish and publish again.

Restoring a version through Menu → Versions also checks dependencies. If an ISO, profile or prepared file is unavailable, the current active menu stays in place. Menu restoration does not restore deleted ISOs or NAS data.

The entry list shows the source ISO path and storage name below its components; both can be searched. Ubuntu entries show the specific ISO. If the ISO catalog is unavailable, the saved path remains visible and the storage ID replaces its name.

If Images reports a storage outage, entries using it show a warning and also appear under **Need attention**. Their menu placement and actions remain available. Once Images confirms that the storage is available again, the warning disappears after refreshing the page; the default check interval is one minute. If the Images catalog is unavailable, the interface reports that the storage could not be checked.

Administrators can delete entries that are absent from both the published menu and its draft. For a published entry, first select **Remove from menu** and publish the changes. For an entry only in the draft, cancel its addition first. The source ISO, prepared files, drivers and answer files remain in the library. Menu history is preserved, but versions containing the deleted entry can no longer be restored. **Remove from menu** alone still allows the entry to be returned to the menu.

Under **Library → ISO images**, the table can be searched by title, file, type, storage or author and filtered (**All**, **In boot entries**, **Unused**, **Need attention**). The **Size** column shows the prepared files size on the server below the ISO size, and **Boot entries & status** links to dependent entries. The **Image properties** dialog (for ISO, `boot.wim`, and `install.wim`) includes a **Boot entries** field linking to all dependent entries, and **Save** activates only after the title changes. **Delete ISO** in the `☰` row menu removes both the catalog record and the source file from local, mounted, SMB, or NFS storage. Delete dependent boot entries, XML files and driver configurations first; an image in use or in the published menu cannot be deleted. **Delete prepared files** in the `☰` row menu (available to administrators for unused Windows profiles) still preserves the source ISO. When adding or reconnecting SMB or NFS storage, OMB checks directory reading and performs a temporary file write probe: the account or directory needs read and write permissions to enable write mode.

### After installation

Under **System → Network → After installation**, an administrator can set the **local boot window** to 5–1440 minutes. The default is 60 minutes. The window starts when an installation is selected in the PXE menu. Selecting the installation again restarts the window.

After the window expires, the next network boot shows the PXE menu. OMB clears the automatic mark and records a `local_boot` event with mode `expired` in the machine log. A mark set manually on the machine page via the header sandwich menu **`☰ → Manage`** has no time limit and survives another installation selection; the top amber banner appears only while the mark is active. Clear it with **Restore menu** in the banner or via `☰ → Manage`.

**Send automatic report on first OS boot** is enabled by default under **System → Network → After installation**. It applies to new Windows installations with an XML answer file, Ubuntu installations with Autoinstall, as well as Debian, RHEL-family, RED OS, and Astra Linux (`OMBReport`). Open **Activity** (`/`) — the 7th step of the activity chain is named **Execution** — and look for **✓ OS booted** in the machine's row. The machine page shows **OS installed**.

File copying and rebooting are earlier stages. If the confirmation is missing, check that the boot entry uses an answer file, the setting is enabled, and the installed system can reach the OMB HTTP address. OMB accepts the report for four hours after serving the answer file.

### Updating an existing server

Standard upgrades on a running server use the `.deb` package (via `omb update` or **System → Update** in the web panel): all cumulative PostgreSQL migrations run automatically through `schema_migrations` without manual SQL scripts. For full upgrade, backup, and rollback procedures, see the [offline release guide](offline-release.md).

## WinPE driver catalog

Strelec uses the same packages and individual INF choices under **WinPE drivers**. Open **Boot entries → Edit**, select the package or INF, and save. OMB prepares a derived WIM and loads the selected drivers before network initialization and the SSTR share connection. Publish the menu draft afterwards. Installer XML and Ubuntu Autoinstall do not apply to recovery WinPE. Deploy matching Control, Agent and Boot binaries for this capability; no additional database migration is needed.

Recovery WinPE attempts every selected INF. A nonzero driver result is recorded in `X:\omb-driver.log` and does not skip the remaining drivers or SSTR connection; one shared entry may be used on different hardware. After connecting the share, OMB extracts the native components and starts MInst with the native Strelec profile to create shortcuts. Network and application stages are recorded in `X:\omb-strelec.log`. Device and network operation still require client validation. Windows installer entries retain their strict driver failure behavior.

Library → Drivers accepts directories containing INF files and their supporting files, or a ZIP with the same structure; uploaded packages can also be downloaded back individually (from the card’s `☰` menu or “Properties and contents”), selectively via checkboxes, or all at once (“Download all ZIP”). A boot entry selects specific INFs when created or edited. Its derived driver WIM is used by that entry; the source ISO remains on storage.

Answer files are under Library → Installation scripts. You can reuse Windows XML with compatible images. OMB checks the selected script against the image's `install.wim` metadata. Publish a choice only after its files have been prepared and checked. Dependencies prevent deletion of images or files that are still used.

Administrators and operators can export driver packages. If the server is already building two archives, wait for an export to finish and try again.

In addition to WinPE drivers, the **OS drivers (by model)** tab (`/drivers?tab=os`, pack page `/drivers/os/{id}`) manages target Windows OS drivers matched automatically by SMBIOS. All driver packs support `.inf` indexing and **Compare and search drivers** — searching by `DriverVer`, `SHA-256`, and `Hardware ID`, plus side-by-side folder comparison with deduplication of older or duplicate versions. See the [storage guide](images-installation.md#target-windows-os-drivers-smb-sftp-and-local-copy).

## Ubuntu Autoinstall

In Library → Installation scripts, open Add script… → Ubuntu → Create in editor. When creating an Ubuntu boot entry, the editor is available through Create Ubuntu file. The editor targets Ubuntu Desktop and has eight sections: source, language, user, disk, hardware, software and repository, networking and SSH, and completion.

The extra package list accepts package names and rejects the removal suffix `-`; names such as `g++` remain valid.

Settings include the user's full name, up to four keyboard layouts with variants and a switching shortcut, an application source from the prepared ISO, third-party drivers and codecs, up to 128 APT packages, an Ubuntu mirror, static IPv4 matched by exact MAC address, an optional SSH server with public keys, and a script up to 16 KiB. The name `root` is reserved, so the editor requires a regular user. Defaults use DHCP, disable SSH, and leave partitioning interactive. Three disk modes are available: interactive partitioning, wiping the disk selected by the installer, or wiping only the disk with an exact serial number. Installer-selected mode erases all data on that disk. Exact-serial mode never falls back to the first disk when the number does not match.

Sections are on the left. The right panel contains Result, exact YAML, and Validation. The main workflow works without JavaScript. JavaScript updates the preview after edits and enables saving once the current input has been checked. When creating a script, enter a password for the first preview. When editing, leave the field empty to reuse the existing password hash. A successful preview clears the password field. The library stores the password hash.

Application sources come from the same ISO served by Boot; prepare metadata using the [Ubuntu guide](ubuntu-desktop-pxe.md#source-preparation). Without it, only ISO defaults are available. An unavailable explicit source blocks saving or publication. Changing the ISO never rewrites saved files.

Extra packages, the SSH server, drivers and codecs need a package archive accessible from the installing machine. A custom HTTP(S) mirror must serve both the primary and security archives; it may be local. Offline mode skips mirror selection and installer refresh and excludes these extra components. A custom script can still access the network itself. Static networking is applied after the installer receives its answers; initial PXE boot continues to use DHCP.

The script runs as root inside the installed system using `/bin/sh -eu`, before reboot. A non-zero exit stops the installation. It is not a graphical first-login script. Completion can restart or power off the machine.

Click the title of an editor-generated script in the library to edit it. “Save” updates the current record and “Save as new” creates a separate one. To add an existing NoCloud `user-data` file, choose “Add script…” → Ubuntu → “Upload YAML…”. Use UTF-8, up to 64 KiB, with a `#cloud-config` header and `autoinstall.version: 1`. You can view and download the uploaded YAML. Upload a revised file as a separate record to replace it.

Select a checked script in an Ubuntu boot entry and publish the draft. Republish the menu after editing a script so clients receive the updated data. Without an answer file, installation stays manual. Boot serves NoCloud `user-data` and `meta-data` under `/assets/ubuntu-autoinstall/…`. “Checked by the editor” confirms that the structure and settings were validated. Verify installation, desktop login, drivers, and Secure Boot on a client.

## UEFI network driver

| What to change | What to do |
| --- | --- |
| One machine | Open **Machines → Machine list**, select the machine, and click the network driver status row (`✎`) to open the driver selector. Save a new machine to the list first. |
| A group of machines | Open **Machines → MAC prefix rules** and add a rule. Enter one or more prefixes, one per line or separated by commas. Use the first 3–6 bytes of each address, such as `bc:24:11`, `bc:24:11:52`, or a full MAC `bc:24:11:52:01:02`. |
| Shared adapter | When a single USB-Ethernet dongle or dock is reused across multiple laptops, enable **Shared adapter (USB-Ethernet / dock)** under **Machines → MAC prefix rules** (full 6-byte MAC) or directly on the machine page via **`☰ → Manage → Mark as shared adapter…`**. Machines using that adapter are distinguished by SMBIOS UUID / serial number instead of merging into one record. |
| The default | Open **System → Network → Bootloader & WinPE**, change **Default UEFI driver**, and apply the network settings. |

Administrators and operators can change machine settings and rules. Observers can see the driver and its source. Ordinary machine edits and CSV imports preserve the driver.

OMB applies a machine's explicit choice first, then the longest matching prefix among rules with a driver, then the network default. The first option on the machine page shows the inherited driver. Select it and click **Save** to remove the override.

iPXE uses `ipxe-shim.efi` → `ipxe.efi`. The firmware driver uses `snponly-shim.efi` → `snponly.efi`. In both cases OMB generates `ipxeboot/x86_64-sb/autoexec.ipxe` in the TFTP directory. The client tries the firmware's network settings first, then falls back to DHCP. If both attempts fail, the client displays a prompt for the iPXE shell and reboots after 10 seconds. BIOS uses `undionly.kpxe`.

Machine and prefix rules take effect without restarting dnsmasq. If the panel reports **Setting saved but not applied: Agent is unavailable**, recover Agent and save the driver again on the machine page or restart Control. After a change, check the loader and menu steps on **Activity**.

For package upgrades, see the [OMB update guide](offline-release.md).

## Storage availability and recovery

System → Storages shows storage state and errors. Images checks reachability in the background; an error does not erase the previous catalog. Publication rejects an installation with an unavailable source.

Agent recovers its SMB and NFS mounts before Windows ISO profiles. On System → Storages, **Background tasks** beside the **Connect storage ▾** menu button opens a dialog with settings for connection recovery, automatic ISO rescan, and SHA-256 indexing. Administrators can enable recovery, set a 1–60 minute interval and run a check manually. Save becomes available only after settings change; restoring the original values disables it again. Closing the dialog discards unsaved changes. Operators and observers can view the status without editing it. The file storage account (SMB) or `omb-images` user permissions (NFS) determine whether writes are allowed.

### Disconnecting and removing storage

Administrators can unbind a connected SMB or NFS storage via the row menu **☰ → Delete** on System → Storages. A modal confirmation dialog with a warning is displayed before deletion.

1. **Protection of active installations:** If ISO images from this storage are used by active Windows profiles (`WindowsProfiles`) or active Ubuntu installations (`Installations`), the server blocks removal with HTTP `409 Conflict`. To unbind the storage, first remove or reassign the referencing installations in OMB.
2. **If storage was disconnected externally:** Remote network unreachability (status `unavailable`) does not prevent clean unbinding. Agent safely stops and disables systemd mount units (`systemctl disable --now`; NFS uses `TimeoutSec=15s`), removes local mount points in `/mnt/omb-*/...`, cleans up credentials and configuration files, and Images removes the database entry while purging catalog records for its ISOs.
3. **Data safety on NAS/server:** Removing storage from OMB removes only local mount points and OMB database entries. The original ISO files on the remote NAS/server remain untouched and are never deleted.

## Local File Server (SMB and SFTP)

OMB allows uploading and downloading ISO images directly to and from local storage `/var/lib/omb/images/iso` via standard SMB and SFTP protocols, without requiring root SSH access to the host.

### Protocols and Architecture

- **SMB:** network shares `[iso]`, `[os-drivers]`, and `[software]` in Samba (`smbd`), managed by `omb-agent`. The WinPE boot share `[ombwinpe]` remains strictly isolated (read-only and restricted to the PXE boot network via `hosts allow`). Access uses system accounts `omb-fs-<id>`, mapped to web dashboard logins via `/etc/omb/samba-usermap.conf`.
- **SFTP:** an isolated SFTPv3 server built into `omb-control` based on SSH. By default, it listens on TCP port `2022` (configurable between `1024..65535`). The virtual root is strictly confined to two directories: `/iso` (`/var/lib/omb/images/iso`) and `/os-drivers` (`/var/lib/omb/os-drivers`). Directory traversal via `../` or symlinks is blocked (`SSH_FX_PERMISSION_DENIED`). OS metadata files (`.DS_Store`, `._*`, `Thumbs.db`, `.Spotlight-*`) are rejected on creation. ISO files referenced by active boots or under maintenance are protected against overwrite, rename, and deletion. After an ISO upload finishes, the server automatically triggers an `omb-images` catalog scan and records an `iso.upload` audit event.

### Access Permissions and Passwords

- **Access Modes:** Disabled (`none`), Read-only (`ro`), and Read-write (`rw`). Configured by administrators per-user under System → Users.
- **File Access Password:** a separate dedicated password (at least 12 characters) independent of the web dashboard login. Plaintext passwords are never stored: PostgreSQL (`omb_control`) stores a `yescrypt` hash (for SFTP), and Samba's `passdb.tdb` receives an NT-hash via stdin through `smbpasswd -s`.
- **Self-Service:** users with `ro` or `rw` access see their personalized connection addresses in their profile (Account / `/account`) and can change their file access password independently.
- **Maintenance Mode:** when local storage maintenance is activated under System → Storages, both protocols automatically enforce read-only access, preventing file modifications and deletions.

### Management in the Web Dashboard

1. Enable/disable SMB and SFTP, configure SFTP port, and view server connection endpoints under **System → Storages** (via the header button or row menu for `Local`).
2. Grant user permissions and set initial passwords under **System → Users** (`/users`, via the "SMB / SFTP" column or row menu **☰ → SMB / SFTP access…**). The users table supports sorting across all 7 columns, and password/lockout rules are configured in the updated **Security policy** dialog.
3. Change file access password under **Account** (`/account`).

## Server time and corporate NTP

**System → Overview** displays the **Server time** card with the current host clock, IANA time zone, and NTP synchronization status. Operators and observers have read-only access; administrators can click **Edit…** to:

- change the host time zone (`timedatectl set-timezone`; Control updates displayed timestamps immediately without restarting);
- enable NTP synchronization and configure up to 8 corporate NTP servers (space-separated IPs or hostnames; leaving the field empty reverts to OS defaults);
- or disable NTP and set the date and time manually (with a **Use browser time** button) for fully air-gapped hosts without an internal NTP server.

Agent auto-detects the host NTP backend (`chrony` via `/etc/chrony/sources.d/omb.sources` or `systemd-timesyncd` via `/etc/systemd/timesyncd.conf.d/omb.conf`). `omb-agent.service` requires `-/etc/chrony/sources.d -/etc/systemd/timesyncd.conf.d` in `ReadWritePaths`. Every update is recorded in the audit log as `system.time`.

## Web panel port and changing the management IP

`omb-control` listens on the address and port configured in `OMB_CONTROL_LISTEN` inside `/etc/omb/control.env`. `omb-control.service` grants `AmbientCapabilities=CAP_NET_BIND_SERVICE`, so port `443` works directly without extra systemd drop-ins. On fresh installations, `omb-setup` defaults to `443` (falling back to `8443` if `443` is busy; `--web-port` is also supported).

### Changing the HTTPS port

- **From the web panel (admin):** open **System → Overview** → **Services** card → **Web panel (HTTPS) → Change…**, choose `443`, `8443`, or a free port `1024–65535` (excluding `8080`, `445`, `2022`, `5432`), and click **Apply and restart**. `omb-agent` verifies the port is free, updates `/etc/omb/control.env`, restarts `omb-control.service`, and probes `/login` for 15 s; on failure, it automatically restores the previous port. The change is logged as `system.web_port`.
- **Via configuration file:** edit `OMB_CONTROL_LISTEN=<IP>:<PORT>` in `/etc/omb/control.env`, allow the TCP port in your firewall if enabled, and run `sudo systemctl restart omb-control.service`. Update scripts and the `omb` CLI read the active port from `OMB_CONTROL_LISTEN` automatically.
- If Keycloak (OIDC) is enabled, update the OMB public HTTPS URL under **System → Integrations** and the `/auth/oidc/callback` Redirect URI in Keycloak.

### Changing the management IP address

1. Update `OMB_CONTROL_LISTEN=<NEW_IP>:<PORT>` in `/etc/omb/control.env` and `OMB_UPDATE_MANAGEMENT_IP=<NEW_IP>` in `/etc/omb/update.env`.
2. Regenerate or replace `/var/lib/omb/control/control.crt` and `/var/lib/omb/control/control.key` so the new IP (or DNS name) is included in the certificate SAN.
3. Run `sudo systemctl restart omb-control.service`. If local SMB/SFTP or Keycloak is enabled, update their settings for the new address as well.

## Diagnostics and rollback

Run as root:

~~~sh
systemctl status omb-control.service omb-boot.service omb-agent.service omb-images.service omb-dnsmasq.service
journalctl -u omb-control.service -u omb-boot.service -u omb-agent.service -n 100 --no-pager
runuser -u omb-control -- psql -XAt --dbname=omb_control -c 'SELECT 1'
curl --fail --cacert /var/lib/omb/control/control.crt https://192.0.2.10/login
curl --fail http://10.30.0.10:8080/boot/menu.ipxe
~~~

To stop only a broken dashboard, use `systemctl stop omb-control.service`. Boot, Agent, Images and DHCP keep running. Start it with `systemctl start omb-control.service`. Do not edit generated `/etc/omb/dnsmasq.conf` to repair Control.

Before an update, preserve configuration, TLS material, binaries, units and the relevant databases. Changes to shared formats or relationships require a consistent backup of every affected database and file with writers stopped. Roll back a compatible set of code and schema; replacing one binary may be insufficient.

Package rollback and backup restoration are described in the [offline release guide](offline-release.md).

## Additional Web Panel Sections & Tools

Detailed step-by-step guides for every section are built into the web panel (**Wiki**, `/wiki`) and stored in `internal/control/wiki/en/`:

- **Post-scripts (`/scripts`), Software repository, and Software bundles (`/software`):** shared reusable script library with controlled updates across linked answer files, plus centralized post-install software/file deployment (`copy`/`install`/`copy_and_install`, `system` and `user` contexts via Active Setup / XDG autostart, `[software]` share). The **Software bundles** tab (`software_bundles`) groups packages into reusable bundles; on the boot-entry form, the two-column `#dlg-software` picker combines individual packages and bundles into a single deduplicated queue. See [18-post-scripts-and-software.md](../../internal/control/wiki/en/18-post-scripts-and-software.md).
- **Hardware inventory, machine card, and Hardware changes:** machines are identified by `SMBIOS UUID → serial → MAC` (`+N MAC`, shared MAC, `/events/machines/{id}`); extended `OMBReport` collects CPU, RAM/DDR, S.M.A.R.T., GPU, BIOS, motherboard, OS, Secure Boot/TPM, battery, and NICs; `/machines` shows the **Processor** column and attention status dots; monitoring rules and battery wear threshold (`10–95%`, default `80%`) live under `/network#tab-after`. The machine card adds a 3rd tab **Hardware changes** (9 categories including battery `S/N` changes), an applied OS driver packages row and dialog, direct inline field editing (**Custom name** inside `<h1>`, **Manufacturer**, **Model** with `↺ from BIOS`, **Note**), and a header sandwich menu **`☰`** (local-boot toggle, shared-adapter toggle, manual report delivery, and **Clear history…** with `clear_hardware`). See [07-monitoring-and-events.md](../../internal/control/wiki/en/07-monitoring-and-events.md).
- **Secure Boot certificates (`/certificates`):** generating/importing a custom OMB Secure Boot certificate, multi-signing `shimx64.efi`/`ipxe.efi`/`snponly.efi` (as well as `bootx64.efi` for `linux_iso` and `memtest64.efi` for `Memtest86+`) alongside Microsoft CA 2011/2023, and downloading `omb-secureboot-kit.zip`. See [docs/en/secure-boot.md](secure-boot.md).
- **Operations Center, `/menu` batch removal, and unified revision history:** unified **Operations** header popover, “Select” mode for batch draft removal, and clearing menu version history to `v1`. Built-in revision history covers scripts (`script_revisions`), network settings (`network_config_revisions`), and boot entries (`installation_revisions` with rollback), plus a unified **History** button across 11 sections. See [06-menu-and-drafts.md](../../internal/control/wiki/en/06-menu-and-drafts.md).
- **Administrator confirmation for sensitive actions:** high-impact operations (`/certificates`, clearing menu/log history, integrations, storage deletion, maintenance mode, data relocation) require password or OIDC confirmation. See [15-users-auth-2fa.md](../../internal/control/wiki/en/15-users-auth-2fa.md).

## Local disk fallback on UEFI

After updating to a version with `autoexec.ipxe`, republish the menu if the panel prompts you to apply menu changes.

On UEFI, selecting `Boot local disk`, hitting the menu timeout, or triggering the post-install local-boot gate causes iPXE to exit with `exit 1` and hand control back to the UEFI firmware (`BootOrder`). Messages such as `start_image() returned 0000007F` and `BdsDxe: failed to start ... "UEFI PXEv4": 0000007F` are the expected signal to move to the next boot entry, not an OMB error.

If `UEFI PXEv6` and `HTTP Boot` follow `UEFI PXEv4` in the firmware boot order (as Proxmox OVMF generates by default for `net0`), the firmware cycles through them before booting the local disk. To eliminate the delay, disable `IPv6 PXE` and `HTTP Boot` in BIOS/UEFI (or remove them from the VM's `BootOrder`), or enable “Set disk first in UEFI boot order” under `System → Network → After installation`.

## Integrations: AD/LDAP, Keycloak, mail, and device API (`/integrations`)

Under **System → Integrations** (`/integrations`), an administrator configures four independent connectors:

1. **Active Directory / LDAP** — direct connection over LDAPS (636) or StartTLS (389) with strict CA verification, a read-only service account, immutable `objectGUID` binding, and three AD role groups (`admin > operator > observer`, with optional nested groups via `LDAP_MATCHING_RULE_IN_CHAIN`).
2. **Keycloak (OIDC)** — integration with an existing external Keycloak server (Authorization Code Flow + PKCE S256), client roles `admin`, `operator`, `observer`, a service client with `view-users` to query live status and effective roles via the Admin REST API, RP-Initiated Logout, and Back-Channel Logout (`/auth/oidc/backchannel-logout`).
3. **Mail connector (EWS / SMTP)** — sends machine reports and alerts in `ews` (Exchange Web Services with NTLMv2 or Basic auth), `smtp` (STARTTLS / SMTPS / plain), or `ews_smtp` (EWS with SMTP fallback) mode. Supports 3 automatic triggers (successful OS installation, “Needs attention” alert, hardware change), manual sending from the machine card, and a 30-day delivery log.
4. **Outbound Device API connector (`omb.device.v1`)** — pushes machine cards and hardware inventory to external CMDB/ITSM systems over HTTPS. Supports `Bearer`, `X-API-Key`, or `none` authentication, `X-Signature-256` (HMAC-SHA256) payload signing, a persistent `device_api_outbox` queue with exponential backoff, scheduled sync with `scheduled_only_changed`, and manual sync from the machine card. See [device-api.md](device-api.md) for the full schema and contract.

Integration secrets are encrypted with AES-256-GCM before storage in PostgreSQL using `/etc/omb/secrets.key` (32 bytes / 64 hex chars, mode `0600`, owned by `omb-control:omb-control`). Create the key before configuring integrations:

```bash
install -d -m 755 /etc/omb
openssl rand -hex 32 | tee /etc/omb/secrets.key >/dev/null
chown omb-control:omb-control /etc/omb/secrets.key
chmod 600 /etc/omb/secrets.key
```

Local sign-in and the last active local administrator always remain available even when AD or Keycloak is unreachable. Package upgrades via `.deb` apply all required SQL migrations automatically via `schema_migrations` ([offline release guide](offline-release.md)).
