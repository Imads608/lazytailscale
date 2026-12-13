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
    rm -f -- "$work/lazytailscale" "$work/bin/lazytailscale"
    rmdir -- "$work/bin" "$work"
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
