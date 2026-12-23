---
slug: menu-and-drafts
section: panel
order: 10
title: Boot Menu, Drafts, and Publishing
summary: How the menu draft model works, iPXE screen preview, folders, local disk timeout, and rolling back to previous versions.
keywords: [menu, draft, publish, rollback, duplicate boot entries, folders, timeout, drag-and-drop, ipxe, uefi, ovmf, local disk, http boot]
---

Network clients never see half-finished edits. All changes to the menu structure happen in a draft, and clients switch over atomically when you publish.

## How the draft works

When you add a boot item to the menu, rename an entry, reorder rows, or change the timeout, changes are saved in `menu_draft` and `menu_draft_items` in the `omb_control` database.

Whenever the draft differs from the published version, an amber bar appears at the top of every page:

- active version indicator (`v12 → draft`);
- diff summary: `+N` added, `−N` removed, `~N` modified;
- actions: “View changes”, “Discard changes”, and “Publish menu”.

Click “Publish menu” and open “Operations” in the header. OMB verifies the version’s dependencies in the background, including Ubuntu, `linux_iso`, and `memtest_iso` sources (with automatic `bootx64.efi` and `memtest64.efi` signing using the active UEFI CA certificate when configured), and publishes the menu if the checks pass. If a check fails, open the result in “Operations,” resolve the reported issue, and publish again.

If WinPE is still being built, the draft bar shows the affected entry and what to do below its buttons. Wait for the WinPE build to finish in “Operations,” then click “Publish menu” again.

> [!NOTE]
> Editing a boot item under [Library → Boot entries](/installations) does not automatically update the live menu — publish the updated draft to push changes to clients.

## Creating and editing a boot entry (`/installations/new` and `/installations/{id}/edit`)

The boot creation and edit form (when editing, the heading reads `Edit boot · <name>`) has no numbered steps and no decorative PXE screen preview:

- **Source selection:** three tabs — **ISO image** (inline searchable list with `All / Windows / Linux / Service` filters), **Windows WIM build**, and **Custom WinPE**.
- **Package source (Linux):** configures a local ISO repository or an external mirror for Linux families that support network repositories.
- **Installation script:** clean list of matching answer files for the chosen OS family (Windows, Ubuntu, Linux).
- **Advanced card:** opens modal dialogs for WIM components, WinPE/OS drivers, software packages and bundles, and Linux/Memtest86+ kernel options. Each dialog has **Cancel** and **Apply** buttons and guards against accidental backdrop dismissal when there are unsaved changes.
- **Sticky right panel:** **Name** (unified name used across `/installations` and `/menu`), **Folder**, and save actions.

## Duplicating a boot entry

Under [Library → Boot entries](/installations), open the row’s `☰` menu and choose “Duplicate.” The boot entry editor also has a “Duplicate” button. A new entry form opens with `(copy)` at the end of the title and settings from the original entry, including the queue of software packages and bundles. Review the settings and choose a different ISO if needed.

Click **“Create and add to menu”** to add the copy straight to the draft, or **“Create without menu”** to save it only in the library. Publish the draft after preparation to make the new entry available to network clients.

## Boot entry revision history

Every save under [Library → Boot entries](/installations) records a revision with author, timestamp, and changed settings (image, WIM components, installation script, WinPE/OS drivers, software packages and bundles, Linux and Memtest86+ parameters). The boot entries table shows **Created** and **Changed** columns; clicking the editor’s name (for `operator` and `admin`) jumps directly to the revision history card in the boot entry editor, where **“Restore…”** rolls back the boot entry to a previous revision after a pre-flight dependency check.

## Organizing the menu on `/menu`

- **Item order:** drag and drop rows between entries, into a folder, or onto the root `⌂ Main menu` node, or use the move buttons. The tree order matches the iPXE screen order exactly.
- **Menu folders:** group boots into folders (such as `Windows`, `Linux`, `Service`) to keep the root screen uncluttered. Breadcrumbs and `↑ Up one level` appear above the preview screen.
- **Batch removal:** click “Select” at the bottom of the tree, check the items or folders to remove, and click “Remove from menu (N)” — all selected entries are removed from the draft in one step (library boot entries themselves are kept).
- **Item titles:** iPXE text mode only renders ASCII cleanly, so menu item titles use Latin characters.
- **Default item and timeout:** by default, after the timeout expires (for example, 10 s), the machine falls back to the local disk (`Boot local disk`). This protects workstations from accidental reinstallation on reboot.
- **iPXE preview:** the `/menu` page renders an exact preview of the screen operators will see on client machines.

## Falling back to the local disk on UEFI (`Boot local disk`)

On UEFI, iPXE cannot chainload a local EFI bootloader directly (unlike Legacy BIOS). When `Boot local disk` is selected, the menu timeout expires, or the post-install local-boot gate triggers, iPXE exits with `exit 1` and returns control to the UEFI firmware (`BootOrder`).

> [!NOTE]
> Messages such as `start_image() returned 0000007F` and `BdsDxe: failed to start ... "UEFI PXEv4": 0000007F` are the normal exit signal from iPXE, not a failure. They tell the firmware to continue to the next entry in `BootOrder`.

If other network boot entries follow `UEFI PXEv4` in the firmware boot order (for example, Proxmox OVMF expands a single `net0` NIC into `UEFI PXEv4 → UEFI PXEv6 → UEFI HTTPv4 → UEFI HTTPv6`), the firmware will try those entries first before reaching the local disk.

To avoid this delay:

- on physical workstations and servers, disable `IPv6 PXE` and `HTTP Boot` in BIOS/UEFI, leaving only `IPv4 PXE` and the local disk;
- on Proxmox VMs, open the UEFI menu (`Esc` at boot → `Boot Maintenance Manager → Boot Options`) and move the disk directly after `UEFI PXEv4` or remove `PXEv6`/`HTTPv4`/`HTTPv6`;
- or enable “Set disk first in UEFI boot order” under [PXE network → After install](/network) so installed OSes boot straight from disk without entering PXE.

## Version history and rollback

Click “Version history” on [Menu](/menu) to open a modal list of all past publications with author, timestamp, and SHA-256 checksum.

Click “Restore” for an available version, confirm, and check the result in “Operations.” OMB verifies the selected version’s dependencies in the background. If the checks pass, the restored version replaces the active menu and any unpublished draft. If a check fails, clients continue to receive the current menu.

An administrator can also click **“Clear history…”** in the version history dialog header: after password (or OIDC confirmation phrase) verification, older snapshots are removed and the currently active version is kept as the sole `v1` snapshot.

> [!IMPORTANT]
> Rolling back a menu version requires its images, prepared files, and accessible storage. If a dependency is unavailable, check the storage and restore the required files.
