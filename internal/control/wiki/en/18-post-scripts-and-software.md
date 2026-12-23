---
slug: post-scripts-and-software
section: os-scenarios
order: 50
title: Post-Scripts and Software Repository
summary: Shared post-install script library (/scripts), centralized post-install software & file deployment (/software) for Windows, Linux, and any OS, plus software bundles.
keywords: [post-scripts, scripts, software, packages, bundles, active setup, xdg, autostart, deployment, files, specialize, firstlogon, useronce, defaultuser, system, runonce]
---

OMB separates two post-install automation mechanisms: **Post-scripts** (`/scripts`) for reusable code embedded in answer files, and **Software & files** (`/software`) for delivering installers, archives, and configuration files over HTTP after the first OS boot.

## Post-scripts library (`/scripts`)

[Library → Post-scripts](/scripts) stores reusable scripts (PowerShell, CMD, Registry, VBScript, JavaScript for Windows, and `/bin/sh` for Ubuntu) so you do not have to copy-paste the same code into every answer file.

1. **Create a script:** click “New post-script” on `/scripts`, choose the platform (**Windows** or **Ubuntu**), set a title, stage/type, and edit the code in the fullscreen **CodeMirror 6** editor.
2. **Insert into an answer file:** in the Windows editor (step 11 “Scripts”) or Ubuntu editor (“Post-install script” section), click **“From post-scripts”** and pick an entry. Conversely, save any script from an answer file to the shared library with **“To post-scripts”**.
3. **Controlled updates:** when you edit a script on `/scripts`, an **“Updates available”** indicator appears (with a matching toolbar filter). Click **“Update in answer files”**: OMB lists every linked answer file and leaves files with local edits unchecked by default so custom tweaks are not overwritten. Republish the menu draft after updating answer files.

### Windows post-script execution phases

All Windows scripts in an answer file are embedded in the `<Extensions>` section of `autounattend.xml`. During the `specialize` pass, the built-in `ExtractScript` unpacks them to `C:\Windows\Setup\Scripts\unattend-01.ps1` (or `.cmd` / `.reg` / `.vbs`) and generates up to four wrapper scripts that run your files and redirect all output (`stdout`/`stderr`) to `*.log` files.

| Phase in UI (`phase`) | When it runs | Security context | Frequency | Wrapper and log |
| --- | --- | --- | --- | --- |
| **During setup, as the system** (`System`) | `specialize` pass (`Microsoft-Windows-Deployment / RunSynchronous`), before OOBE and user creation | `NT AUTHORITY\SYSTEM` | Once during setup | `C:\Windows\Setup\Scripts\Specialize.ps1` → `Specialize.log` |
| **Default user profile** (`DefaultUser`) | `specialize` pass, right after `System`; mounts `C:\Users\Default\NTUSER.DAT` at `HKU\DefaultUser` around execution | `NT AUTHORITY\SYSTEM` | Once during setup | `C:\Windows\Setup\Scripts\DefaultUser.ps1` → `DefaultUser.log` |
| **On first sign-in** (`FirstLogon`) | `oobeSystem` pass (`FirstLogonCommands`), on the first sign-in after OOBE | First signed-in administrator (elevated) | Once per OS install | `C:\Windows\Setup\Scripts\FirstLogon.ps1` → `FirstLogon.log` |
| **On first sign-in of each user** (`UserOnce`) | Via `HKU\DefaultUser\...\RunOnce\UnattendedSetup` when each new user signs in for the first time | That user’s own account (standard privileges, no UAC elevation) | Once per new user profile | `C:\Windows\Setup\Scripts\UserOnce.ps1` → `%TEMP%\UserOnce.log` |

- **`System`** fits machine-wide configuration (`HKLM`, services, networking, certificates, policies). No desktop or user profiles exist yet (`HKCU` points to the `SYSTEM` profile).
- **`DefaultUser`** writes registry settings inherited by every future user — target **`HKU\DefaultUser\...`** (`Registry::HKU\DefaultUser\...` in PowerShell), not `HKCU`. `.vbs` scripts are not supported in this phase.
- **`FirstLogon`** fits tasks that require a fully booted Windows session, networking, and an interactive administrator desktop.
- **`UserOnce`** fits per-user customization (`HKCU`, desktop shortcuts, app settings). After execution, Windows deletes the `RunOnce` entry from that user’s hive only; the entry in `Default` stays for subsequent users.

### File retention, cleanup, and secrets

- By default, **none of the `autounattend.xml` post-scripts are deleted from disk** after execution — `unattend-*.ps1` and the wrapper scripts remain in `C:\Windows\Setup\Scripts\` together with their `*.log` files and are readable by standard users.
- When administrator auto-logon is configured and **Keep sensitive files** (`KeepSensitiveFiles`) is disabled, `FirstLogon.ps1` automatically deletes only `C:\Windows\Panther\unattend.xml`, `C:\Windows\Panther\unattend-original.xml`, and `C:\Windows\Setup\Scripts\Wifi.xml`. Without auto-logon, `unattend.xml` (which embeds the raw text of all post-scripts) remains in `C:\Windows\Panther\`.
- If a one-shot script (`System` or `FirstLogon`) contains sensitive values, append `Remove-Item -LiteralPath $PSCommandPath -Force` at the end so it deletes itself after running, and avoid printing secrets to stdout/stderr (they are captured in `Specialize.log` / `FirstLogon.log`). Do not use self-deletion in `UserOnce`: standard users lack write permissions to `C:\Windows\Setup\Scripts\`, and the file must stay for future users.

## Software & files repository (`/software`)

[Library → Software & files](/software) lets you host installers (`.msi`, `.exe`, `.deb`, `.rpm`, `.sh`), archives, and configuration files on the OMB server and deploy them automatically after OS installation. Target OS supports three values: **`Windows`**, **`Ubuntu`** (also applies to all installable `linux_iso` distributions: Debian, RHEL/Fedora, RED OS, Astra Linux, ALT Linux), and **`Any` (`any`)**.

The `/software` header includes a **“History”** button tracking package changes, bundle changes, and `software.rescan` events.

### Creating and populating a package

1. Click **“Create package”** (`/software/new`), choose the target OS (**Windows**, **Ubuntu**, or **Any**), set a `slug` (ASCII letters, digits, `-`, `_`, `.`), title, mode, and command.
2. Upload files directly on `/software/new` or later on `/software/{id}` by dragging and dropping individual files, entire folders (preserving subdirectory paths), or ZIP archives (with optional extraction).
3. For large packages, enable the local file server under [System → Storages](/storages), copy files over SMB to `\\<server>\software\<slug>\` (`/var/lib/omb/software/<slug>/`), and click **“Sync with disk”** on `/software`.
4. Any package can be exported as a ZIP archive directly from the web UI.

### Modes and execution contexts

| Setting | Values and behavior |
| --- | --- |
| **Mode** | `copy` (copy files to the target directory only), `install` (download to a temporary folder, run the command, then clean up), `copy_and_install` (copy to the target directory and run the command). |
| **`system` context** | Runs once immediately on first OS boot as `SYSTEM` (Windows) or `root` (Ubuntu) inside the `OMBReport` task. |
| **`user` context** | Runs in the user session at sign-in: via **Active Setup** (or `HKLM\...\RunOnce`) on Windows, or **XDG autostart** on Ubuntu. The **“First user only” (`first_user_only`)** option restricts execution to the first user sign-in and automatically removes the temporary runner script (`omb-run.ps1`) and package staging folder afterward. |

### Software bundles (`Software bundles` on `/software`)

`/software` provides two tabs — **`Software packages`** and **`Software bundles`**. A bundle groups multiple packages in a defined order so you can attach a standard stack to boot entries in one click:

- **Bundle editor:** created and edited in the two-column modal dialog `#software-bundle-dialog` (compatible packages and search on the left, installation order on the right).
- **Live references:** updating a bundle’s contents immediately synchronizes `omb-boot` policy for all linked boot entries without republishing the menu.
- **`target_os` compatibility:** a `windows` bundle accepts `windows` and `any` packages; an `ubuntu` bundle accepts `ubuntu` and `any` packages; an `any` bundle accepts `any` packages only.
- **Delete protection (`ON DELETE RESTRICT`):** a package referenced by a bundle or boot entry cannot be deleted, and a bundle attached to a boot entry cannot be deleted. Linked bundles appear under **“Where used”** on the package page.

### Attaching to a boot entry and checking results

1. Open a boot entry under [Library → Boot entries](/installations) and open the two-column software picker dialog (`#dlg-software`) from the **“Advanced”** card:
   - the left pane provides the **`Software bundles | Software packages`** switch, search, and context filters (**“All”** / **“System”** / **“On sign-in”**);
   - the right pane builds a single **“Install order”** queue (`1..N`) with `↑` / `↓` / `×` controls;
   - if a package appears in multiple bundles or is also added directly, OMB deduplicates it automatically by first occurrence; click **“Show resolved”** to inspect the final flattened list.
2. Save the boot entry and publish the menu draft.
3. On first boot of the installed OS, the `OMBReport` runner fetches the JSON package manifest over HTTP from `omb-boot` using a temporary attempt token (8 h TTL), downloads files with SHA-256 verification and `Range` resume, and runs packages in order. Active transfers are visible on [Activity](/).
4. Per-package results (status, exit code, output) appear on the **“Software & files”** tab under [Report history](/wiki/monitoring-and-events) on the machine card. If a package fails and software error checks are enabled under [System → Network](/network#tab-after), the machine receives a **“Needs attention”** marker.

> [!NOTE]
> Software & file delivery requires automatic post-install reporting (`OMBReport`) to be enabled under [System → Network](/network#tab-after) and a Windows answer file, Ubuntu Autoinstall script, or Linux script (`linux_iso`) attached to the boot entry.
