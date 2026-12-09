---
slug: post-scripts-and-software
section: os-scenarios
order: 50
title: Post-Scripts and Software Repository
summary: Shared post-install script library for Windows and Ubuntu (/scripts) and centralized post-install software & file deployment (/software).
keywords: [post-scripts, scripts, software, packages, active setup, xdg, autostart, deployment, files]
---

OMB separates two post-install automation mechanisms: **Post-scripts** (`/scripts`) for reusable code embedded in answer files, and **Software & files** (`/software`) for delivering installers, archives, and configuration files over HTTP after the first OS boot.

## Post-scripts library (`/scripts`)

[Library → Post-scripts](/scripts) stores reusable scripts (PowerShell, CMD, Registry, VBScript, JavaScript for Windows, and `/bin/sh` for Ubuntu) so you do not have to copy-paste the same code into every answer file.

1. **Create a script:** click “+ New script” on `/scripts`, choose the platform (**Windows** or **Ubuntu**), set a title, stage/type, and edit the code in the fullscreen **CodeMirror 6** editor.
2. **Insert into an answer file:** in the Windows editor (step 11 “Scripts”) or Ubuntu editor (“Post-install script” section), click **“+ From post-scripts”** and pick an entry. Conversely, save any script from an answer file to the shared library with **“To post-scripts”**.
3. **Controlled updates:** when you edit a script on `/scripts`, an **“Updates available”** indicator appears (with a matching toolbar filter). Click **“Update in answer files”**: OMB lists every linked answer file and leaves files with local edits unchecked by default so custom tweaks are not overwritten. Republish the menu draft after updating answer files.

## Software & files repository (`/software`)

[Library → Software & files](/software) lets you host installers (`.msi`, `.exe`, `.deb`, `.sh`), archives, and configuration files on the OMB server and deploy them automatically after Windows or Ubuntu finishes installing.

### Creating and populating a package

1. Click **“+ New package”** (`/software/new`), choose the OS (**Windows** or **Ubuntu**), set a `slug` (ASCII letters, digits, `-`, `_`, `.`), title, mode, and command.
2. Upload files directly on `/software/new` or later on `/software/{id}` by dragging and dropping individual files, entire folders (preserving subdirectory paths), or ZIP archives (with optional extraction).
3. For large packages, enable the local file server under [System → Storages](/storages), copy files over SMB to `\\<server>\software\<slug>\` (`/var/lib/omb/software/<slug>/`), and click **“Sync with disk”** on `/software`.
4. Any package can be exported as a ZIP archive directly from the web UI.

### Modes and execution contexts

| Setting | Values and behavior |
| --- | --- |
| **Mode** | `copy` (copy files to the target directory only), `install` (download to a temporary folder, run the command, then clean up), `copy_and_install` (copy to the target directory and run the command). |
| **`system` context** | Runs once immediately on first OS boot as `SYSTEM` (Windows) or `root` (Ubuntu) inside the `OMBReport` task. |
| **`user` context** | Runs in the user session at sign-in: via **Active Setup** (or `RunOnce`) on Windows, or **XDG autostart** on Ubuntu. The **“First user only” (`first_user_only`)** option restricts execution to the first user sign-in. |

### Attaching to a boot entry and checking results

1. Open a boot entry under [Library → Boot entries](/installations), add the required packages in the **“Software & files”** section, and arrange execution order with `↑` / `↓`.
2. Save the boot entry and publish the menu draft.
3. On first boot of the installed OS, the `OMBReport` runner fetches the JSON package manifest over HTTP from `omb-boot` using a temporary attempt token (8 h TTL), downloads files with SHA-256 verification and `Range` resume, and runs packages in order. Active transfers are visible on [Activity](/).
4. Per-package results (status, exit code, output) appear on the **“Software & files”** tab under [Report history](/wiki/monitoring-and-events) on the machine card. If a package fails and software error checks are enabled under [System → Network](/network#tab-after), the machine receives a **“Needs attention”** marker.

> [!NOTE]
> Software & file delivery requires automatic post-install reporting (`OMBReport`) to be enabled under [System → Network](/network#tab-after) and an answer file (Windows XML or Ubuntu Autoinstall) attached to the boot entry.
