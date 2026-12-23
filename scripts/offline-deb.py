#!/usr/bin/env python3
"""Build or verify a signed self-contained Ubuntu APT repository for OMB."""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile


REPO_ROOT = Path(__file__).resolve().parent.parent
UBUNTU_HELPER = "/usr/lib/omb/omb-prepare-ubuntu-source"
DEPENDENCIES = (
    "ca-certificates, cifs-utils, curl, dnsmasq-base, nfs-common, "
    "openssl, postgresql, python3, samba, wimtools"
)
TARGETS = {
    version: {"os": "ubuntu", "version_id": version, "architecture": "amd64"}
    for version in ("24.04", "26.04")
}
CHANNELS = ("stable", "dev")
REPO_MANIFEST = "repo-manifest.json"
REPO_SIGNATURE = "repo-manifest.sig"

BINARIES = (
    "omb",
    "omb-agent",
    "omb-agentctl",
    "omb-boot",
    "omb-control",
    "omb-controlctl",
    "omb-images",
    "omb-imagesctl",
    "omb-setup",
    "omb-update",
    "omb-winiso-prepare",
)
UNITS = (
    "omb-agent.service",
    "omb-boot.service",
    "omb-control.service",
    "omb-dnsmasq.service",
    "omb-images.service",
    "omb-update.service",
    "omb-update.socket",
    "omb-winiso@.service",
)
HELPERS = (
    ("scripts/prepare-ubuntu-source.sh", UBUNTU_HELPER.lstrip("/")),
    ("scripts/fetch-ipxe.sh", "usr/lib/omb/fetch-ipxe"),
    ("scripts/offline-deploy.sh", "usr/lib/omb/offline-update/offline-deploy.sh"),
    ("scripts/offline-install-lib.sh", "usr/lib/omb/offline-update/offline-install-lib.sh"),
    ("scripts/offline-deb.py", "usr/lib/omb/offline-update/offline-deb.py"),
)
BOOT_ASSETS = ("ipxeboot.tar.gz", "ipxe-shimx64.efi", "wimboot")
WINDOWS_PROFILES = ("omb-setup.cmd.in", "winpeshl.ini")
BOOTSTRAP_SQL = ("boot.sql", "images.sql", "control.sql")
DB_ORDER = ("omb_boot", "omb_images", "omb_control")

MIGRATION_FILENAME_RE = re.compile(r"^[0-9]{4}_[a-z0-9_]+\.sql$")
SQL_STRIP_RE = re.compile(
    r"--[^\n]*"
    r"|/\*.*?\*/"
    r"|\$([A-Za-z_][A-Za-z0-9_]*|)\$.*?\$\1\$"
    r"|'(?:''|[^'])*'"
    r'|"(?:""|[^"])*"',
    re.DOTALL,
)
FORBIDDEN_SQL_RE = re.compile(r"\b(BEGIN|COMMIT|ROLLBACK|VACUUM)\b", re.IGNORECASE)


def file_digest(path: Path, algorithm: str) -> str:
    digest = hashlib.new(algorithm)
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def commit_id(value: str) -> str:
    if not isinstance(value, str) or not re.fullmatch(r"[0-9a-f]{40}", value):
        raise ValueError("expected a full lowercase 40-hex Git commit")
    return value


DEFAULT_SOURCE_REPO = "f0nwa/oh-my-boot_"
SOURCE_REPO_RE = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$")


def source_repo(value: str | None) -> str:
    """Return the GitHub owner/repo recorded in release.json (used for update links)."""
    repo = (value or "").strip()
    if not repo:
        repo = (os.environ.get("OMB_SOURCE_REPO") or os.environ.get("GITHUB_REPOSITORY") or DEFAULT_SOURCE_REPO).strip()
    if not SOURCE_REPO_RE.fullmatch(repo) or repo.endswith((".", "/")) or ".." in repo:
        raise ValueError(f"expected GitHub OWNER/REPO, got {repo!r}")
    return repo


def display_version(version: str) -> str:
    text = version.split(":", 1)[1] if ":" in version else version
    text = text.replace("~", "-")
    if text and not text.startswith("v"):
        text = "v" + text
    return text


def resolve_channel(version: str, channel: str) -> str:
    if channel not in CHANNELS:
        raise ValueError(f"unsupported release channel: {channel}")
    if channel == "dev" and "~dev" not in version:
        raise ValueError("dev channel package version must include ~dev (e.g. 0.2.0~dev.1)")
    if channel == "stable" and "~dev" in version:
        raise ValueError("stable channel package version must not include ~dev")
    return channel


def require_regular_file(path: Path, label: str) -> Path:
    if not path.is_file() or path.is_symlink():
        raise ValueError(f"missing required regular file: {label}")
    return path


def require_release_public_key(path: Path) -> Path:
    key_path = require_regular_file(path, "release public key")
    pem_text = key_path.read_text(encoding="utf-8")
    if "-----BEGIN PUBLIC KEY-----" not in pem_text or "-----END PUBLIC KEY-----" not in pem_text:
        raise ValueError(f"release public key must be a PEM public key: {path}")
    if "PRIVATE KEY" in pem_text:
        raise ValueError(f"refusing to embed private key: {path}")
    return key_path


def require_amd64_elf(binary: Path) -> None:
    with binary.open("rb") as stream:
        header = stream.read(20)
    is_elf64_little_endian = header[:6] == b"\x7fELF\x02\x01"
    machine = int.from_bytes(header[18:20], "little")
    if not is_elf64_little_endian or machine != 62:
        raise ValueError(f"expected an amd64 ELF binary: {binary.name}")


def require_pe_binary(binary: Path) -> None:
    with binary.open("rb") as stream:
        header = stream.read(2)
    if header != b"MZ":
        raise ValueError(f"expected a Windows PE binary: {binary.name}")


def package_unit(name: str, content: str) -> str:
    lines = []
    for line in content.splitlines(keepends=True):
        if line.startswith("ExecStart=/usr/local/bin/"):
            line = line.replace("ExecStart=/usr/local/bin/", "ExecStart=/usr/bin/", 1)
            if name == "omb-agent.service":
                line = f"{line.rstrip()} -ubuntu-source-script {UBUNTU_HELPER}\n"
        lines.append(line)
    return "".join(lines)


def stage_file(source: Path, package: Path, destination: str, mode: int = 0o644) -> None:
    path = package / destination
    path.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, path)
    path.chmod(mode)


def validate_migration_sql(sql_text: str, name: str) -> None:
    stripped = SQL_STRIP_RE.sub(" ", sql_text)
    match = FORBIDDEN_SQL_RE.search(stripped)
    if match:
        raise ValueError(
            f"migration {name} contains forbidden statement: {match.group(1).upper()}"
        )


def collect_migrations(payload: Path) -> list[dict]:
    migrations_root = payload / "deploy/sql/migrations"
    if migrations_root.is_symlink():
        raise ValueError("migrations directory must not be a symlink")
    if not migrations_root.exists():
        return []
    if not migrations_root.is_dir():
        raise ValueError("deploy/sql/migrations must be a directory")

    allowed_root = set(DB_ORDER) | {".gitkeep"}
    for entry in sorted(migrations_root.iterdir(), key=lambda p: p.name):
        if entry.name not in allowed_root:
            raise ValueError(f"unexpected entry in deploy/sql/migrations: {entry.name}")

    result: list[dict] = []
    for db in DB_ORDER:
        db_dir = migrations_root / db
        if not db_dir.exists():
            continue
        if db_dir.is_symlink() or not db_dir.is_dir():
            raise ValueError(f"migration database path must be a directory: {db}")
        seen_numbers: set[str] = set()
        for entry in sorted(db_dir.iterdir(), key=lambda p: p.name):
            if entry.name == ".gitkeep" and entry.is_file() and not entry.is_symlink():
                continue
            if entry.is_symlink() or not entry.is_file():
                raise ValueError(f"invalid migration entry: {db}/{entry.name}")
            if not MIGRATION_FILENAME_RE.match(entry.name):
                raise ValueError(f"invalid migration filename: {db}/{entry.name}")
            number = entry.name[:4]
            if number in seen_numbers:
                raise ValueError(f"duplicate migration number {number} in {db}")
            seen_numbers.add(number)
            sql_text = entry.read_text(encoding="utf-8")
            validate_migration_sql(sql_text, f"{db}/{entry.name}")
            result.append({
                "database": db,
                "id": entry.stem,
                "path": f"{db}/{entry.name}",
                "sha256": file_digest(entry, "sha256"),
            })
    return result


def parse_packages_index(index_bytes: bytes) -> tuple[list[dict], str]:
    text = gzip.decompress(index_bytes).decode("utf-8").strip()
    entries: list[dict] = []
    if not text:
        return entries, text
    for paragraph in text.split("\n\n"):
        fields = dict(
            line.split(": ", 1)
            for line in paragraph.splitlines()
            if ": " in line and not line.startswith(" ")
        )
        filename = fields["Filename"]
        if filename.startswith("./"):
            filename = filename[2:]
        if "/" in filename or not filename.endswith(".deb"):
            raise ValueError(f"invalid package filename in APT index: {filename}")
        if fields["Architecture"] not in {"amd64", "all"}:
            raise ValueError(f"unsupported architecture in APT index: {filename}")
        if not fields.get("Package") or not fields.get("Version"):
            raise ValueError(f"missing package name or version in APT index: {filename}")
        entries.append({
            "package": fields["Package"],
            "version": fields["Version"],
            "architecture": fields["Architecture"],
            "filename": filename,
            "size": int(fields["Size"]),
            "sha256": fields["SHA256"],
        })
    entries.sort(key=lambda item: (item["package"], item["version"], item["filename"]))
    return entries, text


def validate_system_debs(debs_dir: Path) -> tuple[list[dict], str]:
    if not debs_dir.is_dir() or debs_dir.is_symlink():
        raise ValueError("missing payload directory: debs")
    index_path = require_regular_file(debs_dir / "Packages.gz", "debs/Packages.gz")
    entries, index_text = parse_packages_index(index_path.read_bytes())
    if not entries:
        raise ValueError("debs/Packages.gz contains no system packages")
    if any(entry["package"] == "omb" for entry in entries):
        raise ValueError("the dependency repository already contains an OMB package")

    actual_debs: set[str] = set()
    for path in debs_dir.iterdir():
        if path.name == "Packages.gz":
            continue
        if path.is_symlink() or not path.is_file() or not path.name.endswith(".deb"):
            raise ValueError(f"unexpected file in payload debs/: {path.name}")
        actual_debs.add(path.name)

    indexed_debs: set[str] = set()
    for entry in entries:
        filename = entry["filename"]
        if filename in indexed_debs:
            raise ValueError(f"duplicate package entry in debs/Packages.gz: {filename}")
        indexed_debs.add(filename)
        deb_path = debs_dir / filename
        if not deb_path.is_file() or deb_path.is_symlink():
            raise ValueError(f"missing system .deb referenced by Packages.gz: {filename}")
        if deb_path.stat().st_size != entry["size"] or file_digest(deb_path, "sha256") != entry["sha256"]:
            raise ValueError(f"system .deb checksum or size mismatch: {filename}")

    if actual_debs != indexed_debs:
        extra = sorted(actual_debs - indexed_debs)
        raise ValueError(f"system .deb files not covered by Packages.gz: {', '.join(extra)}")

    return entries, index_text


def package_record(deb: Path) -> str:
    fields = subprocess.check_output(["dpkg-deb", "--field", str(deb)], text=True).rstrip()
    return (
        f"{fields}\nFilename: ./{deb.name}\nSize: {deb.stat().st_size}\n"
        f"SHA256: {file_digest(deb, 'sha256')}\n"
    )


def parse_go_mod(path: Path) -> dict:
    go_version = None
    modules = []
    in_require = False
    for raw_line in Path(path).read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("//"):
            continue
        if line.startswith("go "):
            go_version = line.split()[1]
            continue
        if line == "require (":
            in_require = True
            continue
        if in_require and line == ")":
            in_require = False
            continue
        if in_require or line.startswith("require "):
            body = line[len("require "):].strip() if line.startswith("require ") else line
            indirect = "// indirect" in body
            parts = body.split("//", 1)[0].split()
            if len(parts) >= 2:
                modules.append({"path": parts[0], "version": parts[1], "indirect": indirect})
    modules.sort(key=lambda item: item["path"])
    return {"version": go_version, "modules": modules}


def parse_unattend_upstream(path: Path) -> dict:
    text = Path(path).read_text(encoding="utf-8")
    match = re.search(r"\b([0-9a-f]{40})\b", text)
    if not match:
        raise ValueError(f"could not find upstream commit in {path}")
    return {"repo": "cschneegans/unattend-generator", "commit": match.group(1)}


def openssl_signature(command: str, data: bytes, key: Path, sig: bytes | None = None) -> bytes | None:
    with tempfile.TemporaryDirectory(prefix="omb-repo-sig-") as temp:
        root = Path(temp)
        manifest_file = root / REPO_MANIFEST
        manifest_file.write_bytes(data)
        sig_file = root / REPO_SIGNATURE
        cmd = ["openssl", "dgst", "-sha256", command, str(key)]
        if sig is None:
            cmd += ["-out", str(sig_file)]
        else:
            sig_file.write_bytes(sig)
            cmd += ["-signature", str(sig_file)]
        result = subprocess.run([*cmd, str(manifest_file)], capture_output=True)
        if result.returncode != 0:
            raise ValueError("repository manifest signature operation failed")
        if sig is None:
            return sig_file.read_bytes()
    return None


def stage_package_tree(
    package: Path,
    payload: Path,
    version: str,
    channel: str,
    commit: str,
    license_path: Path,
    migrations: list[dict],
    repo: str = DEFAULT_SOURCE_REPO,
    release_public_key: Path | None = None,
) -> None:
    bin_dir = payload / "bin"
    if not bin_dir.is_dir() or bin_dir.is_symlink():
        raise ValueError("missing payload directory: bin")
    actual_bins = {p.name for p in bin_dir.iterdir() if p.name == "omb" or p.name.startswith("omb-")}
    missing_bins = sorted(set(BINARIES) - actual_bins)
    if missing_bins:
        raise ValueError(f"missing required binaries: {', '.join(missing_bins)}")
    extra_bins = sorted(actual_bins - set(BINARIES))
    if extra_bins:
        raise ValueError(f"unrecognized binaries in payload: {', '.join(extra_bins)}")
    for name in BINARIES:
        source = require_regular_file(bin_dir / name, f"bin/{name}")
        require_amd64_elf(source)
        stage_file(source, package, f"usr/bin/{name}", 0o755)
    if b"ubuntu-source-script" not in (package / "usr/bin/omb-agent").read_bytes():
        raise ValueError("omb-agent must support -ubuntu-source-script for the packaged helper")

    systemd_dir = payload / "deploy/systemd"
    if not systemd_dir.is_dir() or systemd_dir.is_symlink():
        raise ValueError("missing payload directory: deploy/systemd")
    for unit_name in UNITS:
        source = require_regular_file(systemd_dir / unit_name, f"deploy/systemd/{unit_name}")
        dest = package / "usr/lib/systemd/system" / unit_name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(package_unit(unit_name, source.read_text(encoding="utf-8")), encoding="utf-8")

    profiles_dir = payload / "deploy/boot-assets/windows-profiles"
    if not profiles_dir.is_dir() or profiles_dir.is_symlink():
        raise ValueError("missing payload directory: deploy/boot-assets/windows-profiles")
    for required_profile in WINDOWS_PROFILES:
        require_regular_file(
            profiles_dir / required_profile,
            f"deploy/boot-assets/windows-profiles/{required_profile}",
        )
    for template in sorted(profiles_dir.iterdir(), key=lambda p: p.name):
        require_regular_file(template, f"deploy/boot-assets/windows-profiles/{template.name}")
        stage_file(template, package, f"usr/share/omb/windows-profiles/{template.name}")

    for asset_name in BOOT_ASSETS:
        source = require_regular_file(payload / "assets" / asset_name, f"assets/{asset_name}")
        stage_file(source, package, f"usr/share/omb/assets/{asset_name}")

    for src_rel, dst_rel in HELPERS:
        source = require_regular_file(payload / src_rel, src_rel)
        stage_file(source, package, dst_rel, 0o755)

    smb_conf = require_regular_file(payload / "deploy/samba/smb.conf", "deploy/samba/smb.conf")
    stage_file(smb_conf, package, "usr/share/omb/samba/smb.conf")

    stage_file(require_regular_file(license_path, str(license_path)), package, "usr/share/doc/omb/copyright")

    for sql_name in BOOTSTRAP_SQL:
        source = require_regular_file(payload / "deploy/sql" / sql_name, f"deploy/sql/{sql_name}")
        stage_file(source, package, f"usr/share/omb/bootstrap/{sql_name}")

    migrations_dest = package / "usr/share/omb/migrations"
    migrations_dest.mkdir(parents=True, exist_ok=True)
    for entry in migrations:
        src = payload / "deploy/sql/migrations" / entry["path"]
        stage_file(src, package, f"usr/share/omb/migrations/{entry['path']}")
    (migrations_dest / "manifest.json").write_text(
        json.dumps({"format": 1, "migrations": migrations}, indent=2) + "\n",
        encoding="utf-8",
    )

    (package / "usr/share/omb/release.json").write_text(
        json.dumps(
            {
                "channel": channel,
                "commit": commit,
                "display_version": display_version(version),
                "package": f"omb {version}",
                "source_repo": repo,
                "version": version,
            },
            indent=2,
        )
        + "\n",
        encoding="utf-8",
    )

    if release_public_key is not None:
        key_path = require_release_public_key(release_public_key)
        stage_file(key_path, package, "usr/share/omb/release-public.pem")


PREINST_SCRIPT = """#!/bin/sh
set -e

case "$1" in
    install|upgrade)
        os_release="${OMB_OS_RELEASE:-/etc/os-release}"
        os_id=""
        os_version_id=""
        if [ -r "$os_release" ]; then
            os_id=$(sed -n 's/^ID=//p' "$os_release" | head -n 1 | tr -d "\\"'")
            os_version_id=$(sed -n 's/^VERSION_ID=//p' "$os_release" | head -n 1 | tr -d "\\"'")
        fi
        if [ "$os_id" != "ubuntu" ] || { [ "$os_version_id" != "24.04" ] && [ "$os_version_id" != "26.04" ]; }; then
            if [ "${OMB_FORCE_OS:-0}" = "1" ]; then
                echo "omb: warning: unsupported OS (${os_id:-unknown} ${os_version_id:-unknown}), continuing because OMB_FORCE_OS=1" >&2
            else
                echo "omb: unsupported OS: ${os_id:-unknown} ${os_version_id:-unknown}. Supported: Ubuntu 24.04 or 26.04 amd64 (set OMB_FORCE_OS=1 to override)." >&2
                exit 1
            fi
        fi
        ;;
esac
exit 0
"""

POSTINST_SCRIPT = """#!/bin/sh
set -e

case "$1" in
    configure)
        # Idempotently migrate legacy /var/lib/omb-* directories (pre-0.2.15) under /var/lib/omb/.
        # Leave compatibility symlinks for control, deployment and update when migrating so an
        # in-flight v0.2.14 offline-deploy.sh / omb-update process can finish verification and state writes.
        need_migrate=0
        for name in agent boot control deployment dhcp images ubuntu-registry update; do
            src="/var/lib/omb-$name"
            dst="/var/lib/omb/$name"
            if [ -d "$src" ] && [ ! -L "$src" ] && [ ! -e "$dst" ]; then
                need_migrate=1
                break
            fi
        done

        if [ "$need_migrate" -eq 1 ]; then
            install -d -m 0755 -o root -g root /var/lib/omb
            chown root:root /var/lib/omb
            chmod 0755 /var/lib/omb

            for name in agent boot control deployment dhcp images ubuntu-registry update; do
                src="/var/lib/omb-$name"
                dst="/var/lib/omb/$name"
                if [ -d "$src" ] && [ ! -L "$src" ] && [ ! -e "$dst" ]; then
                    mv "$src" "$dst"
                    case "$name" in
                        control|deployment|update)
                            ln -s "$dst" "$src"
                            ;;
                    esac
                fi
            done

            if [ -d /var/lib/omb/windows-driver-configs ]; then
                chown root:omb-control /var/lib/omb/windows-driver-configs 2>/dev/null || true
                chmod 0750 /var/lib/omb/windows-driver-configs 2>/dev/null || true
            fi

            if [ -f /etc/omb/dnsmasq.conf ] && grep -q '/var/lib/omb-dhcp/' /etc/omb/dnsmasq.conf; then
                sed -i 's|/var/lib/omb-dhcp/|/var/lib/omb/dhcp/|g' /etc/omb/dnsmasq.conf
            fi
            if [ -f /etc/samba/smb.conf ] && grep -q '/var/lib/omb-images/' /etc/samba/smb.conf; then
                sed -i 's|/var/lib/omb-images/|/var/lib/omb/images/|g' /etc/samba/smb.conf
                if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet smbd.service; then
                    systemctl reload smbd.service >/dev/null 2>&1 || true
                fi
            fi
        fi
        if [ -d /srv/omb/tftp ] && id omb-boot >/dev/null 2>&1; then
            install -d -m 0755 -o omb-boot -g omb-control /srv/omb/tftp/memtest 2>/dev/null || true
            install -d -m 0755 -o omb-boot -g omb-control /srv/omb/tftp/linux-shim 2>/dev/null || true
            install -d -m 0755 -o root -g root /srv/omb/tftp/linux-sources 2>/dev/null || true
        fi
        install -d -m 0755 -o root -g root /mnt/omb-linux 2>/dev/null || true
        # Heal data-dir bind-mount permissions even when upgrading from pre-0.2.25 offline-deploy.sh.
        if [ -d /var/lib/omb/images/iso ] && getent group omb-images >/dev/null 2>&1; then
            chown root:omb-images /var/lib/omb/images/iso 2>/dev/null || true
            chmod 2770 /var/lib/omb/images/iso 2>/dev/null || true
        fi
        if getent group omb-control >/dev/null 2>&1; then
            for dir in /var/lib/omb/agent/drivers /var/lib/omb/agent/uefica-usb; do
                if [ -d "$dir" ]; then
                    chown root:omb-control "$dir" 2>/dev/null || true
                    chmod 0750 "$dir" 2>/dev/null || true
                fi
            done
        fi
        ;;
esac
exit 0
"""

PRERM_SCRIPT = """#!/bin/sh
set -e

case "$1" in
    remove|purge)
        if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
            for svc in omb-control.service omb-boot.service omb-images.service omb-agent.service omb-dnsmasq.service omb-update.socket omb-update.service; do
                systemctl disable --now "$svc" >/dev/null 2>&1 || true
            done
            for unit in $(systemctl list-units --type=service --all --no-legend 'omb-winiso@*.service' 2>/dev/null | awk '{print $1}'); do
                systemctl disable --now "$unit" >/dev/null 2>&1 || true
            done
        fi
        ;;
esac
exit 0
"""

POSTRM_SCRIPT = """#!/bin/sh
set -e

case "$1" in
    purge)
        if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
            for f in /etc/systemd/system/mnt-omb*.mount /etc/systemd/system/var-lib-omb-*.mount /etc/systemd/system/var-lib-omb\\\\x2d*.mount /etc/systemd/system/srv-omb-tftp.mount; do
                [ -f "$f" ] || continue
                u=$(basename "$f")
                systemctl disable --now "$u" >/dev/null 2>&1 || true
                rm -f "$f"
            done
            for d in /etc/systemd/system/omb-*.service.d; do
                [ -d "$d" ] || continue
                rm -f "$d/10-omb-data-mounts.conf"
                rmdir "$d" 2>/dev/null || true
            done
        fi

        for parent in /mnt/omb-local /mnt/omb-smb /mnt/omb-smb-upload /mnt/omb-nfs /mnt/omb-nfs-upload /mnt/omb-iso/profiles; do
            [ -d "$parent" ] || continue
            for child in "$parent"/*; do
                [ -d "$child" ] || continue
                umount "$child" >/dev/null 2>&1 || true
            done
        done
        for target in /var/lib/omb/images/iso /srv/omb/tftp /var/lib/omb/agent/drivers /var/lib/omb/agent/uefica-usb; do
            [ -d "$target" ] || continue
            umount "$target" >/dev/null 2>&1 || true
        done

        if command -v nft >/dev/null 2>&1; then
            nft delete table ip omb_pxe_nat >/dev/null 2>&1 || true
        fi
        rm -f /etc/sysctl.d/90-omb-pxe-nat.conf /etc/chrony/sources.d/omb-*.sources /etc/systemd/timesyncd.conf.d/omb-*.conf

        if command -v smbpasswd >/dev/null 2>&1; then
            smbpasswd -x omb-iso >/dev/null 2>&1 || true
            for u in $(awk -F: '$1 ~ /^omb-fs-/ {print $1}' /etc/passwd 2>/dev/null); do
                smbpasswd -x "$u" >/dev/null 2>&1 || true
            done
        fi
        if [ -f /var/lib/omb/deployment/smb.conf.distribution ]; then
            mkdir -p /etc/samba
            cp /var/lib/omb/deployment/smb.conf.distribution /etc/samba/smb.conf
            chmod 0644 /etc/samba/smb.conf
        fi
        rm -f /etc/samba/omb-custom.d/README.txt
        rmdir /etc/samba/omb-custom.d 2>/dev/null || true
        if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet smbd.service; then
            systemctl reload smbd.service >/dev/null 2>&1 || true
        fi

        if command -v runuser >/dev/null 2>&1 && command -v psql >/dev/null 2>&1 && id postgres >/dev/null 2>&1; then
            for db in omb_control omb_images omb_boot; do
                runuser -u postgres -- psql -Xw -d postgres -c "DROP DATABASE IF EXISTS \\"$db\\" WITH (FORCE);" >/dev/null 2>&1 || true
            done
            for db in $(runuser -u postgres -- psql -XAt -d postgres -c "SELECT datname FROM pg_database WHERE datname LIKE 'omb\\_restore\\_%' ESCAPE '\\' OR datname LIKE 'omb\\_retained\\_%' ESCAPE '\\';" 2>/dev/null); do
                case "$db" in
                    *[!A-Za-z0-9_]*) continue ;;
                esac
                runuser -u postgres -- psql -Xw -d postgres -c "DROP DATABASE IF EXISTS \\"$db\\" WITH (FORCE);" >/dev/null 2>&1 || true
            done
            for role in omb-control omb-images omb-boot; do
                runuser -u postgres -- psql -Xw -d postgres -c "DROP ROLE IF EXISTS \\"$role\\";" >/dev/null 2>&1 || true
            done
        fi

        for u in $(awk -F: '$1 ~ /^omb-fs-/ {print $1}' /etc/passwd 2>/dev/null); do
            userdel "$u" >/dev/null 2>&1 || true
        done
        for u in omb-control omb-boot omb-images omb-iso; do
            userdel "$u" >/dev/null 2>&1 || true
            groupdel "$u" >/dev/null 2>&1 || true
        done

        # Protect external --data-dir: only remove /var/lib/omb and /srv/omb if no data target remains mounted.
        still_mounted=0
        if command -v mountpoint >/dev/null 2>&1; then
            for target in /var/lib/omb/images/iso /srv/omb/tftp /var/lib/omb/agent/drivers /var/lib/omb/agent/uefica-usb; do
                if [ -d "$target" ] && mountpoint -q "$target"; then
                    still_mounted=1
                fi
            done
        fi
        rm -rf /etc/omb /run/omb /run/omb-boot /run/omb-images /mnt/omb-smb /mnt/omb-smb-upload /mnt/omb-nfs /mnt/omb-nfs-upload /mnt/omb-local /mnt/omb-iso
        if [ "$still_mounted" -eq 0 ]; then
            rm -rf /var/lib/omb /srv/omb
        fi

        if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
            systemctl daemon-reload >/dev/null 2>&1 || true
        fi
        ;;
esac
exit 0
"""


def build_package(
    package: Path,
    repository: Path,
    payload: Path,
    version: str,
    channel: str,
    commit: str,
    license_path: Path,
    migrations: list[dict],
    repo: str = DEFAULT_SOURCE_REPO,
    release_public_key: Path | None = None,
) -> tuple[dict, Path]:
    stage_package_tree(
        package, payload, version, channel, commit, license_path, migrations, repo, release_public_key
    )

    control = package / "DEBIAN"
    control.mkdir()
    (control / "control").write_text(
        f"Package: omb\nVersion: {version}\nArchitecture: amd64\nSection: admin\n"
        "Priority: optional\nMaintainer: OMB maintainers <omb@example.invalid>\n"
        f"Depends: {DEPENDENCIES}\nX-OMB-Commit: {commit}\n"
        f"X-OMB-Channel: {channel}\n"
        "Description: oh my boot_ network boot server\n"
        " Server binaries, systemd units and inputs for OMB site provisioning.\n",
        encoding="utf-8",
    )
    preinst = control / "preinst"
    preinst.write_text(PREINST_SCRIPT, encoding="utf-8")
    preinst.chmod(0o755)
    postinst = control / "postinst"
    postinst.write_text(POSTINST_SCRIPT, encoding="utf-8")
    postinst.chmod(0o755)
    prerm = control / "prerm"
    prerm.write_text(PRERM_SCRIPT, encoding="utf-8")
    prerm.chmod(0o755)
    postrm = control / "postrm"
    postrm.write_text(POSTRM_SCRIPT, encoding="utf-8")
    postrm.chmod(0o755)

    with (control / "md5sums").open("w", encoding="utf-8") as checksums:
        for path in sorted((package / "usr").rglob("*")):
            if path.is_file():
                checksums.write(f"{file_digest(path, 'md5')}  {path.relative_to(package)}\n")

    package.chmod(0o755)
    for path in package.rglob("*"):
        path.chmod(0o755 if path.is_dir() or path.stat().st_mode & 0o100 else 0o644)

    deb = repository / f"omb_{version.replace(':', '%3a')}_amd64.deb"
    if deb.exists():
        raise ValueError(f"package filename already exists in the repository: {deb.name}")
    subprocess.run(
        ["dpkg-deb", "--root-owner-group", "-Zgzip", "--build", str(package), str(deb)],
        env={**os.environ, "SOURCE_DATE_EPOCH": "0"},
        check=True,
    )
    deb.chmod(0o644)
    return {
        "package": "omb",
        "version": version,
        "display_version": display_version(version),
        "channel": channel,
        "architecture": "amd64",
        "commit": commit,
        "filename": deb.name,
        "size": deb.stat().st_size,
        "sha256": file_digest(deb, "sha256"),
    }, deb


def build_repo(args: argparse.Namespace) -> None:
    commit = commit_id(args.commit)
    repo = source_repo(args.source_repo)
    channel = resolve_channel(args.version, args.channel)
    subprocess.run(["dpkg", "--validate-version", args.version], check=True)
    require_regular_file(args.license, str(args.license))
    require_regular_file(args.sign_key, str(args.sign_key))
    if args.go_mod is not None:
        require_regular_file(args.go_mod, str(args.go_mod))
    if args.unattend_upstream is not None:
        require_regular_file(args.unattend_upstream, str(args.unattend_upstream))

    payload = args.payload
    if not payload.is_dir() or payload.is_symlink():
        raise ValueError(f"payload directory does not exist: {payload}")
    if args.repository.exists() or args.repository.is_symlink():
        raise ValueError("use a new repository directory")

    migrations = collect_migrations(payload)
    system_debs, base_index_text = validate_system_debs(payload / "debs")

    args.repository.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".omb-deb-", dir=args.repository.parent) as scratch:
        root = Path(scratch)
        repository = root / "repository"
        repository.mkdir(mode=0o755)

        for entry in system_debs:
            src = payload / "debs" / entry["filename"]
            dst = repository / entry["filename"]
            shutil.copyfile(src, dst)
            dst.chmod(0o644)

        pkg_meta, pkg_deb = build_package(
            root / "package",
            repository,
            payload,
            args.version,
            channel,
            commit,
            args.license,
            migrations,
            repo,
            args.release_public_key,
        )

        combined_index = base_index_text + "\n\n" + package_record(pkg_deb)
        index_path = repository / "Packages.gz"
        index_path.write_bytes(gzip.compress(combined_index.encode("utf-8"), mtime=0))

        boot_assets = {
            name: {
                "size": (payload / "assets" / name).stat().st_size,
                "sha256": file_digest(payload / "assets" / name, "sha256"),
            }
            for name in BOOT_ASSETS
        }
        dependencies: dict = {
            "boot_assets": boot_assets,
        }
        if args.go_mod is not None:
            dependencies["go"] = parse_go_mod(args.go_mod)
        if args.unattend_upstream is not None:
            dependencies["unattend_upstream"] = parse_unattend_upstream(args.unattend_upstream)

        repo_manifest = {
            "format": 2,
            "target": TARGETS[args.target_ubuntu],
            "package": pkg_meta,
            "packages_index": {
                "filename": "Packages.gz",
                "size": index_path.stat().st_size,
                "sha256": file_digest(index_path, "sha256"),
            },
            "system_debs": system_debs,
            "dependencies": dependencies,
        }
        manifest_bytes = (
            json.dumps(repo_manifest, sort_keys=True, ensure_ascii=False, indent=2) + "\n"
        ).encode("utf-8")
        (repository / REPO_MANIFEST).write_bytes(manifest_bytes)
        sig_bytes = openssl_signature("-sign", manifest_bytes, args.sign_key)
        assert sig_bytes is not None
        (repository / REPO_SIGNATURE).write_bytes(sig_bytes)

        repository.chmod(0o755)
        for path in repository.iterdir():
            path.chmod(0o644)
        repository.rename(args.repository)


def check_repo_file(repo_dir: Path, filename: str, expected_size: int, expected_sha256: str) -> None:
    if "/" in filename or "\\" in filename or filename in {"", ".", ".."}:
        raise ValueError(f"invalid repository filename: {filename}")
    path = repo_dir / filename
    if not path.is_file() or path.is_symlink():
        raise ValueError(f"missing repository file: {filename}")
    if path.stat().st_size != expected_size or file_digest(path, "sha256") != expected_sha256:
        raise ValueError(f"checksum or size mismatch in repository: {filename}")


def verify_repo(repo_dir: Path, public_key: Path, expected_ubuntu: str | None = None) -> dict:
    repo_dir = Path(repo_dir)
    manifest_path = repo_dir / REPO_MANIFEST
    sig_path = repo_dir / REPO_SIGNATURE
    if not manifest_path.is_file() or manifest_path.is_symlink():
        raise ValueError(f"missing {REPO_MANIFEST}")
    if not sig_path.is_file() or sig_path.is_symlink():
        raise ValueError(f"missing {REPO_SIGNATURE}")

    raw = manifest_path.read_bytes()
    openssl_signature("-verify", raw, public_key, sig_path.read_bytes())
    data = json.loads(raw)

    target = data.get("target")
    if data.get("format") != 2 or target not in TARGETS.values():
        raise ValueError("unsupported repository manifest format or target")
    if expected_ubuntu is not None and target != TARGETS[expected_ubuntu]:
        raise ValueError(f"repository targets Ubuntu {target['version_id']}; expected Ubuntu {expected_ubuntu}")

    packages_index = data["packages_index"]
    if packages_index.get("filename") != "Packages.gz":
        raise ValueError("invalid packages_index filename in repository manifest")
    check_repo_file(repo_dir, packages_index["filename"], packages_index["size"], packages_index["sha256"])

    pkg = data.get("package")
    if not isinstance(pkg, dict):
        raise ValueError("repository manifest has no OMB package")
    if pkg.get("package") != "omb" or pkg.get("architecture") != "amd64":
        raise ValueError("invalid OMB package entry in repository manifest")
    resolve_channel(pkg["version"], pkg["channel"])
    commit_id(pkg["commit"])
    check_repo_file(repo_dir, pkg["filename"], pkg["size"], pkg["sha256"])

    system_debs = data.get("system_debs")
    if not isinstance(system_debs, list) or not system_debs:
        raise ValueError("repository manifest has no system_debs")
    expected_debs = {pkg["filename"]}
    for entry in system_debs:
        check_repo_file(repo_dir, entry["filename"], entry["size"], entry["sha256"])
        expected_debs.add(entry["filename"])

    actual_debs = {p.name for p in repo_dir.iterdir() if p.name.endswith(".deb")}
    if actual_debs != expected_debs:
        extra = sorted(actual_debs - expected_debs)
        missing = sorted(expected_debs - actual_debs)
        raise ValueError(f"unexpected .deb set in repository (extra={extra}, missing={missing})")

    return data


def archive_repo_files(repo_dir: Path, data: dict) -> dict[str, Path]:
    filenames = {REPO_MANIFEST, REPO_SIGNATURE, "Packages.gz", data["package"]["filename"]}
    filenames.update(entry["filename"] for entry in data["system_debs"])
    return {f"apt-repo/{name}": repo_dir / name for name in filenames}


def write_archive(output: Path, files: dict[str, Path], max_bytes: int | None = None) -> None:
    with tempfile.TemporaryDirectory(prefix=".omb-archive-", dir=output.parent) as directory:
        archive = Path(directory) / "release.tar.gz"
        with tarfile.open(archive, "w:gz", format=tarfile.USTAR_FORMAT) as stream:
            for name, path in sorted(files.items()):
                stream.add(path, arcname=name, recursive=False)
        if max_bytes is not None and archive.stat().st_size > max_bytes:
            raise ValueError("the compressed update exceeds 1 GiB")
        os.link(archive, output)


def pack_update(repo_dir: Path, output: Path, public_key: Path) -> None:
    files = archive_repo_files(repo_dir, verify_repo(repo_dir, public_key))
    if len(files) > 4096 or sum(path.stat().st_size for path in files.values()) > 2 << 30:
        raise ValueError("the repository exceeds the offline update extraction limits")
    write_archive(output, files, max_bytes=1 << 30)


def pack_install(repo_dir: Path, output: Path, public_key: Path) -> None:
    public_key = require_release_public_key(public_key)
    data = verify_repo(repo_dir, public_key)
    available = {entry["package"] for entry in data["system_debs"]}
    missing = set(DEPENDENCIES.split(", ")) - available
    if missing:
        raise ValueError(f"missing installation dependencies: {', '.join(sorted(missing))}")

    scripts = REPO_ROOT / "scripts"
    files = archive_repo_files(repo_dir, data)
    files["install.sh"] = scripts / "offline-install.sh"
    files["omb-release-public.pem"] = public_key
    for name in ("offline-deploy.sh", "offline-install-lib.sh", "offline-deb.py"):
        files[f"scripts/{name}"] = scripts / name
    write_archive(output, {f"omb-install/{name}": path for name, path in files.items()})


def main() -> None:
    default_go_mod = REPO_ROOT / "go.mod"
    default_unattend = REPO_ROOT / "internal/unattend/UPSTREAM.md"

    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest="command", required=True)

    build_cmd = sub.add_parser("build", help="build and sign a self-contained OMB APT repository")
    build_cmd.add_argument("payload", type=Path)
    build_cmd.add_argument("repository", type=Path)
    build_cmd.add_argument("--version", required=True)
    build_cmd.add_argument("--channel", choices=CHANNELS, required=True)
    build_cmd.add_argument("--target-ubuntu", choices=TARGETS, default="26.04")
    build_cmd.add_argument("--commit", required=True)
    build_cmd.add_argument("--license", type=Path, required=True)
    build_cmd.add_argument("--sign-key", type=Path, required=True)
    build_cmd.add_argument(
        "--source-repo",
        default=None,
        help="GitHub OWNER/REPO for update links (default: $OMB_SOURCE_REPO, $GITHUB_REPOSITORY or f0nwa/oh-my-boot_)",
    )
    build_cmd.add_argument("--go-mod", type=Path, default=default_go_mod if default_go_mod.is_file() else None)
    build_cmd.add_argument(
        "--unattend-upstream",
        type=Path,
        default=default_unattend if default_unattend.is_file() else None,
    )
    build_cmd.add_argument(
        "--release-public-key",
        type=Path,
        default=None,
        help="optional PEM public key to bundle at /usr/share/omb/release-public.pem",
    )

    verify_cmd = sub.add_parser("verify-repo", help="verify a signed OMB APT repository")
    verify_cmd.add_argument("repository", type=Path)
    verify_cmd.add_argument("--public-key", type=Path, required=True)
    verify_cmd.add_argument("--target-ubuntu", choices=TARGETS)
    verify_cmd.add_argument(
        "--print-package",
        action="store_true",
        help="print FILENAME, SHA256, VERSION, COMMIT, CHANNEL as TSV",
    )
    for command, help_text in (
        ("pack-update", "verify and archive an OMB APT repository for web updates"),
        ("pack-install", "verify and archive a complete OMB offline installer"),
    ):
        pack_cmd = sub.add_parser(command, help=help_text)
        pack_cmd.add_argument("repository", type=Path)
        pack_cmd.add_argument("output", type=Path)
        pack_cmd.add_argument("--public-key", type=Path, required=True)

    args = cli.parse_args()
    if args.command == "build":
        try:
            build_repo(args)
        except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
            cli.exit(1, f"OMB package build failed: {error}\n")
        return

    if args.command in {"pack-update", "pack-install"}:
        pack = pack_update if args.command == "pack-update" else pack_install
        try:
            pack(args.repository, args.output, args.public_key)
        except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
            cli.exit(1, f"OMB {args.command.removeprefix('pack-')} archive failed: {error}\n")
        return

    try:
        data = verify_repo(args.repository, args.public_key, args.target_ubuntu)
    except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError) as error:
        cli.exit(1, f"OMB repository verification failed: {error}\n")

    pkg = data["package"]
    if args.print_package:
        print(pkg["filename"], pkg["sha256"], pkg["version"], pkg["commit"], pkg["channel"], sep="\t")
    else:
        print(
            json.dumps(
                {
                    "target": data["target"],
                    "package": {
                        "version": pkg["version"],
                        "channel": pkg["channel"],
                        "commit": pkg["commit"],
                        "filename": pkg["filename"],
                    },
                    "system_debs": len(data["system_debs"]),
                },
                indent=2,
            )
        )


if __name__ == "__main__":
    main()
