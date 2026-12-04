# Bare-Metal Deployment Guide (Raspberry Pi 4 / Linux ARM64)

This guide covers building, packaging, and deploying **Resilient Knowledge Vault** (`vaultd` + `vault` CLI/TUI + Web UI) onto a bare-metal **Raspberry Pi 4** running Raspberry Pi OS (64-bit recommended; 32-bit ARMv7 also supported) or Debian/Ubuntu Linux.

Because `vaultd` uses pure-Go SQLite (`modernc.org/sqlite`), builds are **100% static (`CGO_ENABLED=0`)** with zero C toolchain dependencies required on the Pi.

---

## 1. Cross-Compile & Package on Your Workstation

From the repository root on macOS or Linux:

```bash
# Build Web UI + static linux/arm64 binaries + self-contained field tarball
make package-rpi
```

This creates `dist/resilient-linux-arm64.tar.gz`, which contains everything needed for a **fully offline installation** (no internet access required on the Pi):
- `vaultd` and `vault` (static ARM64 binaries)
- `web/dist/` (precompiled React Web UI)
- `deploy/vaultd.service` (hardened systemd service)
- `deploy/config.rpi.yaml` (field-ready Hub configuration)
- `scripts/install-rpi.sh` (idempotent installer)

> **32-bit Raspberry Pi OS (`armv7l`):** Run `make package-rpi-armv7` to produce `dist/resilient-linux-armv7.tar.gz`.

---

## 2. Transfer & Install on the Raspberry Pi 4

Copy the tarball over SSH (or via USB flash drive for air-gapped deployments):

```bash
scp dist/resilient-linux-arm64.tar.gz pi@raspberrypi.local:/tmp/
```

On the Raspberry Pi:

```bash
mkdir -p /tmp/resilient-pkg
tar -xzf /tmp/resilient-pkg/../resilient-linux-arm64.tar.gz -C /tmp/resilient-pkg
cd /tmp/resilient-pkg
sudo ./scripts/install-rpi.sh
```

The installer will:
1. Create a dedicated `resilient` system user (added to `dialout` and `bluetooth` groups for LoRa USB serial and BLE support).
2. Install `vaultd` and `vault` into `/usr/local/bin/`.
3. Install the Web UI bundle into `/opt/resilient/web/dist/`.
4. Write `/etc/resilient/config.yaml` (existing configs are preserved on upgrades).
5. Create `/var/lib/resilient/cas` owned by `resilient:resilient`.
6. Install, enable, and start `vaultd.service` via `systemd`.
7. Open required ports in `ufw` automatically if UFW is active (`8080/tcp`, `4001/tcp`, `4001/udp`, `5353/udp`).

---

## 3. Verify Operation

```bash
# Check systemd service status and live logs
sudo systemctl status vaultd
journalctl -u vaultd -f

# Query local daemon via CLI or launch interactive TUI
vault -config /etc/resilient/config.yaml status
vault -config /etc/resilient/config.yaml peers
vault -config /etc/resilient/config.yaml tui
```

Open the Web UI from any device on the same LAN or Wi-Fi hotspot:
```text
http://<raspberry-pi-ip>:8080
```

---

## 4. Field Storage & Hardware Tips

### External USB SSD for Large Offline Archives (Wikipedia ZIMs, Manuals)
SD cards wear out under heavy CAS writes and have limited space. To store vault data on an external USB SSD mounted at `/mnt/vault-ssd`:

```bash
sudo mkdir -p /mnt/vault-ssd/resilient/cas
sudo chown -R resilient:resilient /mnt/vault-ssd/resilient
```

Update `/etc/resilient/config.yaml`:
```yaml
daemon:
  db_path: "/mnt/vault-ssd/resilient/vault.db"
  cas_dir: "/mnt/vault-ssd/resilient/cas"
```

Add `/mnt/vault-ssd/resilient` to `ReadWritePaths` via a systemd drop-in:
```bash
sudo systemctl edit vaultd
```
```ini
[Service]
ReadWritePaths=/var/lib/resilient /mnt/vault-ssd/resilient
```
Then restart: `sudo systemctl restart vaultd`.

### Bluetooth LE Discovery Beacon (BlueZ)
On Raspberry Pi OS, ensure Bluetooth is unblocked and running:
```bash
sudo rfkill unblock bluetooth
sudo systemctl enable --now bluetooth
```

### LoRa Serial Radio Bridge
Plug in your USB LoRa transceiver (e.g. `/dev/ttyUSB0`). Because the `resilient` user is added to the `dialout` group, `vaultd` can open the serial device without running as root. Configure the port and baud rate in the Web UI under **Config**.

### Offline Wi-Fi Access Point (Optional)
For completely off-grid field deployments where no router exists, enable a local hotspot on the Pi using NetworkManager (`nmcli`):
```bash
sudo nmcli device wifi hotspot ifname wlan0 ssid "Resilient-Vault" password "vaultnet"
```
Connected clients can then access the Web UI directly at `http://10.42.0.1:8080`.
