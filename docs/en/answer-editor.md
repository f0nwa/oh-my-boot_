# Answer file editor

Under “Library → Installation scripts”, choose “Add script…” → Windows → “Create in editor” to build an `autounattend.xml` for Windows Setup. Click the title of a ready script in the table to open it. The editor uses a Go port of `cschneegans/unattend-generator`. [Upstream library](https://github.com/cschneegans/unattend-generator).

## The page

- **Contents on the left:** 12 sections — language and region, disk and setup, edition and key, name and time, accounts, Explorer and Start, appearance, network and VMs, remove apps, tweaks and security, scripts, custom XML. Marks: “changed” — the section differs from Windows defaults; a number — how many apps, scripts or custom XML elements; “N notes” — the section has notes.
- **One section in the middle.** Advanced options in steps 2, 5, 6, and 7 are organized into sub-tabs with a live counter of non-default settings. Step 11 (“Scripts”) and step 12 (“Custom XML”) use card layouts; a fullscreen **CodeMirror 6** editor with syntax highlighting, line numbers, and search is available for scripts and XML, along with inserting and saving via the shared **Library → Post-scripts** (`/scripts`) library.
- **Tabs on the right:** “Result” — a plain summary; “Notes” — for example, plain-text passwords or Windows protection turned off; **⛶ XML** button — fullscreen read-only CodeMirror 6 preview of the generated `autounattend.xml` with copy support. “Wipes the disk” appears when the file partitions the disk itself; its menu item gets “WIPES DISK”.
- **Saving and downloading a script.** Enter a title for the library. You can attach the script to any compatible Windows boot entry. When editing, **“Save”** updates the current record and **“Save as new”** creates a separate one. The published menu serves the previous XML until you republish the draft. Any ready `autounattend.xml` can be downloaded from the editor or directly from the row’s `☰` menu on `/answers` (“Download autounattend.xml”).
- The computer name field suggests names from the machine list.
- Generator errors (“line longer than 255 characters”, “at least one administrator is needed” and so on) are shown above the form, and the input stays.
- You can download a file larger than 1 MiB from the editor. The library accepts files up to 1 MiB.
- The page works without JavaScript: moving between sections and “another row” submit the form. With JavaScript, sections switch in place and the summary and XML follow every change.

All roles can open and download scripts. Administrators and operators can save them. The audit log records `windows-answer.create` or `windows-answer.update` with `editor=1`. Computers in the trusted PXE segment can fetch the file, including passwords and keys. “Obscure passwords” encodes passwords in base64.

## Partitioning in network installs

The **“Disk and setup”** section controls how the `windowsPE` pass behaves — whether partitioning is manual or automatic, and where installation progress is displayed:

- **“Windows Setup”** — the editor adds neither `pe.cmd` nor an XML `<DiskConfiguration>` block. The operator selects or partitions the disk manually on the `setup.exe` screen, while all other steps (language, edition and product key, Windows 11 bypasses, user accounts, OOBE, and scripts) remain automated according to the remaining sections; image copy progress is shown in the **standard Windows Setup GUI**.
- **“Wipe and partition the disk automatically”** — the editor strips the standard graphical installer components from `windowsPE` and runs a generated `X:\pe.cmd` script inside a `cmd.exe` console window: it picks the disk (by number, by size and type, or interactively), partitions it (`diskpart.exe`), applies the image (`dism.exe /Apply-Image`), makes the system partition bootable (`bcdboot.exe`), copies `unattend.xml` to `W:\Windows\Panther\unattend.xml`, and restarts (`wpeutil.exe reboot`). `pe.cmd` looks for the image as `<drive>:\sources\install.wim`, so for network installs the Windows image boot script (`omb-answer-setup.cmd`) maps the profile folder once more as `I:` and copies the selected script (`omb-answer.xml`) to `X:\autounattend.xml`. Windows profiles prepared previously can be updated by preparing the profile again.
- **“Custom pe.cmd script”** — the same flow using your own `pe.cmd` script.

During a network installation with automatic GPT partitioning, `Warning: bcdedit skipped.` means WinPE could not set Windows Boot Manager for the next boot. After this warning, `pe.cmd` continues the installation.

### “Edition and key” section and the activation key

- The four top options in **“Edition and key”** (“Ask in Windows Setup”, “Edition with generic setup key”, “Custom product key”, “Key from firmware”) apply **only** when **“Windows Setup”** is selected under “Disk and setup”. In `pe.cmd` modes, the edition or image index is chosen under “What to install from the image” (for `dism.exe`), while the top block of “Edition and key” is ignored and not persisted on save.
- The **“Activation key (optional)”** field works **in all modes** (including `pe.cmd`): the key is written to the `specialize` pass (`Microsoft-Windows-Shell-Setup/ProductKey`) and applied after the WinPE reboot without showing a key prompt.

### Why progress appears in the console instead of the GUI (and why there is no XML partitioning)

The editor (`internal/unattend`, a Go port of `cschneegans/unattend-generator`) intentionally avoids `<DiskConfiguration>` / `<ImageInstall>` XML blocks:
- a single XML cannot switch between GPT and MBR — `pe.cmd` detects the firmware mode (`PEFirmwareType`) at runtime and picks the layout automatically;
- `<DiskConfiguration>` only accepts a fixed `DiskID`, whereas `pe.cmd` uses a VBScript (`target.vbs`) to safely filter disks by size, interface (excluding USB drives), and empty state;
- `pe.cmd` supports features unavailable in `setup.exe` XML: **Compact OS** compression, skipping integrity checks, removing `winre.wim` to omit the recovery partition, custom `diskpart` scripts, and pauses before partitioning/reboot.

Because `pe.cmd` runs via `<RunSynchronous>`, the `setup.exe` GUI wizard is bypassed and all partitioning (`DiskPart`) and image application (`DISM`) progress is shown in the `cmd.exe` console until the first reboot; subsequent passes (`specialize`, OOBE) run in the standard Windows GUI. If you specifically need unattended partitioning with the `setup.exe` GUI progress screen, add `<DiskConfiguration>` and `<ImageInstall>` manually to the XML and upload it as an external file.

## Windows post-script execution phases

Scripts from step 11 (“Scripts”) and the `/scripts` library are embedded in the `<Extensions>` section of `autounattend.xml`. During the `specialize` pass, `ExtractScript` unpacks them to `C:\Windows\Setup\Scripts\unattend-01.ps1` (or `.cmd` / `.reg` / `.vbs`) and generates up to four wrapper scripts that execute your files and capture output to `*.log`:

| Phase (`phase`) | When it runs | Account | Frequency | Wrapper and log |
| --- | --- | --- | --- | --- |
| **During setup, as the system** (`System`) | `specialize` (`RunSynchronous`), before OOBE and user creation | `NT AUTHORITY\SYSTEM` | Once | `Specialize.ps1` → `C:\Windows\Setup\Scripts\Specialize.log` |
| **Default user profile** (`DefaultUser`) | `specialize`, with `C:\Users\Default\NTUSER.DAT` mounted at `HKU\DefaultUser` (`.vbs` is unsupported) | `NT AUTHORITY\SYSTEM` | Once | `DefaultUser.ps1` → `C:\Windows\Setup\Scripts\DefaultUser.log` |
| **On first sign-in** (`FirstLogon`) | `oobeSystem` (`FirstLogonCommands`), first sign-in after OOBE | First administrator (elevated) | Once | `FirstLogon.ps1` → `C:\Windows\Setup\Scripts\FirstLogon.log` |
| **On first sign-in of each user** (`UserOnce`) | `HKU\DefaultUser\...\RunOnce\UnattendedSetup` on each new user’s first sign-in | That user (standard privileges) | Once per profile | `UserOnce.ps1` → `%TEMP%\UserOnce.log` |

- By default, post-script files are **not deleted** from `C:\Windows\Setup\Scripts\` and remain readable by standard users.
- In `FirstLogon.ps1` (when administrator auto-logon is enabled and `KeepSensitiveFiles` is off), only `C:\Windows\Panther\unattend.xml`, `C:\Windows\Panther\unattend-original.xml`, and `C:\Windows\Setup\Scripts\Wifi.xml` are removed automatically. Without auto-logon, `unattend.xml` stays in `C:\Windows\Panther\`.
- To make a one-shot `.ps1` script with sensitive data delete itself (`System` or `FirstLogon` only), append `Remove-Item -LiteralPath $PSCommandPath -Force` at the end and do not print secrets to `stdout`/`stderr`.

## How files open

- **A file saved by the editor** keeps its settings inside the XML: an `<Editor xmlns="urn:omb:unattend-editor" version="1">` element with JSON in CDATA (base64 when passwords are obscured). Windows Setup skips elements of foreign namespaces. Such a file opens exactly. If it was edited by hand since, the editor warns that saving drops the manual edits.
- **A foreign file** (from the Schneegans site, written by hand, from another generator) is taken apart. Known settings go into the form: language and keyboards, time zone, computer name, edition and key, activation key, Windows 11 check bypass, accounts and automatic sign-in, OOBE screens, the `$OEM$` folder, scripts of Schneegans files. Everything else is kept verbatim under “Custom XML” and merged back into the same component when the file is built: a list item (`RunSynchronous`, `DriverPaths`, accounts and the like) is added unless the same item is there; any other element replaces the form's element of the same name.
- **Self-check:** a setting moves into the form only if rebuilding reproduces its value exactly; otherwise it stays as verbatim XML. So nothing is lost on opening. Only XML comments are dropped, and the editor shows how many there were.
- **Scripts of Schneegans files** (`Specialize.ps1`, `FirstLogon.ps1`, `UserOnce.ps1`, `DefaultUser.ps1`) run in the same phases from `C:\Windows\Setup\Scripts\Imported\`; their helper files stay as they were.
- UTF-16 files with a BOM are read.

A banner above the form lists what went into the form and what stays as custom XML.

## Limits

- The original's final XSD check of the XML is not ported; the port only checks that the XML is well-formed.
- Parse errors of custom XML (Wi-Fi profile, taskbar, Start tiles, AppLocker) come from Go, not .NET: the message starts the same, the reason is worded differently.
- Start pins JSON is accepted as by the original (cut-off text is fine), but without comments and single quotes.
- Custom components are added in row order; on the site, the order of several custom components of one pass is random.

Details: [internal/unattend/UPSTREAM.md](../../internal/unattend/UPSTREAM.md) (in Russian).

## Shared answer-file lists

Library → Installation scripts has tables for Windows and Ubuntu. **Created** shows the date, time, and account that created or uploaded the script. **Changed** shows when and by whom the content, name, or description was last edited. A dash means no edit is recorded. Click the Changed heading to sort by edit date, or search for a username to find scripts they edited. The Windows and Ubuntu editors and the uploaded YAML viewer also show this information.

**Designed for** shows Windows script settings from the XML (architecture, edition or index, language, partitioning, Windows 11 bypasses, and key) or **Ubuntu Desktop**. When you create a boot entry, OMB blocks architecture, edition, or index mismatches based on `install.wim` metadata, asks you to confirm compatibility warnings, and shows the manual check result for the selected image.

“Ready” means the file has been saved and prepared for use in OMB. It does not confirm a successful OS installation. The state tooltip describes the checks performed; the SHA-256 tooltip contains the complete digest.

**Used in** shows links to saved boot entries and a separate count of published menu items. Each published item counts toward the script used when it was published, even if the boot entry has changed. If OMB cannot read usage data, it shows that usage is unknown.

Windows disk descriptions come from unchanged editor settings or conservative XML analysis. Arbitrary commands are shown as script-defined actions with an unknown target. Finding no automatic partitioning does not guarantee data preservation. Ubuntu shows manual selection, installer-selected disk or an exact serial number. Row actions are grouped in the menu on the right and respect the account's role.

## License

unattend-generator is MIT licensed, © Christoph Schneegans. License text: [internal/unattend/LICENSE-unattend-generator.txt](../../internal/unattend/LICENSE-unattend-generator.txt). The original's resources (`internal/unattend/resource/`: PowerShell and VBScript scripts, lookup tables) are copied unchanged.

## Updating the port from upstream

The port is checked against the original with golden files: `internal/unattend/testdata/golden/*.json` are settings, `*.xml` or `*.err` what the original C# library made of them. `go test ./internal/unattend/` compares the port's output byte for byte. Building the project needs no .NET; only regenerating golden files does (`apt-get install dotnet-sdk-8.0`).

1. Run `scripts/unattend-update.sh <commit>`. The script:
   - fetches upstream at that commit into `tools/unattend-golden/upstream/`;
   - copies `resource/` to `internal/unattend/resource/`;
   - writes the new commit into `generator.go` (`UpstreamCommit`), `UPSTREAM.md` and `tools/unattend-golden/fetch.sh`;
   - regenerates the golden files with the new original (`scripts/unattend-golden.sh`);
   - lists the changed C# files and runs the tests.
2. If tests fail, port the changes from `git -C tools/unattend-golden/upstream diff <old> <new> -- modifier/ Main.cs`: modifier `X.cs` goes to `internal/unattend/modifiers_*.go` (functions are named after the C# classes), the settings model to `config.go`. The test prints the first line that differs.
3. Add new upstream settings to the form (`templates/answer_editor.html`, translations in `internal/control/i18n_editor.go`) and, if foreign files carry them, to the import (`importer.go`).
4. Add golden files for new settings: JSON in `testdata/golden/`, then `scripts/unattend-golden.sh testdata/golden/<name>.json`.
5. Update the date in `UPSTREAM.md`, run `go test ./...`, commit.

A dry run — the script on the current commit — changes no golden file or resource and the tests pass. On 24.10.2026 upstream had no commits after `27237f8`.


## Manual installation checks

1. After installation, open the script row’s **Actions** menu (☰) and choose **Record result…**. Select **Installation succeeded** or **Installation failed**. For a Windows script, select the image you tested or leave **Not selected (general check)**. Fill in **Machine or model** and **Comment** if needed, then select **Record result**. OMB saves the author and date automatically.
2. To see the entries, select **History** or **more N** in the **Checks by image** column. Use **Show more** to load earlier entries.
3. To correct an entry, open its **Actions** menu (☰), choose **Edit**, make the changes, and select **Save changes**. The entry shows when it was changed alongside the original author and creation date.
4. To remove an entry, choose **Delete** from its menu and confirm. OMB refreshes the table when you close the dialog. If you delete an image’s latest check, the table shows the previous one, if available.

Administrators can edit or delete any entry. Operators can edit or delete their own entries. Observers can open the history. Changes to check history take effect without republishing the menu.

New scripts and copies show **Not checked**. If the script content changes, earlier checks are marked **For earlier content**. Test the new version and record a new result.
