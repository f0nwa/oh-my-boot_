# Dependencies and Third-Party Components

[Русская версия](../dependencies.md)

`oh my boot_` (OMB) runs without internet access. Services are compiled into static Go binaries (`CGO_ENABLED=0`), and the web UI loads its styles, scripts, and fonts from the OMB server.

To check what a specific release contains, look at its signed `repo-manifest.json`. It records the versions and SHA-256 digests of the bundled system `.deb` packages, boot asset digests, the Go and module versions from `go.mod`, and the upstream `unattend-generator` commit. [Building and verifying an offline release](offline-release.md)

## 1. Go and Go Modules

The source of truth is [`go.mod`](../../go.mod) and [`go.sum`](../../go.sum). The Go toolchain is not required on the target server.

- **Go version:** `1.27.2` (`CGO_ENABLED=0`, static builds).

### Direct modules

| Module | Version | Purpose |
| --- | --- | --- |
| `github.com/jackc/pgx/v5` | `v5.11.0` | PostgreSQL driver and connection pool (`omb_boot`, `omb_control`, `omb_images`) |
| `github.com/openwall/yescrypt-go` | `v1.0.0` | `yescrypt` password hashing (Ubuntu Autoinstall and SFTP file access) |
| `github.com/santhosh-tekuri/jsonschema/v6` | `v6.0.3` | JSON Schema validation (Ubuntu Autoinstall) |
| `go.yaml.in/yaml/v3` | `v3.0.5` | YAML parsing and generation (Ubuntu Autoinstall) |
| `golang.org/x/crypto` | `v0.58.0` | Cryptography (password hashes, built-in SFTP/SSH server, `md4` for Exchange EWS NTLMv2, etc.) |
| `golang.org/x/sys` | `v0.49.0` | Linux system calls |

### Indirect modules

- `github.com/jackc/pgpassfile v1.0.0`
- `github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761`
- `github.com/jackc/puddle/v2 v2.2.2`
- `golang.org/x/sync v0.24.0`
- `golang.org/x/text v0.43.0`

The web UI, LDAPv3 client (`internal/control/ldapclient`), OIDC/JWT client (`internal/control/oidcclient`), TOTP/QR generator (`internal/control/totp`), Exchange EWS / SMTP mail client (`internal/mailclient`), outbound `omb.device.v1` API connector (`internal/apiconnector`), and embedded Wiki Markdown engine (`internal/control/wiki`) are implemented in pure Go and vanilla HTML/CSS/JS with no external libraries.

## 2. Target OS and Ubuntu System Packages

Supported server platforms: **Ubuntu Server 24.04 LTS** and **Ubuntu Server 26.04 LTS** (`amd64`).

### Direct `.deb` package dependencies (`Depends`)

Declared in [`scripts/offline-deb.py`](../../scripts/offline-deb.py).

| Package | Purpose |
| --- | --- |
| `dnsmasq-base` | DHCP, proxy-DHCP, and TFTP (`omb-dnsmasq.service`) |
| `postgresql` | Three databases: `omb_boot`, `omb_control`, `omb_images` |
| `samba` | SMB shares `[ombwinpe]` (RO, including `os-drivers`), `[iso]`, `[os-drivers]`, `[software]`, custom `/etc/samba/omb-custom.d/*.conf`, and `smbstatus` for active session checks |
| `cifs-utils` | Mounting external SMB image storages |
| `nfs-common` | Mounting external NFS image storages (`mount.nfs`) |
| `wimtools` | `wimlib-imagex` for `boot.wim` / `install.wim` inspection and WinPE driver injection |
| `openssl` | Local admin TLS certificate generation and offline repository signature verification |
| `ca-certificates`, `curl` | TLS verification and HTTP(S) downloads |
| `python3` | Server helper scripts (Ubuntu source preparation, offline release packaging and checks) |

### Base OS runtime components

Used from the standard Ubuntu installation:

- `systemd` / `journald` — managing `omb-*` services, `CAP_NET_BIND_SERVICE` for port `443`, dynamic `.mount` units (`--data-dir`, `/mnt/omb-local/*`, `/mnt/omb-iso/profiles/os-drivers`), and reading DHCP/TFTP logs;
- `nftables` (`/usr/sbin/nft`) — isolated `ip omb_pxe_nat` table for built-in PXE subnet NAT;
- `chrony` or `systemd-timesyncd` — NTP and server time configuration from the control panel.

## 3. PXE and Secure Boot Assets

Bootloader binaries are not redistributed in the repository and are verified against pinned SHA-256 digests (see [`deploy/boot-assets/README.md`](../../deploy/boot-assets/README.md), [`docs/en/offline-installation.md`](offline-installation.md), and [`docs/en/secure-boot.md`](secure-boot.md)).

| Component | Version | File | SHA-256 | Purpose |
| --- | --- | --- | --- | --- |
| **iPXE** | `v2.0.0` | `ipxeboot.tar.gz` | `01a526d4cc791fc30362259c609d6c506cc64a7bdff51b9a5eb788354e17eee1` | `ipxe.efi`, `snponly.efi` (UEFI) and `undionly.kpxe` (BIOS) loaders |
| **iPXE shim** | `16.1` | `ipxe-shimx64.efi` | `5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf` | Dual-signed shim (Microsoft UEFI CA 2011 and 2023) |
| **wimboot** | `2.9.0` | `wimboot` | `5f067ccdc4d084d5bf77b6c853bd0f8402dfc2b4cd1b103d358993ae97fae8e3` | HTTP booting of Windows PE (`boot.wim`) from iPXE |

Optional external components outside the default path:

- **GRUB Secure Boot test path:** Debian `shim`, GRUB, kernel, and initrd (when using the alternative GRUB test path instead of iPXE).
- **Proxmox/KVM VM drivers:** `virtio-win` (tested with `0.1.271`, imported by an operator via the **Drivers** page — see [`docs/en/windows-winpe-pxe.md`](windows-winpe-pxe.md)).

## 4. Embedded Third-Party Sources and Resources

| Component | Version / Commit | License | Repository Path | Purpose |
| --- | --- | --- | --- | --- |
| **cschneegans/unattend-generator** | Commit `27237f82e9a8498d9c5bab7d398dc34b7682a1e8` | MIT | [`internal/unattend/`](../../internal/unattend/UPSTREAM.md), [`LICENSE-unattend-generator.txt`](../../internal/unattend/LICENSE-unattend-generator.txt) | Go port of the `autounattend.xml` generator and its `resource/` directory |
| **oui-data** (IEEE MA-L) | `2.1.45` | BSD-2-Clause | [`internal/oui/oui.tsv.gz`](../../internal/oui/oui.tsv.gz), [`LICENSE-oui-data`](../../internal/oui/LICENSE-oui-data) | NIC vendor lookup by MAC address prefix |
| **Geist / Geist Mono** | Variable WOFF2 | SIL OFL 1.1 | [`internal/control/templates/fonts/`](../../internal/control/templates/fonts) | Local web UI fonts (embedded in `omb-control`) |
| **CodeMirror 6** (`@codemirror/{view,state,commands,language,search,lang-xml,lang-json,legacy-modes}`, `@lezer/highlight`) | `view 6.36.4`, `state 6.5.2`, `commands 6.8.0`, `language 6.10.8`, `search 6.5.9`, `lang-xml 6.1.0`, `lang-json 6.0.1`, `legacy-modes 6.5.1`, `highlight 1.2.1` | MIT | [`internal/control/assets/codemirror.bundle.js`](../../internal/control/assets/codemirror.bundle.js), [`tools/code-editor-bundle/`](../../tools/code-editor-bundle) | Fullscreen code/script editor for Windows, Ubuntu, Linux (`/linux-answers/*`), and post-script (`/scripts`) editors (pre-bundled IIFE embedded in `omb-control`) |
| **Canonical Subiquity schema** | `26.04.1` (SHA-256 `beb72fef…`) | GPL-3.0 | [`autoinstall-schema-26.04.1.json`](../../testdata/autoinstall/autoinstall-schema-26.04.1.json), [`SUBIQUITY-LICENSE`](../../testdata/autoinstall/SUBIQUITY-LICENSE) | Reference Ubuntu Autoinstall JSON Schema for tests and validation scripts |

## 5. Build and Verification Tools Only

These tools are used only on developer machines or in CI and are **not required** on a production OMB server:

- **`.NET 8 SDK`** — regenerating `internal/unattend` golden fixtures via [`scripts/unattend-golden.sh`](../../scripts/unattend-golden.sh).
- **`Docker` and `dpkg-dev`** — building and verifying air-gapped `.deb` bundles and local APT repositories for Ubuntu 24.04 and 26.04.
- **`Node.js` and `esbuild 0.25.1`** — syntax checking client scripts (`node --check internal/control/*.js`), running browser UI scripts (`scripts/*.cjs`), and rebuilding the local CodeMirror 6 bundle ([`tools/code-editor-bundle/build.sh`](../../tools/code-editor-bundle/build.sh); not needed for `go build`).

## 6. Dependency Update Policy

Dependencies are not upgraded alongside feature work. Updating any external component (Go, Go modules, Ubuntu system packages, iPXE/shim/wimboot, or upstream `unattend-generator`) is handled as a dedicated task with compatibility testing across builds, database migrations, answer file generation, PXE/Secure Boot flows, and rebuilding the full offline kit.
