#!/usr/bin/env bash
# Resilient Knowledge Vault — Bare-Metal Raspberry Pi / Linux Installer
# Supports offline installation from a packaged release tarball or local build.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

INSTALL_BIN_DIR="/usr/local/bin"
OPT_DIR="/opt/resilient"
CONFIG_DIR="/etc/resilient"
DATA_DIR="/var/lib/resilient"
SERVICE_USER="resilient"
SERVICE_FILE="/etc/systemd/system/vaultd.service"

if [[ "$(uname -s)" != "Linux" ]]; then
    echo "Error: scripts/install-rpi.sh targets Linux / Raspberry Pi systems." >&2
    exit 1
fi

if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
    echo "Error: please run with sudo (e.g., sudo ./scripts/install-rpi.sh)." >&2
    exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
    aarch64|arm64) GOARCH="arm64" ;;
    armv7l|armv6l) GOARCH="armv7" ;;
    x86_64)        GOARCH="amd64" ;;
    *)
        echo "Error: unsupported architecture: $ARCH" >&2
        exit 1
        ;;
esac

echo "=========================================================="
echo "   Resilient Knowledge Vault — Bare-Metal Pi Installer    "
echo "=========================================================="
echo "[*] Detected architecture: $ARCH ($GOARCH)"

# Locate binaries (either alongside unpacked tarball or in ./bin/)
locate_bin() {
    local name="$1"
    for candidate in \
        "$ROOT_DIR/${name}" \
        "$ROOT_DIR/${name}-linux-${GOARCH}" \
        "$ROOT_DIR/bin/${name}-linux-${GOARCH}" \
        "$ROOT_DIR/bin/${name}"; do
        if [[ -x "$candidate" ]]; then
            echo "$candidate"
            return 0
        fi
    done
    return 1
}

VAULTD_SRC="$(locate_bin vaultd || true)"
VAULT_SRC="$(locate_bin vault || true)"

if [[ -z "$VAULTD_SRC" || -z "$VAULT_SRC" ]]; then
    echo "Error: could not locate vaultd / vault binaries for linux-${GOARCH}." >&2
    echo "Run 'make package-rpi' on your build machine or unpack a release archive first." >&2
    exit 1
fi

WEB_DIST_SRC="$ROOT_DIR/web/dist"
if [[ ! -d "$WEB_DIST_SRC" ]]; then
    echo "Error: compiled Web UI directory not found at $WEB_DIST_SRC." >&2
    exit 1
fi

# 1. Create dedicated system user
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    echo "[*] Creating system user '$SERVICE_USER'..."
    useradd --system --no-create-home --shell /usr/sbin/nologin "$SERVICE_USER"
fi

# Add service user to hardware groups if they exist (LoRa serial + BlueZ BLE)
for grp in dialout bluetooth; do
    if getent group "$grp" >/dev/null 2>&1; then
        usermod -aG "$grp" "$SERVICE_USER"
    fi
done

# 2. Stop existing service cleanly before replacing binaries
if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet vaultd 2>/dev/null; then
    echo "[*] Stopping running vaultd service for upgrade..."
    systemctl stop vaultd
fi

# 3. Install binaries
echo "[*] Installing vaultd and vault to $INSTALL_BIN_DIR..."
install -m 0755 "$VAULTD_SRC" "$INSTALL_BIN_DIR/vaultd"
install -m 0755 "$VAULT_SRC" "$INSTALL_BIN_DIR/vault"

# 4. Install compiled Web UI assets
echo "[*] Installing Web UI assets to $OPT_DIR/web/dist..."
mkdir -p "$OPT_DIR/web"
rm -rf "$OPT_DIR/web/dist"
cp -R "$WEB_DIST_SRC" "$OPT_DIR/web/dist"
chown -R root:root "$OPT_DIR"
chmod -R a+rX "$OPT_DIR"

# 5. Prepare config and persistent data directories
echo "[*] Preparing $CONFIG_DIR and $DATA_DIR..."
mkdir -p "$CONFIG_DIR" "$DATA_DIR/cas"
chown -R "$SERVICE_USER:$SERVICE_USER" "$DATA_DIR"
chmod 0750 "$DATA_DIR"

if [[ ! -f "$CONFIG_DIR/config.yaml" ]]; then
    if [[ -f "$ROOT_DIR/deploy/config.rpi.yaml" ]]; then
        install -m 0644 "$ROOT_DIR/deploy/config.rpi.yaml" "$CONFIG_DIR/config.yaml"
    else
        "$INSTALL_BIN_DIR/vaultd" generate-config -out "$CONFIG_DIR/config.yaml"
    fi
    echo "[*] Installed default field config at $CONFIG_DIR/config.yaml"
else
    echo "[*] Preserving existing configuration at $CONFIG_DIR/config.yaml"
fi

# 6. Install and start systemd unit
if command -v systemctl >/dev/null 2>&1; then
    if [[ -f "$ROOT_DIR/deploy/vaultd.service" ]]; then
        install -m 0644 "$ROOT_DIR/deploy/vaultd.service" "$SERVICE_FILE"
    else
        echo "Error: deploy/vaultd.service not found." >&2
        exit 1
    fi
    systemctl daemon-reload
    systemctl enable vaultd
    systemctl start vaultd
    echo "[*] systemd service 'vaultd' enabled and started."
else
    echo "[!] systemctl not found; start manually with: vaultd -config $CONFIG_DIR/config.yaml"
fi

# 7. Configure UFW firewall rules if UFW is active
if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
    echo "[*] Opening Resilient Vault ports in UFW..."
    ufw allow 8080/tcp comment "Resilient Vault Web UI / API" >/dev/null || true
    ufw allow 4001/tcp comment "Resilient Vault libp2p TCP" >/dev/null || true
    ufw allow 4001/udp comment "Resilient Vault libp2p QUIC/WebRTC" >/dev/null || true
    ufw allow 5353/udp comment "Resilient Vault mDNS Discovery" >/dev/null || true
fi

LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
LAN_IP="${LAN_IP:-127.0.0.1}"

echo ""
echo "=========================================================="
echo "  INSTALLATION COMPLETE — RESILIENT NODE IS ONLINE"
echo "=========================================================="
echo "  Web UI:     http://${LAN_IP}:8080"
echo "  Config:     $CONFIG_DIR/config.yaml"
echo "  Data dir:   $DATA_DIR"
echo "  CLI / TUI:  vault -config $CONFIG_DIR/config.yaml tui"
echo "  Logs:       journalctl -u vaultd -f"
echo "=========================================================="
