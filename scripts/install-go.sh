#!/bin/sh
# Reuse Go 1.24+ or install a verified official toolchain without root access.
set -eu

install_dir=${1:?Usage: install-go.sh INSTALL_DIRECTORY [GO_COMMAND]}
go_command=${2:-go}
version=1.27.5

supported_go() {
    command -v "$go_command" >/dev/null 2>&1 || return 1
    output=$(GOTOOLCHAIN=local "$go_command" version 2>/dev/null) || return 1
    printf '%s\n' "$output" | awk '
        $1 == "go" && $2 == "version" {
            sub(/^go/, "", $3)
            split($3, v, ".")
            if (v[1] > 1 || (v[1] == 1 && v[2] >= 24)) found=1
        }
        END { exit !found }
    '
}

if supported_go; then
    printf 'Using %s\n' "$output"
    exit 0
fi
if [ "$go_command" != go ]; then
    printf 'Configured GO command %s is unavailable or older than Go 1.24. Remove the GO override to enable automatic installation.\n' "$go_command" >&2
    exit 1
fi

case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) printf '%s\n' 'Automatic Go installation supports Linux and macOS only.' >&2; exit 1 ;;
esac
case $(uname -m) in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) printf '%s\n' 'Automatic Go installation supports amd64 and arm64 only.' >&2; exit 1 ;;
esac
# SHA-256 checksums from https://go.dev/dl/?mode=json for the pinned release.
case "$os-$arch" in
    linux-amd64) checksum=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
    linux-arm64) checksum=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
    darwin-amd64) checksum=830cfc7aa9cac957f03908131bee2a0e0e5d5b22f1596e2b5dcdd8740e1ee597 ;;
    darwin-arm64) checksum=fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0 ;;
esac

for tool in curl tar mktemp; do
    command -v "$tool" >/dev/null 2>&1 || { printf 'Required installer tool missing: %s\n' "$tool" >&2; exit 1; }
done
if command -v sha256sum >/dev/null 2>&1; then
    hash_tool=sha256sum
elif command -v shasum >/dev/null 2>&1; then
    hash_tool=shasum
else
    printf '%s\n' 'Install sha256sum or shasum to verify the Go download.' >&2
    exit 1
fi

parent=$(dirname "$install_dir")
mkdir -p "$parent"
work=$(mktemp -d "$parent/.go-install.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
archive="$work/go.tar.gz"
printf 'Installing Go %s for %s/%s into %s\n' "$version" "$os" "$arch" "$install_dir"
curl --fail --silent --show-error --location --proto '=https' --tlsv1.2 \
    --retry 3 --connect-timeout 15 --max-time 300 \
    "https://go.dev/dl/go${version}.${os}-${arch}.tar.gz" -o "$archive"
if [ "$hash_tool" = sha256sum ]; then
    actual=$(sha256sum "$archive" | awk '{print $1}')
else
    actual=$(shasum -a 256 "$archive" | awk '{print $1}')
fi
if [ "$actual" != "$checksum" ]; then
    printf '%s\n' 'Go archive checksum mismatch; installation stopped.' >&2
    exit 1
fi
tar -xzf "$archive" -C "$work"
GOTOOLCHAIN=local "$work/go/bin/go" version
# Never extract a release over an existing Go tree.
if [ -e "$install_dir" ]; then mv "$install_dir" "$work/previous-go"; fi
if ! mv "$work/go" "$install_dir"; then
    if [ -d "$work/previous-go" ]; then mv "$work/previous-go" "$install_dir"; fi
    exit 1
fi
printf 'Go installed. Make will use %s/bin/go automatically.\n' "$install_dir"
