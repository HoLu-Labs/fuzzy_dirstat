#!/bin/sh
# Install the latest dirstat release binary.
#
#   curl -fsSL https://raw.githubusercontent.com/HoLu-Labs/fuzzy_dirstat/main/install.sh | sh
#
# Installs to /usr/local/bin (sudo only if needed). Override the destination
# with DIRSTAT_INSTALL_DIR.
set -eu

REPO="HoLu-Labs/fuzzy_dirstat"
INSTALL_DIR="${DIRSTAT_INSTALL_DIR:-/usr/local/bin}"

case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "error: unsupported OS $(uname -s); on Windows, download the zip from https://github.com/$REPO/releases/latest" >&2; exit 1 ;;
esac

case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) echo "error: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

url="https://github.com/$REPO/releases/latest/download/dirstat_${os}_${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "downloading $url"
curl -fsSL "$url" -o "$tmp/dirstat.tar.gz"
tar -xzf "$tmp/dirstat.tar.gz" -C "$tmp" dirstat

if [ -w "$INSTALL_DIR" ]; then
    install "$tmp/dirstat" "$INSTALL_DIR/dirstat"
else
    echo "escalating to sudo to write to $INSTALL_DIR"
    sudo install "$tmp/dirstat" "$INSTALL_DIR/dirstat"
fi

echo "installed $("$INSTALL_DIR/dirstat" --version) to $INSTALL_DIR/dirstat"
