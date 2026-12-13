#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != Linux ]]; then
    echo "Release smoke tests require Linux." >&2
    exit 1
fi

case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

dist=$(cd "${1:-dist}" && pwd)
(
    cd "$dist"
    sha256sum --check checksums.txt
)

shopt -s nullglob
archives=("$dist"/lazytailscale_*_linux_"$arch".tar.gz)
if [[ ${#archives[@]} -ne 1 ]]; then
    echo "Expected exactly one Linux $arch archive in $dist." >&2
    exit 1
fi
archive=${archives[0]}
name=$(basename "$archive")
version=${name#lazytailscale_}
version=${version%_linux_"$arch".tar.gz}

work=$(mktemp -d)
cleanup() {
    rm -rf -- "$work"
}
trap cleanup EXIT
mkdir "$work/bin"

tar -tzf "$archive" LICENSE README.md assets/logo.png >/dev/null
tar -xOf "$archive" lazytailscale > "$work/lazytailscale"
install -m 755 "$work/lazytailscale" "$work/bin/lazytailscale"

# The installed binary must start without Go, Tailscale, or other tools on PATH.
actual=$(env -i HOME="$work" PATH="$work/bin" "$work/bin/lazytailscale" --version)
if [[ "$actual" != "lazytailscale $version" ]]; then
    echo "Unexpected version: $actual (wanted lazytailscale $version)" >&2
    exit 1
fi
env -i HOME="$work" PATH="$work/bin" "$work/bin/lazytailscale" --help >/dev/null 2>&1
echo "Installed and started $actual from the Linux $arch archive."

# Validate install.sh against the snapshot archive and verify checksum rejection.
repo_root=$(cd "$(dirname "$0")/.." && pwd)
sh -n "$repo_root/install.sh"

mirror="$work/mirror"
mkdir -p "$mirror/v$version" "$work/installer-bin"
cp "$archive" "$dist/checksums.txt" "$mirror/v$version/"

LAZYTAILSCALE_DOWNLOAD_BASE="file://$mirror" \
LAZYTAILSCALE_VERSION="v$version" \
LAZYTAILSCALE_INSTALL_DIR="$work/installer-bin" \
    sh "$repo_root/install.sh"

inst_actual=$(env -i HOME="$work" PATH="$work/installer-bin" "$work/installer-bin/lazytailscale" --version)
if [[ "$inst_actual" != "lazytailscale $version" ]]; then
    echo "install.sh produced unexpected version: $inst_actual (wanted lazytailscale $version)" >&2
    exit 1
fi

# Corrupt a copy of the archive and confirm install.sh refuses to install it.
corrupt_mirror="$work/corrupt"
mkdir -p "$corrupt_mirror/v$version" "$work/corrupt-bin"
cp "$archive" "$dist/checksums.txt" "$corrupt_mirror/v$version/"
printf 'corrupt' >> "$corrupt_mirror/v$version/$name"
if LAZYTAILSCALE_DOWNLOAD_BASE="file://$corrupt_mirror" \
   LAZYTAILSCALE_VERSION="v$version" \
   LAZYTAILSCALE_INSTALL_DIR="$work/corrupt-bin" \
       sh "$repo_root/install.sh" >/dev/null 2>&1; then
    echo "install.sh unexpectedly accepted a corrupted archive!" >&2
    exit 1
fi
if [[ -e "$work/corrupt-bin/lazytailscale" ]]; then
    echo "install.sh left a binary behind after checksum failure!" >&2
    exit 1
fi
echo "Verified install.sh (install + checksum rejection) for Linux $arch."
