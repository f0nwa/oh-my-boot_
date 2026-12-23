# Self-contained offline OMB release for Ubuntu 24.04 and 26.04 amd64

[Русская версия и подробное руководство](../offline-release.md).

To install from a ready-to-use archive on fresh Ubuntu 24.04 or 26.04, follow the [step-by-step guide](installation.md#method-3-offline-installation-from-a-ready-to-use-archive).

A complete signed local APT repository (`apt-repo`) for a fresh installation contains `omb_<version>_amd64.deb`, the target Ubuntu release's system `.deb` dependencies, the `Packages.gz` index, `repo-manifest.json`, and an OpenSSL signature `repo-manifest.sig`. The `omb-update-*.tar.gz` archives from GitHub Releases assume the server already has its system dependencies installed.

For a signed release, the workflow builds separate `omb-install-<version>-ubuntu24.04-amd64.tar.gz` and `omb-install-<version>-ubuntu26.04-amd64.tar.gz` archives. It collects system packages from the corresponding Ubuntu repositories and checks in a container without network access that APT can obtain every required package from the finished repository. The archive includes `apt-repo`, the public key and the installer scripts.

Delta `tar.gz` archives and `from_commit` pinning are not used: any installed OMB version can be upgraded directly to any newer version, including multi-release jumps.

## Building and verifying `apt-repo`

Prepare the compiled binaries from a committed Git revision as described in [the offline installation guide](../offline-installation.md) and stage a payload directory containing:

- `bin/` — eleven amd64 ELF binaries (`omb`, `omb-agent`, `omb-agentctl`, `omb-boot`, `omb-control`, `omb-controlctl`, `omb-images`, `omb-imagesctl`, `omb-setup`, `omb-update`, `omb-winiso-prepare`);
- `deploy/systemd/` — eight systemd units (`omb-agent.service`, `omb-boot.service`, `omb-control.service`, `omb-dnsmasq.service`, `omb-images.service`, `omb-update.service`, `omb-update.socket`, `omb-winiso@.service`);
- `deploy/boot-assets/windows-profiles/` — WinPE profile templates (`omb-setup.cmd.in`, `winpeshl.ini`, and any additional templates);
- `assets/` — pinned boot assets (`ipxeboot.tar.gz`, `ipxe-shimx64.efi`, `wimboot`);
- `scripts/prepare-ubuntu-source.sh`, `scripts/fetch-ipxe.sh`, `scripts/offline-deploy.sh`, `scripts/offline-install-lib.sh`, `scripts/offline-deb.py`, `deploy/samba/smb.conf`;
- `deploy/sql/{boot.sql,images.sql,control.sql}` — initial bootstrap SQL schemas;
- `deploy/sql/migrations/{omb_boot,omb_images,omb_control}/NNNN_name.sql` — cumulative SQL migrations;
- `debs/` — local system `.deb` dependencies and `Packages.gz` with versions and SHA-256 digests.

On the release host, build and sign the repository using an OpenSSL private key. Distribute the public key to the target servers. The example uses Ubuntu 24.04. For Ubuntu 26.04, change `--target-ubuntu` and use system packages from 26.04.

```sh
python3 scripts/offline-deb.py build <payload-dir> <apt-repo> \
  --version 0.2.0 --channel stable --target-ubuntu 24.04 \
  --commit COMMIT_SHA \
  --license LICENSE --sign-key signing-private.pem \
  [--go-mod go.mod] [--unattend-upstream internal/unattend/UPSTREAM.md]
```

`offline-deb.py build` produces:

- `omb_<version>_amd64.deb` (binaries under `/usr/bin/`, units under `/usr/lib/systemd/system/`, helpers under `/usr/lib/omb/`, bootstrap SQL under `/usr/share/omb/bootstrap/`, cumulative migrations and `/usr/share/omb/migrations/manifest.json`, and `/usr/share/omb/release.json` containing `channel`, `commit`, `display_version`, `package`, `source_repo`, `version`; `source_repo` is the GitHub `OWNER/REPO` set by `offline-deb.py build --source-repo`, defaulting to `$OMB_SOURCE_REPO`, `$GITHUB_REPOSITORY` or `f0nwa/oh-my-boot_`; the web UI builds its GitHub links from it and `omb update` uses it as the releases repository);
- a combined `Packages.gz` index covering `omb` and all system dependencies;
- `repo-manifest.json` (format `2`) and its signature, `repo-manifest.sig`. The manifest records the target Ubuntu version (`24.04` or `26.04`) and `amd64` architecture, the package metadata, SHA-256 digests of `Packages.gz`, system `.deb` packages and boot assets, Go and module versions from `go.mod`, and the commit pinned in `internal/unattend/UPSTREAM.md`.

Verify the repository signature and every file checksum without modifying the host:

```sh
python3 scripts/offline-deb.py verify-repo <apt-repo> \
  --public-key trusted-release-public.pem [--print-package]
```

Passing `--print-package` outputs the TSV tuple (`FILENAME`, `SHA256`, `VERSION`, `COMMIT`, `CHANNEL`) consumed by `offline-deploy.sh`.

### Single-command release build (`scripts/build-release.sh`)

To cross-compile all 11 binaries, stage `payload/`, run `offline-deb.py build` + `verify-repo`, and optionally deploy to a stand in one command, use `scripts/build-release.sh`. Version and channel are inferred from the Git tag on `HEAD` (`vX.Y.Z` → `stable`, `vX.Y.Z-dev.N` → `dev`) or passed explicitly via `--version` / `--channel`:

```sh
# 1. On an Ubuntu VM or in CI (local dpkg-deb)
bash scripts/build-release.sh \
  --sysdebs-dir /path/to/sysdebs \
  --assets-dir /path/to/assets \
  --sign-key /path/to/signing-private.pem \
  --out ./apt-repo

# 2. From macOS: build on an Ubuntu stand and apply the update in one step
bash scripts/build-release.sh \
  --remote user@192.0.2.10 \
  --apply 192.0.2.10

# 3. From macOS: build on an Ubuntu host and fetch the signed apt-repo locally
bash scripts/build-release.sh \
  --remote user@192.0.2.10 \
  --sign-key /path/to/signing-private.pem \
  --out ./dist/apt-repo
```

## Update from the dashboard

Dashboard updates for an existing packaged OMB installation support Ubuntu 24.04 and 26.04 amd64. In the stable release assets, choose the archive for your OS, for example `omb-update-0.2.8-ubuntu24.04-amd64.tar.gz` for the Ubuntu 24.04 OVA. The signed manifest states the Ubuntu version, which the server checks before installation.

To build an archive, pass `--target-ubuntu 24.04`, `--sysdebs-dir /path/to/noble-debs`, `--sign-key /path/to/release-private.pem`, and `--update-archive ./omb-update-0.2.8-ubuntu24.04-amd64.tar.gz` to `scripts/build-release.sh`. For Ubuntu 26.04, use its package repository and replace the target in the arguments. GitHub Actions publishes both stable archives when the `OMB_RELEASE_SIGNING_KEY` secret is configured in the `omb-release` environment. The tag must point to a commit in its release channel branch. Use a local build or a separate trusted build host for releases signed with a persistent key. The `--remote` option transfers the key to that build host for the duration of the build. The archive can be up to 1 GiB compressed and 2 GiB unpacked.

If your installed release lacks dashboard update support for your Ubuntu version, first install a compatible release from a trusted package with `sudo omb update --deb ./omb_<version>_amd64.deb`. This command caches the installed package for rollback. Then install the trusted public key and enable the socket once:

```sh
sudo install -m 0644 trusted-release-public.pem /etc/omb/release-public.pem
printf '%s\n' 'OMB_UPDATE_MANAGEMENT_IP=192.0.2.10' | sudo tee /etc/omb/update.env
sudo systemctl daemon-reload
sudo systemctl enable --now omb-update.socket
```

Replace `192.0.2.10` with the IPv4 address of the OMB dashboard. Open **System → Overview** → **OMB release** card and click **Update…** — the dialog provides two tabs:

- **Online** *(when the server can reach GitHub Releases)*: click **Check for updates** (the server makes no background requests in air-gapped networks), then **Download and verify** — `omb-update` verifies `SHA256SUMS.sig` and `repo-manifest.sig` against `/etc/omb/release-public.pem` and enables **Install**.
- **From archive** *(air-gapped networks)*: select `omb-update-*.tar.gz` for your Ubuntu version, click **Upload and verify**, review the versions, and click **Install**.

During installation, the release card streams a **live output console** (`update.log`, polled via `/api/system/update/log`) with collapse/expand and copy buttons; full service logs are also available via `sudo journalctl -u omb-update.service`.

Dashboard updates upgrade the OMB package within the installed channel. The updater backs up data and verifies services and the published PXE menu. If installation fails, it attempts to restore the previous package and data. If the dashboard reports that recovery is required, use the command-line rollback below.

## Deployment, updates, and rollback (`offline-deploy.sh`)

Copy `scripts/offline-deploy.sh`, `scripts/offline-install-lib.sh`, and `scripts/offline-deb.py` together into the same directory on the target Ubuntu host alongside `<apt-repo>` and `<public-key>`:

```sh
# 1. Fresh installation on Ubuntu 24.04 or 26.04 amd64 (interactive omb-setup wizard)
sudo bash scripts/offline-deploy.sh install <apt-repo> <public-key>

#    Positional form without interactive network selection (prompts for initial admin password)
sudo bash scripts/offline-deploy.sh install <apt-repo> <public-key> <management-ip> [pxe-interface|none]

# 2. Upgrade (including multi-release jumps)
sudo bash scripts/offline-deploy.sh update [--allow-channel-switch] <apt-repo> <public-key> <management-ip>

# 3. Roll back an interrupted or most recent completed upgrade
sudo bash scripts/offline-deploy.sh rollback <management-ip>
```

### Fresh installation (`install`)

- Requires a clean machine with no existing `/etc/omb`, `/srv/omb/tftp`, `/var/lib/omb/deployment`, or `omb-control`.
- Verifies `<apt-repo>` and installs `omb` and its dependencies with APT in an isolated network namespace (`unshare --net`). APT can upgrade required system dependencies from the local repository and stops if installation would remove an existing package. The short form (`install <apt-repo> <public-key>`) starts the interactive `omb-setup --install-mode offline` wizard. The positional form uses the supplied IP and PXE settings.
- Extracts pinned boot assets, generates `/etc/omb/secrets.key` and `/var/lib/omb/control/control.{crt,key}`, and saves `/var/lib/omb/deployment/{current.deb,PACKAGE,PACKAGE_SHA256,CHANNEL,COMMIT}`.
- When a PXE interface and DHCP mode (`proxy` or `full`) are selected in `omb-setup`, `omb-dnsmasq` and Samba (`smbd` and `/etc/samba/smb.conf`) are configured and started automatically. If PXE setup is deferred (or the positional form is used), DHCP and Samba stay disabled until PXE settings are applied in the web panel (**System → Network**), where `omb-agent` automatically syncs `omb-dnsmasq` and `/etc/samba/smb.conf` (`none` uses the reserved `omb-pxe-off` placeholder). See the [installation guide](installation.md) for the full `omb-setup` walkthrough.

### Local `current.deb` cache and automatic scope calculation

On install and every completed update, the active `omb` package is cached at `/var/lib/omb/deployment/current.deb` alongside `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `COMMIT`, and `LAST`.

During `offline-deploy.sh update`:

- The script verifies `<apt-repo>`, checks `new_version > old_version` (`dpkg --compare-versions`), enforces channel matching unless `--allow-channel-switch` is set, and confirms that the installed `omb` package matches `/var/lib/omb/deployment/current.deb` (`dpkg --verify omb` and `omb.md5sums`).
- It diffs `current.deb` against the new `.deb` and compares `schema_migrations` across all three databases against `/usr/share/omb/migrations/manifest.json` to compute the exact service scope (`control` always included; `images`, `boot`, `agent`, `dnsmasq` when their files or databases change) and affected databases (`omb_boot`, `omb_images`, `omb_control`, or `none`). Unaffected services keep running.
- Site configuration in `/etc/omb/`, `/srv/omb/tftp/`, and provisioning inputs under `/usr/share/omb/{assets,samba,windows-profiles}/` are never overwritten (updates attempting to modify those provisioning inputs are rejected).

### Cumulative migrations and `schema_migrations`

SQL migrations live at `deploy/sql/migrations/<db>/NNNN_<name>.sql` (`omb_boot`, `omb_images`, `omb_control`) and follow strict append-only rules:

- Filenames must match `NNNN_name.sql` with unique 4-digit prefixes per database and no `BEGIN`, `COMMIT`, `ROLLBACK`, or `VACUUM` statements (the runner executes each migration in its own transaction and inserts `(id, sha256)` into `schema_migrations`).
- Every previously applied migration in `schema_migrations` must still exist in the new package with an identical SHA-256, and unapplied migrations cannot precede an already-applied `id`.

Because every package embeds the full cumulative migration set, an operator can jump across multiple releases in a single `offline-deploy.sh update` run; only missing migrations are applied in `omb_boot` -> `omb_images` -> `omb_control` order.

### Rollback guarantees

Before installing the new `.deb` or running migrations, `offline-deploy.sh update` checks disk space, captures the published `menu.ipxe`, writes `/var/lib/omb/deployment/PENDING`, stops only affected services, saves the prior `omb.deb` and configs to `/var/backups/omb/offline.<id>`, and runs `pg_dump -Fc` plus a verified `pg_restore` into `omb_restore_*` recovery databases.

On failure during `update`, or when running `sudo bash scripts/offline-deploy.sh rollback <management-ip>` (to recover from an interrupted `PENDING` update or revert the `LAST` completed update):

- APT restores the saved previous `.deb` (`--allow-downgrades --reinstall`).
- All affected databases are atomically swapped back to their verified `omb_restore_*` snapshots in a single PostgreSQL transaction, retaining the post-update databases as `omb_retained_*` with `ALLOW_CONNECTIONS false`.
- Services, health endpoints, `menu.ipxe`, `/var/lib/omb/deployment/current.deb`, and state markers are restored. (If `/etc/omb/secrets.key` or the published `menu.ipxe` changed after the backup, rollback refuses and requires coordinated manual restoration.)

## Release channels (`stable` and `dev`)

OMB maintains two parallel release channels tracked in `/var/lib/omb/deployment/CHANNEL` and `/usr/share/omb/release.json`:

- **`stable` (`main` branch):** Git tags `vX.Y.Z`, `.deb` versions `X.Y.Z` (for example `0.2.0`).
- **`dev` (`dev` branch):** Git tags `vX.Y.Z-dev.N`, `.deb` versions `X.Y.Z~dev.N` (where `~` ensures `0.2.0~dev.N < 0.2.0` in `dpkg`).

Use `sudo omb status` to inspect the installed version and channel on the server, and `sudo omb channel [stable|dev]` to view or switch the configured channel. By default, `offline-deploy.sh update` stays within the installed channel. Pass `--allow-channel-switch` to intentionally switch between `stable` and `dev`:

```sh
sudo bash scripts/offline-deploy.sh update --allow-channel-switch \
  <apt-repo> <public-key> <management-ip>
```

## Quick offline update from a standalone `.deb` (`omb update --deb`)

If the server is already installed, system dependencies have not changed, and you copied `omb_<version>_amd64.deb` and `SHA256SUMS` from a GitHub Release into a directory on the server, run a single command:

```sh
sudo omb update --deb ./omb_<version>_amd64.deb
```

The CLI automatically locates and verifies `SHA256SUMS` next to the package (or via `--checksums <path>`), backs up all three PostgreSQL databases and `/etc/omb` to `/var/backups/omb/local.<timestamp>`, installs the package, applies cumulative SQL migrations, runs `systemctl daemon-reload`, restarts services, updates `/var/lib/omb/deployment/`, and verifies HTTPS and `omb-boot` health. For full signed repository verification and automated `rollback`, use `offline-deploy.sh update` above.

## Clean uninstallation (`omb uninstall` and `apt purge`)

To cleanly remove OMB from a server (systemd services, 3 PostgreSQL databases and roles, system accounts, `/etc/omb`, `/var/lib/omb`, `/srv/omb`, restoring `/etc/samba/smb.conf` from `smb.conf.distribution`, and purging the package):

```sh
# Preview the uninstall plan without making changes
sudo omb uninstall --dry-run

# Interactive uninstall (prompts to type uninstall)
sudo omb uninstall
```

Any external `--data-dir`, local folders attached under `/storages`, and custom Samba configs in `/etc/samba/omb-custom.d/*.conf` are preserved (unmounted only, never deleted). Running `sudo apt purge omb` executes the same cleanup.
