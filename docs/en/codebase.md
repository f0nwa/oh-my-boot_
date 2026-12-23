# oh my boot_ (OMB) Codebase Guide

[Русская версия](../codebase.md)

Developer guide to the `oh my boot_` source tree: Go stack, `cmd/` entrypoints, `internal/` packages, answer-file and WinPE script generation, and the on-the-fly dynamic injection pipeline inside `omb-boot`.

For an operational view of `systemd` services, sockets, databases, and server directories, see [architecture.md](architecture.md).

---

## 1. Stack and Core Principles

The entire OMB backend is written in **Go** (version pinned in [go.mod](../../go.mod) — `go 1.27.2`) relying on the standard library (`net/http`, `html/template`, `encoding/xml`, `crypto/*`) with no web frameworks and no ORM. The web UI is server-rendered with `html/template` and small modular vanilla JS files without a bundler.

There are only **6** direct external Go dependencies in [go.mod](../../go.mod):

| Module | Purpose |
| --- | --- |
| `github.com/jackc/pgx/v5` | PostgreSQL driver and connection pool (`omb_control`, `omb_images`, `omb_boot`) |
| `go.yaml.in/yaml/v3` | Parsing, validation, and targeted AST edits (`yaml.Node`) for Ubuntu `user-data` |
| `github.com/santhosh-tekuri/jsonschema/v6` | JSON Schema validation |
| `github.com/openwall/yescrypt-go` | `yescrypt` password hashing for Ubuntu Autoinstall and SFTP |
| `golang.org/x/crypto` | Cryptography, built-in SFTP server, key/password handling, `md4` for EWS NTLMv2 |
| `golang.org/x/sys` | Linux system calls (`unix`, permissions, file operations) |

All other protocols and algorithms (LDAPv3, OIDC/PKCE/JWT, TOTP RFC 6238 + SVG QR encoder, Exchange EWS SOAP + NTLMv2, SMTP client `STARTTLS`/Implicit TLS/`multipart/alternative`, `omb.device.v1` outbound API client and canonical hashing with `HMAC-SHA256`, Authenticode PE multi-signing, Windows `.inf` parser, Myers diff, embedded Wiki Markdown renderer, Windows BCD hive patching, CP866 ZIP decoder) are implemented in pure Go with zero additional dependencies.

PostgreSQL schemas and cumulative migrations live outside Go code under `deploy/sql/`:
- bootstrap schemas: `deploy/sql/control.sql`, `deploy/sql/images.sql`, `deploy/sql/boot.sql`;
- per-database migrations: `deploy/sql/migrations/omb_control/`, `deploy/sql/migrations/omb_images/`, `deploy/sql/migrations/omb_boot/`.

---

## 2. Entrypoints (`cmd/`)

`cmd/` contains 5 daemon services and 7 CLI utilities (each entrypoint is a thin `main.go`, with all logic under `internal/`):

### Services

| Binary | Logic package | Purpose |
| --- | --- | --- |
| `cmd/omb-control` | `internal/control` | HTTPS web panel, API, users/2FA/LDAP/OIDC, SFTP (`:2022`), background queues, editors, menu draft, outbound mail & Device API workers |
| `cmd/omb-boot` | `internal/boot` | HTTP (`:8080`) for PXE clients: `menu.ipxe`, assets, on-the-fly injections into `omb-answer.xml` / `user-data` / Linux scripts, software delivery, `OMBReport` ingestion |
| `cmd/omb-images` | `internal/images` | Local/SMB/NFS storage inventory, ISO/WIM inspection (`wimlib-imagex`), ISO migration, SHA-256 indexing |
| `cmd/omb-agent` | `internal/agent` | The sole `root` service: `dnsmasq`, Samba, mounts, WinPE `boot.wim` builds, `os-drivers`, Linux/Memtest ISO prep, network/NAT/NTP |
| `cmd/omb-update` | `internal/update` | Socket-activated service for checking, downloading, verifying, and applying `.deb` updates |

### CLI and Helper Utilities

| Binary | Purpose |
| --- | --- |
| `cmd/omb` (`internal/ombcli`) | Primary administrator CLI (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`) |
| `cmd/omb-setup` (`internal/setup`) | Initial server setup wizard |
| `cmd/omb-controlctl` | `omb-control` administration (accounts, password/2FA reset, etc.) |
| `cmd/omb-agentctl` | CLI client for the `omb-agent` Unix socket |
| `cmd/omb-imagesctl` | CLI client for the `omb-images` Unix socket |
| `cmd/omb-winiso-prepare` | Windows ISO profile preparation (`boot.wim` extraction, `omb-setup.cmd` rendering) |
| `cmd/omb-ubuntu-source-check` | Ubuntu source readiness verification |

---

## 3. Package Map (`internal/`)

### Core Services

- **`internal/control/`** — the largest package: HTTP server, routing, CSRF/sessions/RBAC, PostgreSQL store (`store.go`, `*_store.go`), Unix-socket clients to `omb-boot`/`omb-images`/`omb-agent`/`omb-update` (`clients.go`), background queue scheduler (`TaskRunner`), built-in SFTP server, editors, unified Linux pipeline (`linux*.go`), software bundles (`software_bundles.go`), machine hardware change history (`machine_hardware_history.go`), driver comparison and deduplication (`driver_compare.go`), script application stats (`answer_script_stats.go`), background workers `MailNotifier` (`mail_*.go`) and `DeviceSyncWorker` (`device_api_*.go`), revision history and Myers diff (`textdiff.go`), RU/EN localization (`i18n*.go`).
  - `internal/control/templates/` — `html/template` files and unified `style.css`.
  - `internal/control/assets/` — embedded static assets and fonts.
  - `internal/control/wiki/{ru,en}/` — embedded Wiki sources (`/wiki`, 19 RU/EN articles).
  - `internal/control/ldapclient/` — pure Go LDAPv3 client (Active Directory, LDAPS/StartTLS, nested groups).
  - `internal/control/oidcclient/` — OIDC/JWT + Keycloak Admin API (PKCE S256, Back-Channel Logout).
  - `internal/control/totp/` — RFC 6238 TOTP and built-in SVG QR generator.
- **`internal/mailclient/`** — pure Go mail transport: Exchange EWS SOAP `CreateItem` (NTLMv2/Basic, HTTPS + CA PEM), SMTP (`STARTTLS`/`Implicit TLS`/`plain`, `PLAIN`/`LOGIN`, `multipart/alternative`), and `Sender` router with `ews_smtp` fallback.
- **`internal/apiconnector/`** — pure Go outbound Device API (`omb.device.v1`) client: canonical JSON envelope (`types.go`), deterministic `identity.fingerprint` and `comparison.hardware_hash` (`hash.go`), neutral `X-Source-*` headers, `Idempotency-Key`, `Bearer`/`X-API-Key` auth, and `X-Signature-256` (`HMAC-SHA256`, `client.go`).
- **`internal/boot/`** — PXE client HTTP serving (`http.go`), `menu.ipxe` publishing and filtering (`menu.go`, `publisher.go`, `maintenance.go`), event log and `machine_key` (`events*.go`, `machine_key.go`), post-install protection (`after_install*.go`), injection pipeline (`uefi_boot_order.go`, `install_report_inject.go`, `os_drivers_inject.go`, `ubuntu_report.go`, `linux_preseed.go`), Linux & Memtest86+ assets (`linux_assets.go`, `memtest_assets.go`), software policy and delivery (`software_policy.go`), cumulative application counters (`os_driver_stats.go`, `answer_script_stats.go`), and Unix-socket API for `omb-control` (`control_api.go`).
- **`internal/images/`** — storage scanning, ISO/WIM inspection, uploads, and ISO migration.
- **`internal/agent/`** — `dnsmasq`, Samba, mounts (`local_dir`, SMB, NFS, `omb-winiso@`, `/mnt/omb-linux/<id>`), WinPE `boot.wim` driver injection, 4-family Linux ISO inspection/prep (`linux_iso.go`) and Memtest86+ (`memtest_iso.go`), `os-drivers` catalog (`.inf` inspection, upload, deletion, move), networking, and Secure Boot certificates.
- **`internal/update/`** — release checks, `SHA256SUMS.sig` verification, `offline-deploy.sh` execution, and live log streaming.

### Answer Files, WinPE, and Drivers

- **`internal/unattend/`** — full Go port of `cschneegans/unattend-generator` for generating and importing Windows `autounattend.xml` (see [Section 4](#4-how-answer-files-winpe-scripts-and-menus-are-generated) and [internal/unattend/UPSTREAM.md](../../internal/unattend/UPSTREAM.md)).
- **`internal/autoinstall/`** — compiler, validator, and importer for Ubuntu `user-data` (`cloud-init`/`subiquity` YAML).
- **`internal/winpe/`** — `omb-setup.cmd` / `omb-answer-setup.cmd` rendering, IP/timeout/exit-action patching, scenario assembly, and Strelec BCD hive editing.
- **`internal/drivers/`** — shared types, Windows `.inf` parser (`ParseINF`: `DriverVer`, `Provider`, `Class`, `SHA-256`, `HardwareIDs`, `CompareDriverVersions`), and WinPE driver validation rules.

### Storage, Network, and Support Packages

- **`internal/localstorage/`**, **`internal/smbstorage/`**, **`internal/nfsstorage/`** — validation and handling of local, SMB, and NFS storages.
- **`internal/network/`** — PXE network settings model, `dnsmasq` config generation, and NAT rules.
- **`internal/secureboot/`** — certificates, Authenticode PE multi-signing, and Secure Boot USB kit generation.
- **`internal/peercred/`** — `SO_PEERCRED` (client UID/GID) checks on local Unix sockets.
- **`internal/oui/`** — embedded MAC OUI vendor lookup table.
- **`internal/ombcli/`**, **`internal/setup/`** — `omb` CLI and `omb-setup` wizard logic.

---

## 4. How Answer Files, WinPE Scripts, and Menus Are Generated

All boot artifacts are first built by Go code on save or publish and written to disk as immutable files.

### Windows `autounattend.xml` (`internal/unattend`)

`internal/unattend` is a Go port of the C# library `cschneegans/unattend-generator` (pinned commit and divergences are recorded in [internal/unattend/UPSTREAM.md](../../internal/unattend/UPSTREAM.md), verified against `testdata/golden/`):

- **`internal/unattend/resource/`** — embedded (`//go:embed`) upstream PowerShell/VBScript templates and helpers.
- **`config.go`, `form.go`, `validate.go`** — editor model and web form parsing.
- **`modifiers_basic.go`, `modifiers_disk.go`, `modifiers_bloatware.go`, `modifiers_optimizations.go`, `modifiers_wifi.go`** — XML DOM modifiers.
- **`dom.go`, `xpath.go`, `serialize.go`, `generator.go`** — custom XML DOM and serialization to `autounattend.xml`.
- **`editor.go`, `importer.go`** — OMB extensions: `Build` embeds `<Editor xmlns="urn:omb:unattend-editor">` with the saved JSON config, and `Open` reloads both generated and externally uploaded XML without losing unknown elements (`ExtraXML`, `ImportedScripts`).

The resulting XML is saved in `omb_control` and published to `omb-boot` assets at `windows-answers/<id>/<sha256>/omb-answer.xml` (each save also records a revision in `script_revisions`).

### Ubuntu `user-data` and `meta-data` (`internal/autoinstall`)

- **`config.go`** (`Compile`, `Normalize`, `Validate`, `Render`) builds the `cloud-init`/`subiquity` YAML from the editor form.
- **`desktop.go`**, **`network.go`**, **`repository.go`**, **`ssh.go`**, **`source.go`** build their respective YAML sections.
- **`password.go`** (`HashYescrypt`) hashes the user password.
- **`upload.go`** (`ValidateUploadedUserData`) validates uploaded `user-data` files and detects disk-wiping configs.
- On publish, `internal/boot/autoinstall_assets.go` writes the immutable NoCloud pair `ubuntu-autoinstall/<installation_id>/<sha256>/{user-data,meta-data}`.

### WinPE Startup Scripts (`internal/winpe`)

- Base template: [deploy/boot-assets/windows-profiles/omb-setup.cmd.in](../../deploy/boot-assets/windows-profiles/omb-setup.cmd.in).
- **`internal/winpe/render.go`**: `RenderProfileStartup` / `RenderSplitInstallStartup`, `RenderAnswerStartup` / `RenderAnswerStartupSubdir`, `RenderDriverStartup`.
- **`wait.go`**, **`server_ip.go`**, **`exit_action.go`** update network wait timeouts, server IP, and exit action without rebuilding WIMs.
- **`strelec.go`**, **`strelec_bcd.go`** adapt network boot and patch binary BCD hives for Strelec images.

### Linux Scripts (`linux_answers`), Secure Boot, and Software Policy

- Text Linux scripts (`Preseed` for Debian and Astra Linux, `Kickstart` for RHEL/Fedora/AlmaLinux/Rocky/CentOS Stream/RED OS, `Alterator` `.scm` for ALT Linux) are edited under `/linux-answers/*` (CodeMirror 6, starter templates, `wipes_disk` detection, `script_revisions`). On menu publish, `omb-control` pushes boot configs to `omb-boot` (`linux-installations.json`), and when an OMB UEFI CA certificate is active, automatically dual-signs `bootx64.efi` (`StageLinuxShim`) and `memtest64.efi` (`StageMemtest`) via `secureboot.SignPEAppend`.
- Software bindings (`installation_software_items`) are expanded by `ResolveInstallationSoftwareItems` into a flat ordered list deduplicated by first occurrence and synced to `omb-boot` (`software-policy.json`) without republishing the menu.

### PXE Menu `menu.ipxe`

The menu draft lives in `omb_control` (`internal/control/menu*.go`), is rendered to an iPXE script on publish, and is atomically transferred over Unix socket to `omb-boot` (`internal/boot/publisher.go`, `internal/boot/menu.go`).

---

## 5. On-the-Fly Dynamic Injection Pipeline (`omb-boot`)

When a PXE client requests an answer file over HTTP from `omb-boot`, the handler in [internal/boot/http.go](../../internal/boot/http.go) reads the base file into memory and passes it through a chain of Go injections **for that specific client** before responding. The base file on disk remains untouched.

```mermaid
flowchart TD
    Req["Client HTTP GET"] --> Split{"Answer file type"}

    Split -->|"omb-answer.xml"| W0["Read base XML from disk"]
    W0 --> W1["1. softenWindowsPEBCDEdit\n(uefi_boot_order.go)"]
    W1 --> W2["2. injectWindowsUEFIBootFirst\n(when ClientUEFIFirst is on)"]
    W2 --> W3["3. injectWindowsInstallReport\n(one-time token -> OMBReport)"]
    W3 --> W4["4. injectWindowsOSDriverTargetsWithReport\n(offlineServicing + X:\\omb-drv.cmd in pe.cmd)"]
    W4 --> WOut["Response to client (in memory)"]

    Split -->|"user-data"| U0["Read base YAML from disk"]
    U0 --> U1["1. injectUbuntuReporting\n(ubuntu_report.go)"]
    U1 --> U2["2. injectUbuntuUEFIBootFirst\n(when ClientUEFIFirst is on)"]
    U2 --> U3["3. injectUbuntuInstallReport\n(one-time token -> systemd unit)"]
    U3 --> UOut["Response to client (in memory)"]

    Split -->|"preseed.cfg / ks.cfg / autoinstall.scm"| L0["Read Linux script from linux-installations.json"]
    L0 --> L1["RenderPreseed / RenderKickstart / RenderAlterator\n(linux_preseed.go)"]
    L1 --> L2["Inject local HTTP repo / mirror\n+ /boot/linux-postinstall.sh hook (OMBReport + /software + local_boot)"]
    L2 --> LOut["Response to client (in memory)"]
```

### Windows (`omb-answer.xml`, [internal/boot/http.go:712–761](../../internal/boot/http.go#L712-L761))

1. **`softenWindowsPEBCDEdit`** ([uefi_boot_order.go](../../internal/boot/uefi_boot_order.go)) — converts a fatal `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} || call :fail ...` failure inside `X:\pe.cmd` into a non-fatal warning on multi-ESP machines.
2. **`injectWindowsUEFIBootFirst`** ([uefi_boot_order.go](../../internal/boot/uefi_boot_order.go)) — adds `bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst` in `specialize` when enabled.
3. **`injectWindowsInstallReport`** ([install_report_inject.go](../../internal/boot/install_report_inject.go)) — issues a one-time attempt token (`issueInstallReportToken`) and injects a compact `OMBReport` bootstrap command (within the 259-character `RunSynchronousCommand` limit). On first Windows boot, the task fetches `GET /boot/ir-script.ps1`, verifies its digest against `WindowsInstallReportScriptSHA256()`, collects hardware inventory (CPU, RAM/DDR with `PartNumber`/`S/N`, disks/S.M.A.R.T., GPU, battery with `S/N` via `powercfg /batteryreport /xml` and WMI `BatteryStaticData`, Secure Boot/TPM), problem PnP devices, OEM drivers, `setuperr.log` and `omb-drivers.log`, downloads and runs attached software packages/bundles from `/software`, submits `POST /boot/ir?t=<token>`, and self-deletes.
4. **`injectWindowsOSDriverTargetsWithReport`** ([os_drivers_inject.go](../../internal/boot/os_drivers_inject.go)) — matches active OS driver packs/subfolders by MAC/SMBIOS (`ResolveTargetsForClient`), injects `<DriverPaths>` into `offlineServicing`, and for `X:\pe.cmd` auto-partitioning injects **`X:\omb-drv.cmd`** (`dism.exe /Add-Driver`, live progress pings via `X:\omb-ping.vbs`, and `W:\Windows\Panther\omb-drivers.log`) right before `wpeutil reboot`.
5. **Without an answer file ([http.go:379](../../internal/boot/http.go#L379)):** when OS drivers match a Windows boot entry without an attached XML, `omb-boot` synthesizes a minimal XML via `injectWindowsOSDriverTargets(nil, targets)` containing only the `offlineServicing` pass.

### Ubuntu (`user-data`, [internal/boot/http.go:685–711](../../internal/boot/http.go#L685-L711))

1. **`injectUbuntuReporting`** ([ubuntu_report.go](../../internal/boot/ubuntu_report.go)) — injects `subiquity` installation stage reporting to `omb-boot`.
2. **`injectUbuntuUEFIBootFirst`** ([uefi_boot_order.go](../../internal/boot/uefi_boot_order.go)) — edits the YAML AST (`go.yaml.in/yaml/v3`) to move the `ubuntu` UEFI entry first in `BootOrder` via `efibootmgr`.
3. **`injectUbuntuInstallReport`** ([install_report_inject.go](../../internal/boot/install_report_inject.go)) — base64-encodes the Linux hardware inventory (including battery `serial_number` from `/sys/class/power_supply/*`) and software runner script (`python3`) plus a one-shot systemd unit (`ubuntuInstallReportUnit`) into `late-commands`.

### Unified Linux Pipeline (`/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/...`, [linux_preseed.go](../../internal/boot/linux_preseed.go))

1. **`RenderPreseed`** (Debian, Astra Linux) — injects local HTTP repository settings (`/assets/linux-repo/<id>/<sha>`) or an external mirror, adds `astra-license/license=true` for Astra Linux, and merges `d-i preseed/late_command` with `/boot/linux-postinstall.sh?token=<token>` (installs `omb-install-report.service` for `OMBReport` + `/software` and sends `POST /boot/linux-stage` `stage=done` to trigger `local_boot`).
2. **`RenderKickstart`** (Rocky, AlmaLinux, Fedora, CentOS Stream, RED OS) — injects `url --url=` and appends `%post` with `omb-install-report.service` and `POST /boot/linux-stage`.
3. **`RenderAlterator`** (ALT Linux) — normalizes `autoinstall.scm` for `propagator` / Alterator.

---

## 6. Related Documentation

- [Architecture, services, databases, and boot pipeline](architecture.md)
- [Dependencies and third-party components](dependencies.md)
- [Windows answer file editor (`internal/unattend`)](answer-editor.md) and [internal/unattend/UPSTREAM.md](../../internal/unattend/UPSTREAM.md)
- [Images, storages, and Windows drivers](images-installation.md)
- [Unified Linux PXE guide (Debian, Live Linux, RHEL, RED OS, Astra, ALT)](linux-pxe.md)
- [Outbound Device API contract (`omb.device.v1`)](device-api.md)
