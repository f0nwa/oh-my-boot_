# Windows 11: network installation through WinPE in OMB

[Русская версия](../windows11-winpe-pxe.md). This guide covers current ISO profiles. Static entries and separate shares from the first trials are retired.

## Preparation

1. Connect storage and find (or upload) a Windows 11 x64 ISO under **Library → Images** (`/images`), then click `↻ Check`. See the [storage guide](images-installation.md) for storage setup.
2. Optionally create or upload `autounattend.xml` under **Library → Installation scripts** (`/answers`), reusable post-scripts under **Library → Post-scripts** (`/scripts`), software packages and bundles under **Library → Software & files** (`/software`), and WinPE or target OS drivers under **Library → Drivers** (`/drivers`).
3. Open **Library → Boots → New boot** (`/installations/new`), select the inspected ISO (optionally swapping `boot.wim` or `install.wim`/`.esd`), attach an installation script, WinPE drivers, OS drivers by model, and software packages/bundles. Saving automatically prepares the profile and `boot.wim`.
4. Add the boot entry to the menu draft and click **Publish menu**. Publishing verifies dependencies. Saving a draft alone does not change the client menu.

See the [Control guide](control-installation.md#winpe-driver-catalog) for XML and driver selection. Examples cover [language settings](../../examples/windows-answer-language-only.xml) and [an installation key without disk selection](../../examples/windows-answer-key-no-disk.xml); check their suitability for the specific ISO.

## Boot and diagnostics

iPXE starts WinPE through `wimboot`. The prepared `omb-setup.cmd` connects installation media through `ombwinpe` using `omb-iso` and starts Setup, passing the selected XML. NAS credentials stay on the server. If the source is unavailable, check WinPE networking, the ISO profile and SMB. If the disk is missing, check the selected storage controller driver.

For Windows 11, verify client compatibility including UEFI and TPM (or enable the desired bypasses in the `autounattend.xml` editor). After the first Windows boot with `OMBReport` enabled, the machine card displays hardware inventory (including RAM module `PartNumber`/`S/N` and battery `S/N`), the persistent **Hardware changes** tab, applied OS driver packs and `omb-drivers.log`, installed OEM drivers, problem PnP devices, and software package statuses; the report can also be sent by mail (EWS/SMTP) or pushed to an external API ([`omb.device.v1`](device-api.md)).

## Menu recovery and repeat acceptance

Use **Menu → Version history** to return to a published version while its dependencies remain available. This does not restore deleted ISOs or undo client disk changes. See the [offline release guide](offline-release.md) for package rollback, and the embedded Wiki ([08-windows-winpe.md](../../internal/control/wiki/en/08-windows-winpe.md)) for WinPE diagnostics.
