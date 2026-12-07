#!/usr/bin/env bash
set -euo pipefail

OMB_RELEASE_REPO="${OMB_RELEASE_REPO:-f0nwa/oh-my-boot_}"
OMB_GITHUB_API_BASE="${OMB_GITHUB_API_BASE:-${OMB_GITHUB_API_URL:-https://api.github.com}}"
OMB_GITHUB_RELEASE_BASE="${OMB_GITHUB_RELEASE_BASE:-https://github.com}"
OMB_OS_RELEASE="${OMB_OS_RELEASE:-/etc/os-release}"
OMB_SKIP_ROOT_CHECK="${OMB_SKIP_ROOT_CHECK:-0}"
OMB_SETUP_BIN="${OMB_SETUP_BIN:-/usr/bin/omb-setup}"
OMB_INSTALL_PROMPT_STDIN="${OMB_INSTALL_PROMPT_STDIN:-0}"
OMB_INSTALL_DISABLE_TTY="${OMB_INSTALL_DISABLE_TTY:-0}"
OMB_RELEASE_PUBLIC_KEY_FILE="${OMB_RELEASE_PUBLIC_KEY_FILE:-}"

write_default_release_pubkey() {
    cat <<'EOF'
-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAucU9rIib4Usfi2lhufuJ
QPxP2QSteK2CFRmcGE3hdyCymPFHVU+xTocb2JB4Beguq7SQkwxpxmZcm6SbilrL
/uEAt31xkc1qRPGQtfg8qizKBLmobz6kWy9UqkG6aU25ler9iKACgw+00eZToDlR
oj7KzRbgzfPSKsqx8569f2M7czygQnDn5TPO3zM7tQYIucbouedhDknCQlvzBBhz
ODkiirWWRBFtnKcB2k+Owg2ZitnLP2jk9CGvzFxHUAHOdTCl/ElxcP4EcpRuvPs6
K51+ujQGR28iocJWKpte3skAbW0ZBHxOTvcySPtsaVQ0cAzQZg83VRamLaNnzVxO
C6NSJBTtw6qGVKfYeGPynh3wUuq28FEMonYbLGsnRoRRVLLZN2iIgB1pO+HXVxNX
C7Yv51F7yh+Idp9/tclZWDerqPysfJbc55O/pe1wjH2oSvUBj8LhLvAcMq+GpBFm
Ljog+cyJ5yDv7tD/V4dMP1WgHf3omswrwV+ANXiilAq7AgMBAAE=
-----END PUBLIC KEY-----
EOF
}

verify_sums_signature() {
    local sums_file="$1"
    local sig_file="$2"
    local pubkey_file="$3"
    command -v openssl >/dev/null 2>&1 || die "openssl is required to verify release signatures"
    if [[ -n "$OMB_RELEASE_PUBLIC_KEY_FILE" ]]; then
        [[ -r "$OMB_RELEASE_PUBLIC_KEY_FILE" ]] || die "release public key file not readable: $OMB_RELEASE_PUBLIC_KEY_FILE"
        pubkey_file="$OMB_RELEASE_PUBLIC_KEY_FILE"
    else
        write_default_release_pubkey >"$pubkey_file"
    fi
    openssl dgst -sha256 -verify "$pubkey_file" -signature "$sig_file" "$sums_file" >/dev/null 2>&1 \
        || die "cryptographic signature verification failed for SHA256SUMS"
}

usage() {
    cat <<'EOF'
Usage:
  install.sh [options] [-- <omb-setup args>]

Options:
  --version <ver>        Install specific release version or tag (e.g. v0.2.0, v0.2.1-dev.1)
  --channel <stable|dev> Release channel when --version is not set (default: stable)
  --deb <path>           Install from a local .deb package instead of downloading
  --repo <owner/repo>    GitHub repository for releases (default: f0nwa/oh-my-boot_)
  --force-os             Allow installation on OS versions other than Ubuntu 26.04 / 24.04
  -h, --help             Show this help message

Examples:
  curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/install.sh | sudo bash
  sudo bash scripts/install.sh --version v0.2.0
  sudo bash scripts/install.sh --deb ./omb_0.2.0_amd64.deb -- --lang en
EOF
}

die() {
    echo "omb-install: $*" >&2
    exit 1
}

warn() {
    echo "omb-install: warning: $*" >&2
}

read_os_release_field() {
    local file="$1"
    local key="$2"
    local line val
    line=$(grep -E "^${key}=" "$file" | head -n 1 || true)
    val="${line#*=}"
    val="${val#\"}"
    val="${val%\"}"
    val="${val#\'}"
    val="${val%\'}"
    printf '%s' "$val"
}

verify_sha256() {
    local sums_file="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum -c "$sums_file"
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 -c "$sums_file"
    else
        die "neither sha256sum nor shasum found to verify SHA-256 checksums"
    fi
}

normalize_tag() {
    local v="$1"
    v="${v//\~/-}"
    if [[ "$v" != v* ]]; then
        v="v$v"
    fi
    printf '%s' "$v"
}

prompt_channel() {
    local fd="$1"
    local choice=""
    echo "Выберите ветку / Select release channel:"
    echo "  1) stable (рекомендуется / recommended)"
    echo "  2) dev"
    while true; do
        printf 'Выбор / Choice [1]: '
        if ! IFS= read -r choice <&"$fd"; then
            choice=""
        fi
        case "$choice" in
            ""|1|stable)
                channel="stable"
                return 0
                ;;
            2|dev)
                channel="dev"
                return 0
                ;;
            *)
                echo "omb-install: введите 1 (stable) или 2 (dev) / enter 1 (stable) or 2 (dev)" >&2
                ;;
        esac
    done
}

version=""
channel="stable"
channel_explicit=false
deb_path=""
repo="$OMB_RELEASE_REPO"
force_os=false
setup_args=()

while [[ $# -gt 0 ]]; do
    case "$1" in
        --version)
            [[ $# -ge 2 && -n "$2" ]] || die "--version requires a value"
            version="$2"
            shift 2
            ;;
        --channel)
            [[ $# -ge 2 && -n "$2" ]] || die "--channel requires a value"
            channel="$2"
            channel_explicit=true
            shift 2
            ;;
        --deb)
            [[ $# -ge 2 && -n "$2" ]] || die "--deb requires a path"
            deb_path="$2"
            shift 2
            ;;
        --repo)
            [[ $# -ge 2 && -n "$2" ]] || die "--repo requires owner/repo"
            repo="$2"
            shift 2
            ;;
        --force-os)
            force_os=true
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        --)
            shift
            setup_args=("$@")
            break
            ;;
        *)
            die "unknown option: $1 (use --help for usage)"
            ;;
    esac
done

case "$channel" in
    stable|dev) ;;
    *) die "unsupported --channel: $channel (expected stable or dev)" ;;
esac

non_interactive=false
preserve_stdin=false
has_channel_arg=false
for arg in ${setup_args[@]+"${setup_args[@]}"}; do
    case "$arg" in
        --non-interactive|--non-interactive=*)
            non_interactive=true
            preserve_stdin=true
            ;;
        --admin-password-stdin|--admin-password-stdin=*)
            preserve_stdin=true
            ;;
        --channel|--channel=*)
            has_channel_arg=true
            ;;
    esac
done

# 1. Root check
if [[ "$OMB_SKIP_ROOT_CHECK" != "1" && "$(id -u)" -ne 0 ]]; then
    die "please run as root (e.g. sudo bash install.sh)"
fi

# 2. Architecture check
arch=$(dpkg --print-architecture 2>/dev/null || true)
if [[ "$arch" != "amd64" ]]; then
    die "only amd64 architecture is supported (detected: ${arch:-unknown})"
fi

# 3. OS check
os_id=""
os_version_id=""
if [[ -r "$OMB_OS_RELEASE" ]]; then
    os_id=$(read_os_release_field "$OMB_OS_RELEASE" "ID")
    os_version_id=$(read_os_release_field "$OMB_OS_RELEASE" "VERSION_ID")
fi

os_supported=false
if [[ "$os_id" == "ubuntu" && ( "$os_version_id" == "26.04" || "$os_version_id" == "24.04" ) ]]; then
    os_supported=true
fi

if [[ "$os_supported" != "true" ]]; then
    if [[ "$force_os" == "true" ]]; then
        warn "unsupported OS (${os_id:-unknown} ${os_version_id:-unknown}), continuing because --force-os was set"
    else
        die "unsupported OS: ${os_id:-unknown} ${os_version_id:-unknown}. Supported: Ubuntu 26.04 or 24.04 amd64 (pass --force-os to override)."
    fi
fi

# 4. Acquire .deb package
work_dir=""
cleanup() {
    if [[ -n "$work_dir" && -d "$work_dir" ]]; then
        rm -rf -- "$work_dir"
    fi
}
trap cleanup EXIT

deb_file=""
if [[ -n "$deb_path" ]]; then
    [[ -f "$deb_path" ]] || die "local .deb file not found: $deb_path"
    if [[ "$deb_path" == /* || "$deb_path" == ./* || "$deb_path" == ../* ]]; then
        deb_file="$deb_path"
    else
        deb_file="./$deb_path"
    fi
else
    command -v curl >/dev/null 2>&1 || die "curl is required to download OMB releases"
    work_dir=$(mktemp -d)
    chmod 0755 "$work_dir"

    if [[ -z "$version" && "$channel_explicit" != "true" && "$non_interactive" != "true" ]]; then
        if [[ "$OMB_INSTALL_PROMPT_STDIN" == "1" ]]; then
            prompt_channel 0
        elif [[ "$OMB_INSTALL_DISABLE_TTY" != "1" ]] && exec 3</dev/tty 2>/dev/null; then
            prompt_channel 3
            exec 3<&-
        fi
    fi

    release_base=""
    if [[ -n "$version" ]]; then
        tag=$(normalize_tag "$version")
        release_base="${OMB_GITHUB_RELEASE_BASE}/${repo}/releases/download/${tag}"
    elif [[ "$channel" == "stable" ]]; then
        release_base="${OMB_GITHUB_RELEASE_BASE}/${repo}/releases/latest/download"
    else
        releases_json="$work_dir/releases.json"
        curl -fsSL "${OMB_GITHUB_API_BASE}/repos/${repo}/releases?per_page=20" -o "$releases_json"
        tag=$(grep -Eo '"tag_name"[[:space:]]*:[[:space:]]*"v[0-9]+\.[0-9]+\.[0-9]+-dev\.[0-9]+"' "$releases_json" \
            | head -n 1 \
            | sed -E 's/.*"([^"]+)"$/\1/' || true)
        [[ -n "$tag" ]] || die "no dev release found in ${repo}"
        release_base="${OMB_GITHUB_RELEASE_BASE}/${repo}/releases/download/${tag}"
    fi

    sums_file="$work_dir/SHA256SUMS"
    sums_sig_file="$work_dir/SHA256SUMS.sig"
    echo "Downloading SHA256SUMS and SHA256SUMS.sig from ${release_base}..."
    curl -fsSL "${release_base}/SHA256SUMS" -o "$sums_file"
    curl -fsSL "${release_base}/SHA256SUMS.sig" -o "$sums_sig_file"
    echo "Verifying SHA256SUMS signature..."
    verify_sums_signature "$sums_file" "$sums_sig_file" "$work_dir/release-public.pem"

    deb_name=$(awk '
        NF == 2 && length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/ {
            f = $2
            sub(/^\*/, "", f)
            if (f ~ /^omb_[A-Za-z0-9.+~-]+_amd64\.deb$/) {
                print f
                exit
            }
        }
    ' "$sums_file")
    [[ -n "$deb_name" ]] || die "SHA256SUMS does not contain a valid omb_*_amd64.deb entry"

    deb_sha=$(awk -v target="$deb_name" '
        NF == 2 && length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/ {
            f = $2
            sub(/^\*/, "", f)
            if (f == target) {
                print $1
                exit
            }
        }
    ' "$sums_file")
    [[ -n "$deb_sha" ]] || die "failed to read SHA-256 digest for ${deb_name}"
    printf '%s  %s\n' "$deb_sha" "$deb_name" >"$work_dir/SHA256SUMS.deb"

    echo "Downloading ${deb_name}..."
    curl -fsSL "${release_base}/${deb_name}" -o "$work_dir/$deb_name"

    echo "Verifying SHA-256 checksum..."
    (cd "$work_dir" && verify_sha256 "SHA256SUMS.deb") || die "SHA-256 verification failed for ${deb_name}"

    deb_file="$work_dir/$deb_name"
fi

# 5. Install .deb via apt-get
apt_env=(DEBIAN_FRONTEND=noninteractive)
if [[ "$force_os" == "true" ]]; then
    apt_env+=(OMB_FORCE_OS=1)
fi
env "${apt_env[@]}" apt-get -o DPkg::Lock::Timeout=60 update
env "${apt_env[@]}" apt-get -o DPkg::Lock::Timeout=60 install -y --no-install-recommends "$deb_file"

# 6. Hand off to omb-setup
[[ -x "$OMB_SETUP_BIN" ]] || die "omb-setup binary not found or not executable: $OMB_SETUP_BIN"

channel_args=()
if [[ "$has_channel_arg" != "true" ]] && [[ "$channel_explicit" == "true" || ( -z "$deb_path" && -z "$version" ) ]]; then
    channel_args=(--channel "$channel")
fi

if [[ "$preserve_stdin" != "true" && ! -t 0 ]] && [[ "$OMB_INSTALL_DISABLE_TTY" != "1" ]] && (: </dev/tty) 2>/dev/null; then
    "$OMB_SETUP_BIN" --install-mode online ${channel_args[@]+"${channel_args[@]}"} ${setup_args[@]+"${setup_args[@]}"} </dev/tty
else
    "$OMB_SETUP_BIN" --install-mode online ${channel_args[@]+"${channel_args[@]}"} ${setup_args[@]+"${setup_args[@]}"}
fi
