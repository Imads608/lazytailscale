#!/bin/sh
# Install lazytailscale from GitHub Releases for Linux (amd64 / arm64).
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/Imads608/lazytailscale/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/Imads608/lazytailscale/main/install.sh | sh -s -- --version v0.1.0 --dir "$HOME/.local/bin"
#
# Environment overrides:
#   LAZYTAILSCALE_VERSION       Release tag to install (default: latest)
#   LAZYTAILSCALE_INSTALL_DIR   Target directory (default: $HOME/.local/bin)
#   LAZYTAILSCALE_DOWNLOAD_BASE Override release download base URL

set -eu

REPO="Imads608/lazytailscale"
BIN_NAME="lazytailscale"

tmpdir=""
staging=""

cleanup() {
    if [ -n "$staging" ] && [ -e "$staging" ]; then
        rm -f -- "$staging"
    fi
    if [ -n "$tmpdir" ] && [ -d "$tmpdir" ]; then
        rm -rf -- "$tmpdir"
    fi
}

die() {
    printf 'lazytailscale install: %s\n' "$*" >&2
    exit 1
}

usage() {
    cat <<'EOF'
Install lazytailscale for Linux (amd64 / arm64) from GitHub Releases.

Usage:
  install.sh [--version <tag>] [--dir <install-dir>]

Options:
  -v, --version <tag>   Release tag to install (default: latest)
  -d, --dir <dir>       Installation directory (default: $HOME/.local/bin)
  -h, --help            Show this help message

Environment variables:
  LAZYTAILSCALE_VERSION       Same as --version
  LAZYTAILSCALE_INSTALL_DIR   Same as --dir
  LAZYTAILSCALE_DOWNLOAD_BASE Override release download base URL
EOF
}

need_cmd() {
    command -v "$1" >/dev/null 2>&1 || die "required command not found: $1"
}

detect_os() {
    os=$(uname -s)
    case "$os" in
        Linux) printf 'linux' ;;
        *) die "unsupported OS '$os' (only Linux releases are currently published; see README for source builds)" ;;
    esac
}

detect_arch() {
    arch=$(uname -m)
    case "$arch" in
        x86_64|amd64) printf 'amd64' ;;
        aarch64|arm64) printf 'arm64' ;;
        *) die "unsupported architecture '$arch' (supported: x86_64/amd64, aarch64/arm64)" ;;
    esac
}

fetch() {
    url=$1
    dest=$2
    strict_https=$3

    if command -v curl >/dev/null 2>&1; then
        if [ "$strict_https" = "1" ]; then
            curl -fsSL --proto '=https' --tlsv1.2 -o "$dest" "$url"
        else
            curl -fsSL -o "$dest" "$url"
        fi
    elif command -v wget >/dev/null 2>&1; then
        if [ "$strict_https" = "1" ]; then
            wget -q --https-only -O "$dest" "$url"
        else
            wget -q -O "$dest" "$url"
        fi
    else
        die "curl or wget is required to download lazytailscale"
    fi
}

resolve_latest_tag() {
    latest_url="https://github.com/$REPO/releases/latest"
    if command -v curl >/dev/null 2>&1; then
        effective=$(curl -fsSLI --proto '=https' --tlsv1.2 -o /dev/null -w '%{url_effective}' "$latest_url") \
            || die "failed to resolve latest release from $latest_url"
    elif command -v wget >/dev/null 2>&1; then
        headers=$(wget -qS --https-only --max-redirect=0 -O /dev/null "$latest_url" 2>&1 || true)
        effective=$(printf '%s\n' "$headers" | awk 'tolower($1) == "location:" { sub(/\r$/, "", $2); print $2; exit }')
    else
        die "curl or wget is required to resolve the latest release"
    fi

    case "$effective" in
        */releases/tag/*) printf '%s' "${effective##*/releases/tag/}" ;;
        *) die "could not determine latest release tag (got '$effective')" ;;
    esac
}

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{ print tolower($1) }'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{ print tolower($1) }'
    else
        die "sha256sum or shasum is required to verify the download"
    fi
}

main() {
    tag="${LAZYTAILSCALE_VERSION:-}"
    install_dir="${LAZYTAILSCALE_INSTALL_DIR:-$HOME/.local/bin}"
    download_base="${LAZYTAILSCALE_DOWNLOAD_BASE:-}"

    while [ $# -gt 0 ]; do
        case "$1" in
            -v|--version)
                [ $# -ge 2 ] || die "$1 requires a value"
                tag=$2
                shift 2
                ;;
            -d|--dir)
                [ $# -ge 2 ] || die "$1 requires a value"
                install_dir=$2
                shift 2
                ;;
            -h|--help)
                usage
                exit 0
                ;;
            *)
                die "unknown argument: $1 (use --help for usage)"
                ;;
        esac
    done

    need_cmd tar
    need_cmd awk
    need_cmd mktemp

    os=$(detect_os)
    arch=$(detect_arch)

    strict_https=1
    if [ -n "$download_base" ]; then
        strict_https=0
        download_base=${download_base%/}
    else
        download_base="https://github.com/$REPO/releases/download"
    fi

    if [ -z "$tag" ]; then
        tag=$(resolve_latest_tag)
    fi

    version=${tag#v}
    tag="v$version"
    case "$version" in
        ''|-*|*..*|*[!A-Za-z0-9.+-]*)
            die "invalid release version '$tag'"
            ;;
    esac

    archive="${BIN_NAME}_${version}_${os}_${arch}.tar.gz"

    trap cleanup EXIT HUP INT TERM
    tmpdir=$(mktemp -d)

    printf 'Downloading %s %s (%s/%s)...\n' "$BIN_NAME" "$tag" "$os" "$arch"
    fetch "${download_base}/${tag}/${archive}" "$tmpdir/$archive" "$strict_https" \
        || die "failed to download ${archive}"
    fetch "${download_base}/${tag}/checksums.txt" "$tmpdir/checksums.txt" "$strict_https" \
        || die "failed to download checksums.txt"

    expected=$(awk -v file="$archive" '{ f = $2; sub(/^\*/, "", f); if (f == file) { print tolower($1); exit } }' "$tmpdir/checksums.txt")
    case "$expected" in
        ''|*[!0-9a-f]*)
            die "checksum for ${archive} not found in checksums.txt"
            ;;
    esac
    if [ "${#expected}" -ne 64 ]; then
        die "invalid SHA256 checksum for ${archive}"
    fi

    actual=$(sha256_file "$tmpdir/$archive")
    if [ "$actual" != "$expected" ]; then
        die "SHA256 mismatch for ${archive}: expected ${expected}, got ${actual}"
    fi

    tar -xzf "$tmpdir/$archive" -C "$tmpdir" "$BIN_NAME" \
        || die "failed to extract ${BIN_NAME} from ${archive}"
    if [ ! -f "$tmpdir/$BIN_NAME" ] || [ -L "$tmpdir/$BIN_NAME" ]; then
        die "extracted ${BIN_NAME} is not a regular file"
    fi

    mkdir -p "$install_dir"
    staging="$install_dir/.${BIN_NAME}.tmp.$$"
    cp "$tmpdir/$BIN_NAME" "$staging"
    chmod 755 "$staging"
    mv -f "$staging" "$install_dir/$BIN_NAME"
    staging=""

    installed_ver=$("$install_dir/$BIN_NAME" --version)
    printf 'Installed %s to %s/%s\n' "$installed_ver" "$install_dir" "$BIN_NAME"

    case ":${PATH:-}:" in
        *":$install_dir:"*) ;;
        *)
            printf '\nNote: %s is not on your PATH. Add this to your shell profile:\n' "$install_dir"
            printf '  export PATH="%s:$PATH"\n' "$install_dir"
            ;;
    esac

    if ! command -v tailscale >/dev/null 2>&1; then
        printf '\nNote: tailscale CLI was not found on PATH; install Tailscale before running %s.\n' "$BIN_NAME"
    fi
}

main "$@"
