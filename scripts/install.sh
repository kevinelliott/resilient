#!/usr/bin/env bash

# Resilient Knowledge Vault - Universal Release Installer
# Downloads the latest release archive from GitHub (or a local mesh node)
# and installs vaultd, vault, and the Web UI assets.

set -euo pipefail

echo "=========================================================="
echo "      RESILIENT KNOWLEDGE VAULT INSTALLER                 "
echo "=========================================================="
echo ""

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$ARCH" in
    x86_64)        ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    armv7l|armv6l) ARCH="armv7" ;;
    *)
        echo "Error: unsupported architecture: $ARCH" >&2
        exit 1
        ;;
esac

echo "[*] Detected OS: $OS"
echo "[*] Detected Architecture: $ARCH"

REPO="${VAULT_REPO:-kevinelliott/resilient}"
ARCHIVE="resilient-${OS}-${ARCH}.tar.gz"

if [[ -n "${VAULT_NODE_HOST:-}" ]]; then
    DOWNLOAD_URL="http://${VAULT_NODE_HOST}:8080/api/download/${ARCHIVE}"
    echo "[*] Fetching archive from local mesh node: $DOWNLOAD_URL"
else
    DOWNLOAD_URL="https://github.com/${REPO}/releases/latest/download/${ARCHIVE}"
    echo "[*] Fetching release archive from GitHub: $DOWNLOAD_URL"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

curl -fsSL "$DOWNLOAD_URL" -o "$TMP_DIR/$ARCHIVE"
tar -xzf "$TMP_DIR/$ARCHIVE" -C "$TMP_DIR"

if [[ "$OS" == "linux" ]] && [[ -x "$TMP_DIR/scripts/install-rpi.sh" ]]; then
    echo "[*] Handing off to Linux / Raspberry Pi bare-metal installer..."
    sudo "$TMP_DIR/scripts/install-rpi.sh"
    exit 0
fi

# Fallback user-local installation (macOS / non-systemd Linux)
INSTALL_DIR="/usr/local/bin"
VAULT_DATA_DIR="$HOME/.resilient_vault"
mkdir -p "$VAULT_DATA_DIR/cas" "$VAULT_DATA_DIR/web"

if [[ -d "$TMP_DIR/web/dist" ]]; then
    rm -rf "$VAULT_DATA_DIR/web/dist"
    cp -R "$TMP_DIR/web/dist" "$VAULT_DATA_DIR/web/dist"
fi

VAULTD_BIN="$(find "$TMP_DIR" -maxdepth 2 -type f -name 'vaultd*' | head -n 1)"
VAULT_BIN="$(find "$TMP_DIR" -maxdepth 2 -type f -name 'vault-*' -o -name 'vault' | head -n 1)"

chmod +x "$VAULTD_BIN" "$VAULT_BIN"
sudo mv "$VAULTD_BIN" "$INSTALL_DIR/vaultd"
sudo mv "$VAULT_BIN" "$INSTALL_DIR/vault"

echo ""
echo "=========================================================="
echo "    INSTALLATION COMPLETE. WELCOME TO THE MESH.           "
echo "=========================================================="
echo ""
echo "Start daemon:"
echo "  vaultd -db $VAULT_DATA_DIR/vault.db -cas-dir $VAULT_DATA_DIR/cas -web-dir $VAULT_DATA_DIR/web/dist"
echo ""
echo "Command Line / TUI:"
echo "  vault tui"
echo ""
echo "Web UI:"
echo "  http://127.0.0.1:8080"
