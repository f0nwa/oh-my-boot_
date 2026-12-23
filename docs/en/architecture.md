# oh my boot_ (OMB) Architecture

[Русская версия](../architecture.md)

This document describes the `oh my boot_` services, PostgreSQL database separation, entity layers from physical storages to PXE clients, the end-to-end network boot pipeline, and the complete map of server paths, permissions, and ports.

## 1. Services, Sockets, and Access Boundaries

OMB runs on a single Ubuntu Server 24.04 / 26.04 (`amd64`) host as a set of isolated, least-privilege `systemd` services. External network ports are exposed only by services that directly serve administrators or booting machines; all internal inter-service communication uses local Unix domain sockets restricted by system groups.

```mermaid
flowchart LR
    Admin["Administrator\nHTTPS :443 (:8443) · SFTP :2022"]
    Client["PXE Client\nBIOS / UEFI Secure Boot"]

    subgraph Core ["OMB Services"]
        Control["omb-control\nWeb UI · SFTP :2022\n(/iso, /os-drivers)"]
        Boot["omb-boot\nHTTP :8080 · iPXE menu\nXML/YAML injection · OMBReport"]
        Images["omb-images\nISO catalog · WIM · local_dir"]
        Agent["omb-agent (root)\nNetwork · mounts · WinPE\nSamba · os-drivers · NTP"]
        Dnsmasq["omb-dnsmasq\nDHCP/Proxy :67/:4011 · TFTP :69"]
        WinISO["omb-winiso@id\nLoopback RO ISO"]
        Update["omb-update (socket)\nOffline .deb updater"]
    end

    subgraph Infra ["OS Infrastructure"]
        PG["PostgreSQL\nomb_control · omb_images · omb_boot"]
        Samba["Samba (smbd :445)\n[ombwinpe] RO · [iso] · [os-drivers]\nomb-custom.d/*.conf"]
        TFTP["/srv/omb/tftp\nautoexec.ipxe · loaders · WIMs"]
        Data["/var/lib/omb/\nunified data root\n(--data-dir / bind-mount)"]
    end

    Admin -->|"HTTPS :443"| Control
    Admin -.->|"SFTP :2022"| Control
    Admin -.->|"SMB [iso] / [os-drivers]"| Samba

    Control -->|"/run/omb-boot/control.sock"| Boot
    Control -->|"/run/omb-images/images.sock"| Images
    Control -->|"/run/omb/agent.sock"| Agent
    Control -->|"/run/omb-update/update.sock"| Update

    Control --> PG
    Images --> PG
    Boot --> PG

    Agent -->|config + SIGHUP| Dnsmasq
    Agent -->|unit control| WinISO
    Agent -->|artifacts| TFTP
    Agent -->|data & os-drivers| Data
    Agent -->|share config| Samba
    WinISO -->|"mount -o loop,ro"| Samba
    Boot -->|read files| TFTP

    Client -->|"DHCP/Proxy + TFTP"| Dnsmasq
    Client -->|"HTTP :8080"| Boot
    Client -->|"SMB [ombwinpe] RO"| Samba
```

### `systemd` Services and Units

| Unit `/usr/lib/systemd/system/` | Account | Privileges / Sandboxing | Responsibility |
| --- | --- | --- | --- |
| `omb-control.service` | `omb-control:omb-control` | `CAP_NET_BIND_SERVICE` (port `443`), `ProtectSystem=strict` | HTTPS admin dashboard, users/roles/2FA, AD/LDAP and Keycloak OIDC, menu drafts, boot entries, operations center, embedded Wiki, built-in SFTP server (`:2022`, virtual roots `/iso` and `/os-drivers`), plus background workers `MailNotifier` (Exchange EWS / SMTP) and `DeviceSyncWorker` (outbound `omb.device.v1` API). |
| `omb-boot.service` | `omb-boot:omb-control` | `ProtectSystem=strict` | Serves the published iPXE menu (`/boot/menu.ipxe`), boot assets (`/assets/...`), Ubuntu Autoinstall files (`/assets/ubuntu-autoinstall/...`), the unified Linux pipeline (`/assets/linux/...`, `/assets/linux-repo/...`, `/boot/linux/...`, `/boot/linux-postinstall.sh`, `/boot/linux-stage`), and `Memtest86+` (`/assets/memtest/...`), dynamic `<DriverPaths>` (`offlineServicing`), UEFI boot-order and `OMBReport` injection, `/boot/hello` (including SMBIOS `version`), `/boot/choice`, `/boot/gate`, `/boot/ir`, runtime maintenance mode, and boot event journal. |
| `omb-images.service` | `omb-images:omb-images` | `ProtectSystem=strict` | Indexes local storage, connected local folders (`local_dir`), SMB and NFS storages; inspects ISOs (`wimlib-imagex`); streams uploads (up to 32 GiB), ISO migrations, and background SHA-256 indexing. |
| `omb-agent.service` | `root:omb-control` | `CAP_SETUID`, `ProtectSystem=strict` + `ReadWritePaths` allowlist | The single privileged runtime service: writes `/etc/omb/dnsmasq.conf` and `autoexec.ipxe`, MAC/OUI driver rules, mounts SMB/NFS/local folders (`/mnt/omb-local/*`), controls `omb-winiso@`, builds WinPE `boot.wim`, manages `/var/lib/omb/os-drivers` and its RO bind-mount, renders `/etc/samba/smb.conf` (including `/etc/samba/omb-custom.d/*.conf`), switches HTTPS port with auto-rollback, NAT (`nftables` `ip omb_pxe_nat`), and NTP. |
| `omb-dnsmasq.service` | `dnsmasq` | Dedicated `/etc/omb/dnsmasq.conf` | Full DHCP or Proxy DHCP (UDP `67`/`4011`) and TFTP delivery of initial bootloaders and `autoexec.ipxe` (UDP `69`). |
| `omb-winiso@.service` | `root` (oneshot) | Triggered by agent | Loopback-mounts a Windows/Strelec ISO read-only at `/mnt/omb-iso/profiles/<id>` (`mount -o loop,ro`) for Samba `[ombwinpe]`. |
| `omb-update.service` + `omb-update.socket` | `root` | Socket-activated (`/run/omb-update/update.sock`) | Accepts signed offline updates from the web UI and applies them via `offline-deploy.sh` with automatic rollback. |

In addition, `omb-agent` and `omb-setup`/`omb relocate-data` manage dynamic `.mount` units under `/etc/systemd/system/`:
- `mnt-omb\x2diso-profiles-os\x2ddrivers.mount` — persistent read-only bind-mount `/var/lib/omb/os-drivers` → `/mnt/omb-iso/profiles/os-drivers` (exposing OS drivers to WinPE as `Y:\os-drivers\<slug>` without extra credentials);
- up to 5 bind-mount units when relocating heavy data (`--data-dir` / `omb relocate-data`: `iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) plus `10-omb-data-mounts.conf` drop-ins with `RequiresMountsFor=`;
- bind-mount units for connected host local directories at `/mnt/omb-local/<key>`.

The host also runs system `postgresql` and `smbd`. Stopping `omb-control` does not interrupt network booting.

### Three Isolated PostgreSQL Databases

All services connect locally via Unix socket peer authentication with no passwords in `.env` files:

- **`omb_control`** (role `omb-control`) — accounts, sessions, password policy, TOTP 2FA and trusted browsers, AD/LDAP and Keycloak integrations, mail connector (`mail_connector_config`, `mail_deliveries`), device API connector (`device_api_config`, `device_api_outbox`), audit log, `system_events`, network config history (`network_config_revisions`), `machines` (`machine_macs`, `mac_overrides`, `machine_hardware_changes`, attention policy, SMBIOS `version`, cached hardware) and MAC-prefix rules (`mac_prefix_rules` with `shared_adapter`, `mac_prefix_rule_prefixes`), `installations` and `installation_revisions`, menu draft and versions, Windows/Ubuntu profiles, `Memtest86+` sources and options (`memtest_sources`, `memtest_installation_options`), unified Linux pipeline (`linux_sources`, `linux_answers`, `linux_installation_options`), standalone WIMs (`windows_boot_images`, `windows_install_images`, `windows_custom_winpe_boot_profiles`), answer files and script revisions (`script_revisions`), post-scripts library (`post_scripts`, `post_script_sync_batches`), software repository and bundles (`software_packages`, `software_bundles`, `software_bundle_packages`, `installation_software_items`), WinPE driver packages and configs, OS driver packs (`os_driver_packs`), Secure Boot certificates (`secure_boot_certs`), `maintenance_locks`, ISO migrations, and file server settings.
- **`omb_images`** (role `omb-images`) — connected storages (`storages`: `local`, `local_dir`, `smb`, `nfs`), discovered image catalog (`images`), and background task schedules (`catalog_settings`).
- **`omb_boot`** (role `omb-boot`) — HTTP request and boot event journal (`boot_events` keyed by hardware `machine_key`), local-disk boot marks (`machine_local_boot`), single-use report tokens (`install_report_tokens`), structured first-boot installation reports for Windows, Ubuntu, and Linux (`install_reports`: hardware inventory including battery `S/N`, problem PnP devices, OEM drivers, DISM log, software results, `setuperr.log` tail), plus cumulative usage counters for OS driver packs (`os_driver_pack_stats`) and answer scripts (`answer_script_stats`).

Secrets (AD/LDAP credentials, OIDC secrets, TOTP keys, Secure Boot certificate private keys, Exchange EWS/SMTP passwords, and `omb.device.v1` tokens/HMAC secrets) are stored encrypted in `omb_control` (`SecretBox`, AES-256-GCM) using `/etc/omb/secrets.key`.

### Background Operations

`omb-control` queues long-running operations (menu publication, network apply, storage connections, driver imports, batch deletions) in named FIFO lanes. Tasks complete independently of the originating browser tab. `GET /api/operations` returns a unified snapshot of queues, image inspections, uploads, migrations, scans, SHA-256 indexing, and OMB updates. Operation history is kept in memory (30 minutes for completed tasks).

---

## 2. Entity Layers and Relationships

OMB separates entities into six layers, allowing answer files to be reused across ISOs, WinPE `boot.wim` builds to be deduplicated by SHA-256, OS drivers to be matched by SMBIOS model without rebuilding WinPE, ISOs to be migrated across local/SMB/NFS storages without breaking boot entries, and maintenance mode to be toggled without republishing the menu.

```mermaid
flowchart TD
    subgraph L1 ["1. Clients & Network Rules"]
        Client["PC / VM (MAC, SMBIOS, BIOS / UEFI)"]
        Rules["Machines & OUI Rules\n(iPXE vs SNP, DHCP ignore, local_boot)"]
        Client -->|DHCP / Proxy DHCP| Rules
    end

    subgraph L2 ["2. Boot Menu & Installations"]
        Menu["Published Menu\n(/var/lib/omb/boot/menu.ipxe)"]
        Maint["Maintenance Mode\n(maintenance_locks → HTTP 503 / pause)"]
        Inst["Boot Entry (Installation)\n— deployment recipe"]
        Rules -->|"TFTP autoexec.ipxe → HTTP /boot/menu.ipxe"| Menu
        Maint -.->|dynamic filter| Menu
        Menu -->|item selected| Inst
    end

    subgraph L3 ["3. Installation Scripts, Software, WinPE & OS Drivers"]
        Answers["Installation Scripts\n(autounattend.xml · Ubuntu user-data\nLinux Preseed / Kickstart / Alterator)"]
        Software["Software Packages & Bundles\n(/var/lib/omb/software · software_bundles)"]
        WinPE["WinPE Driver Configs\n(boot.wim + INF + omb-setup.cmd)"]
        OSDrv["OS Drivers by Model\n(/var/lib/omb/os-drivers → offlineServicing)"]
        Inst -.->|optional| Answers
        Inst -.->|"Windows / Ubuntu / Linux"| Software
        Inst -.->|Windows / Strelec| WinPE
        Inst -.->|"Windows (off / auto / manual)"| OSDrv
    end

    subgraph L4 ["4. OS Profiles & Images"]
        WinISO["Windows ISO or WIM Assembly\n(boot.wim + install.wim/.esd)"]
        UbuSrc["Ubuntu Source\n(vmlinuz / initrd / ISO)"]
        LinuxSrc["Linux ISO Source\n(Debian · Live · RHEL · RED OS/Astra/ALT)"]
        MemtestSrc["Memtest86+ Source\n(hybrid BIOS/UEFI binary)"]
        CustomPE["Service Image / Custom WinPE\n(Strelec or boot.wim as-is)"]
        Inst ===> WinISO
        Inst ===> UbuSrc
        Inst ===> LinuxSrc
        Inst ===> MemtestSrc
        Inst ===> CustomPE
    end

    subgraph L5 ["5. Runtime Client Delivery"]
        SambaRO["Samba [ombwinpe] (RO)\n/mnt/omb-iso/profiles/&lt;id&gt;\n/mnt/omb-iso/profiles/os-drivers"]
        LinuxLoop["RO Linux loop-mount\n/mnt/omb-linux/&lt;id&gt;"]
        BootHTTP["omb-boot HTTP :8080\n/assets/ · /assets/ubuntu-autoinstall/\n/boot/linux/... · /boot/ir"]
        WinISO -->|"omb-winiso@id"| SambaRO
        OSDrv -->|"bind,ro"| SambaRO
        LinuxSrc -->|"mount -o loop,ro"| LinuxLoop
        LinuxLoop -->|"HTTP /assets/linux-repo/"| BootHTTP
        UbuSrc -->|"omb-agent"| BootHTTP
        MemtestSrc -->|"omb-agent"| BootHTTP
        Software -->|"HTTP /boot/software/"| BootHTTP
        WinPE -->|"cache /srv/omb/tftp"| BootHTTP
    end

    subgraph L6 ["6. Physical Storages"]
        Local["Local Disk\n/var/lib/omb/images/iso"]
        LocalDir["Local Folders\n/mnt/omb-local/&lt;key&gt;"]
        SMB["SMB Storage\n/mnt/omb-smb"]
        NFS["NFS Storage (v4.1 / v3)\n/mnt/omb-nfs"]
        WinISO --- SMB
        UbuSrc --- NFS
        CustomPE --- Local
        WinISO -.-> LocalDir
    end

    Client -.->|"WinPE: Y: (ombwinpe)"| SambaRO
    Client -.->|"iPXE / cloud-init / OMBReport"| BootHTTP
```

---

## 3. End-to-End Network Boot Pipeline

### Windows (BIOS and UEFI Secure Boot)

1. The client sends `DHCP DISCOVER`; `omb-dnsmasq` replies with an IP (or PXE options in Proxy DHCP) and the initial bootloader:
   - **UEFI (Secure Boot):** `ipxe-shim.efi` or `snponly-shim.efi` (dual-signed Microsoft UEFI CA 2011 + 2023 from iPXE shim 16.1) → signed `ipxe.efi` or `snponly.efi` → `ipxeboot/x86_64-sb/autoexec.ipxe` (uses firmware network first with `autoboot` fallback, avoiding Dell SupportAssist recovery on warm reboots).
   - **Legacy BIOS:** `ipxeboot/x86_64/undionly.kpxe`.
2. iPXE posts `/boot/hello` (MAC, manufacturer, `product`, SMBIOS `version`, serial, UUID) and fetches `/boot/gate` / `/boot/menu.ipxe`.
3. When a menu entry is chosen, `omb-boot` logs `/boot/choice` and sets `machine_local_boot` if post-install disk boot is enabled.
4. iPXE downloads `wimboot`, `BCD`, `boot.sdi`, `boot.wim`, `omb-setup.cmd`, and the answer file over HTTP when the boot entry provides one. `omb-boot` adds the selected OS driver paths to `offlineServicing`. For automatic partitioning with `pe.cmd`, it also adds a call to `X:\omb-drv.cmd` to run DISM after applying the image. OMB can add the UEFI boot-order command and the `OMBReport` task to a custom answer file. [Windows driver installation](images-installation.md#how-windows-drivers-are-installed).
5. In WinPE, `omb-setup.cmd` maps the read-only `\\<OMB-IP>\ombwinpe` share as `Y:` and runs `setup.exe`. If the `OMBReport` task is configured, after Windows reboots it sends a JSON report (problem PnP devices, OEM drivers, and the `setuperr.log` tail) to `POST /boot/ir?t=<token>`, then deletes the temporary script and itself.

### Custom WinPE (As-Is)

For standalone `boot.wim` files and WinPE ISOs (without `install.wim`/`.esd`), `omb-boot` serves a clean `wimboot` + `boot.wim` sequence without replacing `winpeshl.ini` or running `omb-setup.cmd`.

### Ubuntu Desktop and Strelec

- **Ubuntu:** iPXE downloads `vmlinuz` and `initrd` from `/assets/ubuntu/<id>/<sha>/...` and passes the ISO HTTP URL plus `autoinstall ds=nocloud-net;s=http://<OMB-IP>:8080/assets/ubuntu-autoinstall/.../mac/<12hex>/` with a one-shot systemd first-boot report.
- **Strelec:** native `wimboot` + prepared WinPE image mounting the read-only `[ombwinpe]` share.

### Unified Linux Pipeline (`linux_iso`)

Supports four Linux families without duplicating squashfs or repository files: `omb-agent` extracts the kernel and initrd once into `/srv/omb/tftp/linux-sources/`, signs `bootx64.efi` into `/srv/omb/tftp/linux-shim/` when an active OMB Secure Boot certificate is configured, and read-only loop-mounts the repository ISO at `/mnt/omb-linux/<id>` for HTTP delivery (`/assets/linux-repo/<id>/<sha>/...`).
- **Debian 12/13:** network kernel/initrd (`mini.iso`) + local HTTP repository (`DVD-1.iso`/`netinst.iso`) or external mirror; `omb-boot` dynamically renders `preseed.cfg` at `/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/preseed.cfg` and merges `late_command` calling `/boot/linux-postinstall.sh` (`OMBReport` + `/software` + `POST /boot/linux-stage` → `local_boot`).
- **Service Live Linux (SystemRescue, Clonezilla, GParted, Debian Live):** boots kernel/initrd from `/assets/linux/...` and streams squashfs over HTTP (`archiso_http_srv=` / `fetch=`), with `IsService = true` and distro-aware quick kernel flags.
- **RHEL family (Rocky, AlmaLinux, Fedora, CentOS Stream):** single ISO with HTTP `inst.repo` or external mirror; dynamically renders `ks.cfg` with a `%post` block (`OMBReport` + `/software` + `POST /boot/linux-stage`).
- **Russian distributions:** **RED OS** (Anaconda + Kickstart), **Astra Linux 1.7/1.8** (single ISO + Preseed + `OMBReport`/`/software`), **ALT Linux** (`propagator` over HTTP + Alterator `autoinstall.scm`). See the [Unified Linux PXE guide](linux-pxe.md).

### `Memtest86+` Memory Diagnostics

`omb-agent` extracts the hybrid x64 binary once from an official ISO (`mt86plus_*_x86_64.iso` or `mt86plus_*_x86_64.grub.iso`) into `/srv/omb/tftp/memtest/` (no persistent ISO mount required). On menu publish, `memtest64.efi` is automatically signed with the active OMB UEFI CA certificate; `omb-boot` serves the binary at `/assets/memtest/...` with optional `cmdline` parameters.

---

## 4. Installation Layout, Directories, Owners, and Permissions

### `.deb` Package Files (`omb`)

| Path | Purpose |
| --- | --- |
| `/usr/bin/omb`, `omb-setup` | Main CLI (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`) and initial setup wizard. |
| `/usr/bin/omb-{control,boot,images,agent,update}` | Static Go service binaries. |
| `/usr/bin/omb-{controlctl,agentctl,imagesctl,winiso-prepare}` | Administration and profile preparation utilities. |
| `/usr/lib/systemd/system/omb-*.service`, `omb-update.socket` | `systemd` units. |
| `/usr/lib/omb/` | Deployment, migration, and update helper scripts. |
| `/usr/share/omb/` | `windows-profiles/` templates, SQL schemas/migrations, `release.json` metadata. |

### Configuration, Data, Sockets, and Mount Points

| Path | Owner & Mode | Writer | Purpose |
| --- | --- | --- | --- |
| `/etc/omb/` | `root:omb-control` `0750` | `omb-setup`, `omb-agent` | `boot.env`, `control.env`, `images.env`, `dnsmasq.conf`, `data-root.json`, `omb-iso-password`, `samba-usermap.conf`, `smb/`, `nfs/`, `winiso/`, `windows-profiles/omb-setup.cmd.in`. |
| `/etc/omb/secrets.key` | `omb-control:omb-control` `0600` | `omb-setup` | 32-byte AES-256-GCM key encrypting secrets in `omb_control`. |
| `/etc/samba/omb-custom.d/` | `root:root` `0755` | Administrator | Custom Samba share snippets (`*.conf`), preserved across updates, applied via `sudo omb samba-reload`. |
| `/var/lib/omb/` | `root:root` `0755` | `omb` package | Unified traversable root for all OMB state directories. |
| `/var/lib/omb/agent/` | `root:omb-control` `0750` | `omb-agent` | Network state (`network.json`), WinPE driver packages (`drivers/`), Secure Boot certificates (`secure-boot/`). |
| `/var/lib/omb/boot/` | `omb-boot:omb-control` `0750` | `omb-boot` | Published `menu.ipxe`, `access.json`, `maintenance.json`, `after-install.json`, `os-drivers-policy.json`, `software-policy.json`, Linux configs `linux-installations.json`, and `journal.json`. |
| `/var/lib/omb/control/` | `omb-control:omb-control` `0700` | Admin / `omb-setup` | Web UI TLS certificate and private key (`control.crt`, `control.key` `0600`). |
| `/var/lib/omb/deployment/` | `root:root` `0755` | `offline-deploy.sh` | Installed release metadata (`COMMIT`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `current.deb`). |
| `/var/lib/omb/dhcp/` | `root:omb-control` `0755` | `omb-agent`, `omb-dnsmasq` | `hosts` file (MAC/OUI UEFI drivers, `<mac>,ignore`) and DHCP leases. |
| `/var/lib/omb/images/iso/` | `root:omb-images` `2770` | `omb-images`, `omb-control` (SFTP), `smbd` | Local ISO storage and root of local SMB `[iso]` / SFTP `/iso`. |
| `/var/lib/omb/os-drivers/` | `root:omb-images` `2775` | `omb-agent`, `omb-control` (SFTP), `smbd` | Windows OS driver packs (`_common`, `<slug>`), root of SMB `[os-drivers]` and SFTP `/os-drivers`. |
| `/var/lib/omb/software/` | `root:omb-images` `2775` | `omb-agent`, `omb-control`, `smbd` | Post-install software & files repository (`<slug>/`), root of SMB `[software]`. |
| `/var/lib/omb/ubuntu-registry/` | `root:root` `0755` | `omb-agent` | Verified Ubuntu source registry. |
| `/var/lib/omb/update/` | `root:root` `0700` | `omb-update` | Staging directory for web-triggered offline updates. |
| `/var/lib/omb/windows-driver-configs/` | `root:omb-control` `0750` | `omb-agent` | Prepared `omb-setup.cmd` scripts and WinPE config manifests. |
| `/srv/omb/tftp/` | `root:root` `0755` | `omb-agent`, `omb-boot` | `ipxeboot/` (incl. `autoexec.ipxe`), `windows/wimboot`, profiles, WIM cache (`windows-driver-wims/`), `windows-answers/`, `ubuntu-sources/`, `ubuntu-autoinstall/`, `linux-sources/`, `linux-shim/`, `memtest/`. |
| `/mnt/omb-linux/<id>` | `root:root` (loop, `ro`) | `omb-agent` | Read-only loopback mounts of Linux ISOs for HTTP repository and squashfs delivery (`/assets/linux-repo/`). |
| `/mnt/omb-iso/profiles/<id>` | `root:root` (loop, `ro`) | `omb-winiso@` | Read-only loopback mounts of Windows and Strelec ISOs for Samba `[ombwinpe]`. |
| `/mnt/omb-iso/profiles/os-drivers` | `root:omb-images` (bind, `ro`) | `systemd` `.mount` | Read-only bind projection of `/var/lib/omb/os-drivers` inside `[ombwinpe]` (`Y:\os-drivers\...`). |
| `/mnt/omb-smb/`, `/mnt/omb-nfs/` | `root:omb-images` | `omb-agent` | Remote SMB/NFS storage mounts (`*-upload/` for write access). |
| `/mnt/omb-local/<key>` | `root:omb-images` (bind) | `omb-agent` | Connected local host folders (`local_dir`). |
| `/run/omb/agent.sock` | `root:omb-control` `0660` | `omb-agent` | Unix socket for network, mounts, WinPE, Samba, and web-port management. |
| `/run/omb-boot/control.sock` | `omb-boot:omb-control` `0660` | `omb-boot` | Unix socket for menu publishing, policies, boot journal, `local_boot`, and `OMBReport`. |
| `/run/omb-images/images.sock` | `omb-images:omb-control` `0660` | `omb-images` | Unix socket for storage catalog, scanning, uploads, and ISO migration. |
| `/run/omb-update/update.sock` | `root:omb-control` `0660` | `omb-update.socket` | Unix socket for web-triggered offline updates. |
| `/var/backups/omb/` | `root:root` `0700` | `offline-deploy.sh` | Pre-update backups (3 DB dumps, configs, previous `.deb`). |

### Network Ports

| Port | Service | Network | Purpose |
| --- | --- | --- | --- |
| TCP `443` (or `8443` / `1024–65535`) | `omb-control` | Management | Admin web UI (HTTPS). Defaults to `443`; configurable in `/system` or `/etc/omb/control.env`. |
| TCP `2022` (configurable) | `omb-control` | Management | Built-in SFTPv3 server (`/iso` and `/os-drivers`, when enabled). |
| TCP `8080` | `omb-boot` | PXE subnet | iPXE menu, WIMs, Ubuntu ISOs, Autoinstall, and `OMBReport` intake. |
| UDP `67` / `4011` / `69` | `omb-dnsmasq` | PXE subnet | Full DHCP (`67`), Proxy DHCP (`4011`), TFTP (`69`). |
| TCP `445` | `smbd` | PXE + Management | `[ombwinpe]` (RO, PXE subnet only), `[iso]`, `[os-drivers]`, and `[software]` (management), custom `omb-custom.d/*.conf`. |

**Outbound connections from `omb-control`:** external SMB/NFS storages, Active Directory / LDAP (`389`/`636`), Keycloak OIDC (`443`), Mail Connector (Exchange EWS HTTPS `443` or SMTP `587` / `465` / `25`), and Device API Connector `omb.device.v1` (HTTP/HTTPS to the configured endpoint).

---

## Related Guides

- [Codebase guide](codebase.md)
- [Outbound Device API Connector (`omb.device.v1`)](device-api.md)
- [Unified Linux pipeline (`linux_iso`)](linux-pxe.md)
- [Control and admin interface](control-installation.md)
- [Images, ISO catalog and Windows profiles](images-installation.md)
- [Dependencies and third-party components](dependencies.md)
- [Secure Boot chain](secure-boot.md)
- [Portable offline release, updates, and uninstall](offline-release.md)
