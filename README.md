# Resilient Knowledge Vault

An offline-first, decentralized knowledge vault and mesh communication node built with **Go**, **libp2p**, **pure-Go SQLite**, and **React**. Designed for resilient data storage, peer-to-peer content syncing, and local emergency communications — from laptops to bare-metal Raspberry Pi 4 field hubs.

## Architecture

- **`vaultd` (Go Daemon):** Pure-Go (`CGO_ENABLED=0` on Linux) libp2p node with mDNS local discovery, Kademlia DHT, GossipSub global chat and catalog sync, zstd-compressed SHA-256 Content Addressable Storage (CAS), `.rvx` portable vault export/hybrid import, profile-aware identity broadcasting (`hub` / `standard` / `stealth`), LoRa serial & BLE discovery bridges, and an HTTP + Server-Sent Events (`/api/events`) API.
- **`vault` (CLI & Bubble Tea TUI):** Standalone terminal client offering CLI commands (`status`, `catalogs`, `peers`, `chat`, `inspect`, `import`, `bootstrap`, `config`) and an interactive retro BBS-styled TUI (`vault tui`) wired to live SSE telemetry.
- **`web/` (React + Vite UI):** BBS-inspired Web UI with Vault Explorer, native ZIM/PDF/text viewing, SHA-256 chunk integrity verification, live ForceGraph 2D mesh topology map, Swarm Monitor, and realtime comms.

## Quick Start (Local Development)

```bash
# Build frontend and local binaries (bin/vaultd, bin/vault)
make all

# Run vet, unit tests, and frontend production build
make test

# Launch a local 2-node mesh test cluster (ports 8080 & 8081)
./scripts/run-two-nodes.sh

# Or launch the interactive TUI against a running daemon
./bin/vault tui
```

### Configuration

Generate an annotated YAML configuration file:

```bash
./bin/vaultd generate-config -out config.yaml
./bin/vaultd -config config.yaml
```

Key flags for `vaultd`:
- `-config` — Path to YAML config file
- `-db` — SQLite WAL database path (default: `vault.db`)
- `-cas-dir` — CAS chunk store directory (default: `vault_cas`)
- `-web-dir` — Compiled Web UI directory (default: `web/dist`)
- `-api-host` — HTTP bind address (`127.0.0.1` for local-only, `0.0.0.0` for LAN/hotspot)
- `-api-port` — HTTP API/UI port (default: `8080`)
- `-p2p-port` — libp2p TCP/QUIC/WebRTC port (default: `4001`)
- `-profile` — `standard`, `hub`, or `stealth`

## Bare-Metal Raspberry Pi 4 Deployment

Build a self-contained offline deployment tarball (zero internet needed on the Pi):

```bash
make package-rpi        # 64-bit Raspberry Pi OS (dist/resilient-linux-arm64.tar.gz)
make package-rpi-armv7  # 32-bit Raspberry Pi OS (dist/resilient-linux-armv7.tar.gz)
```

Copy the tarball to your Raspberry Pi, extract it, and run:

```bash
sudo ./scripts/install-rpi.sh
```

See [deploy/README-RPI.md](deploy/README-RPI.md) for full Raspberry Pi 4 field setup instructions (external USB SSD mounts, BlueZ BLE beacons, LoRa USB serial adapters, and offline Wi-Fi hotspot mode).

## Docker

```bash
docker build -t resilient-vault .
docker run -d --name vaultd \
  -p 8080:8080 -p 4001:4001/tcp -p 4001:4001/udp \
  -v resilient_data:/app/data \
  resilient-vault
```
