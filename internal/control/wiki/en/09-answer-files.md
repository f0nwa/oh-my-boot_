---
slug: answer-files
section: os-scenarios
order: 20
title: Installation Scripts and Answer File Editor
summary: Windows and Ubuntu script library, autounattend.xml uploads and editing, install.wim compatibility checks, and manual test records.
keywords: [scripts, answer files, autounattend, unattend, xml, editor, generator, pe.cmd, compatibility, save as new]
---

[Library → Installation scripts](/answers) brings together answer files for Windows (`autounattend.xml`), Ubuntu (`user-data`), and other Linux distributions (**Preseed** for Debian and Astra Linux, **Kickstart** for Rocky/AlmaLinux/Fedora/CentOS Stream/RED OS, and **Alterator** `autoinstall.scm` for ALT Linux) across `All | Windows | Ubuntu | Linux` tabs. Scripts are not locked to a single ISO — one verified answer file can be reused across multiple images.

## Built-in `autounattend.xml` editor for Windows

OMB includes an offline Go port of `cschneegans/unattend-generator` (`internal/unattend`). To open the editor, choose “Add script…” → Windows → “Create in editor”.

- **12 configuration sections with in-step tabs:** language and keyboard layouts, edition and product key, disk partitioning, user accounts, Windows 11 requirement bypasses (TPM/Secure Boot/RAM if needed), OOBE settings, File Explorer and taskbar tweaks, inbox app removal, Wi-Fi, custom scripts, and custom XML. Advanced options in steps 2, 5, 6, and 7 are organized into sub-tabs with a live counter of non-default settings.
- **Fullscreen code editor (CodeMirror 6) and XML preview:** scripts in step 11, custom XML components in step 12, and other script/JSON/XML fields support a fullscreen editor with syntax highlighting, line numbers, and search. The **⛶ XML** button in the top-right corner of the editor opens the live generated `autounattend.xml` in a fullscreen read-only view with copy support.
- **Post-scripts library integration:** in step 11 (“Scripts”), insert a reusable script with **“+ From post-scripts”** or save a script to the shared library with **“To post-scripts”** — see [Post-scripts and Software Repository](/wiki/post-scripts-and-software).
- **Uploading and downloading XML:** choose “Add script…” → Windows → “Upload XML…” (file up to 1 MiB). The editor moves unknown scripts and tags into compact lists with read-only preview and undoable removal, and stores editor settings in `<Editor xmlns="urn:omb:unattend-editor" version="1">`. Any ready Windows script can be downloaded directly from the row’s `☰` menu on `/answers` (“Download autounattend.xml”).
- **“Windows Setup” mode:** the editor adds no automatic partitioning (`pe.cmd` or `<DiskConfiguration>`). The operator selects and partitions the disk manually on the `setup.exe` screen, while all remaining settings (language, edition and key, Win11 bypasses, accounts, OOBE, scripts) are applied automatically and copy progress is shown in the Windows Setup GUI.
- **“Wipe and partition the disk automatically” mode:** instead of the `setup.exe` GUI wizard, the `windowsPE` pass runs a generated `pe.cmd` (`diskpart.exe` + `dism.exe /Apply-Image` + `bcdboot.exe`), and the WinPE boot script maps the profile folder to `I:`. As a result, partitioning and image application (`DISM`) progress appears in the `cmd.exe` console until the first reboot (subsequent Windows phases run in the GUI). The editor uses `pe.cmd` rather than `<DiskConfiguration>` XML so a single file can auto-detect UEFI/GPT vs BIOS/MBR, safely filter target disks via VBScript (non-USB, size, empty state), and support options like Compact OS or removing `winre.wim`. These scripts are flagged with an explicit **“Changes partitions”** warning badge in the table so operators do not pick them by mistake. If you need unattended partitioning inside the `setup.exe` GUI, add `<DiskConfiguration>` and `<ImageInstall>` manually and upload the file as an external XML.
- **“Edition and key” section:** the four top edition/setup-key radio options apply **only** in “Windows Setup” mode (in `pe.cmd` mode, the edition or image index is chosen under “Disk and setup” for `dism.exe`, and those radio options are neither applied nor persisted). The **“Activation key (optional)”** field works **in all modes**, including `pe.cmd`: the key is written to the `specialize` pass and applied after the WinPE reboot without a key prompt.

> [!WARNING]
> An answer file with automatic partitioning destroys all partitions on the target disk without further confirmation. Always check the “Changes partitions” badge and test the scenario on a non-production machine before publishing to the shared menu.

## Editing an existing script

Click the title of a ready Windows script in the table. **“Save”** updates the record used by linked boot entries. **“Save as new”** creates a separate script. Select the new script in a boot entry to use it.

The published PXE menu continues serving the previous XML. Republish the draft to serve the changes to clients. [Boot menu, draft, and publishing](/wiki/menu-and-drafts).

For Ubuntu, you can open an editor-generated script for editing or view an uploaded YAML file. [Ubuntu Desktop and Autoinstall](/wiki/ubuntu-desktop).

For **Linux (Preseed / Kickstart / Alterator)**, OMB provides a built-in CodeMirror 6 text editor with starter templates (3 Preseed, 3 Kickstart, and 2 Alterator templates), file uploads (`.cfg` / `.ks` / `.scm`), automatic **“wipes disk”** detection, and full version history with line-by-line diff and restore. At boot time, `omb-boot` automatically injects the local HTTP repository URL (when an ISO is selected) along with `OMBReport`, `/software`, and `local_boot` hooks.

In both the Windows and Ubuntu tables, **Created** shows the account, date, and time for script creation or upload. **Changed** shows who last edited the content, name, or description and when. A dash means no edit is recorded. Click the Changed heading to sort by edit date, or search for a username to find scripts they edited. The editors and the uploaded YAML viewer also show this information.

## Compatibility checks with Windows images

When you select a Windows script for a boot entry, OMB compares it against `install.wim` metadata. An architecture, edition, or index mismatch blocks the script selection. Confirm warnings such as a language mismatch or MBR partitioning. OMB also shows the manual check result for the script with the selected image. [Library → Boot entries](/installations).

Creating a boot also uses smart **“OS + Script”** menu title composition that strips duplicated OS prefixes automatically.

## Manual installation checks

**Ready** means the file is prepared for use. Windows and Ubuntu test results appear in the **Checks by image** column under [Library → Installation scripts](/answers).

1. After installation, open the script row’s **Actions** menu (☰) and choose **Record result…**. Select **Installation succeeded** or **Installation failed**. For Windows scripts, you can select the image you tested. Add the machine or model and a comment if needed, then select **Record result**.
2. Select **History** or **more N** in the Checks by image column. To correct an entry, open its **Actions** menu (☰), choose **Edit**, make the changes, and select **Save changes**. The edit date appears alongside the original author and creation date.
3. To remove an entry, choose **Delete** from its menu and confirm. OMB refreshes the table when you close the dialog. If you delete an image’s latest check, the table shows the previous one, if available.

Administrators can edit or delete any entry. Operators can edit or delete their own entries. Observers can open the history. If the script content changes, test the new version and record a new result. Earlier checks are marked **For earlier content** in the history.
