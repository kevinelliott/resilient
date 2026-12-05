import { Monitor, Cpu, Terminal, Download, Copy, CheckCircle2, ExternalLink } from 'lucide-react';
import { useState } from 'react';

const RELEASES_URL = 'https://github.com/kevinelliott/resilient/releases/latest';
const RAW_INSTALL_URL = 'https://raw.githubusercontent.com/kevinelliott/resilient/main/scripts/install.sh';

export function InstallView() {
    const [copiedKey, setCopiedKey] = useState<string | null>(null);

    const copyCommand = (key: string, text: string) => {
        navigator.clipboard.writeText(text);
        setCopiedKey(key);
        setTimeout(() => setCopiedKey(null), 2000);
    };

    const universalCmd = `curl -fsSL ${RAW_INSTALL_URL} | bash`;
    const rpiBuildCmd = 'make package-rpi && scp dist/resilient-linux-arm64.tar.gz pi@raspberrypi.local:/tmp/';
    const rpiInstallCmd = 'mkdir -p /tmp/resilient && tar -xzf /tmp/resilient-linux-arm64.tar.gz -C /tmp/resilient && sudo /tmp/resilient/scripts/install-rpi.sh';

    return (
        <div className="flex flex-col h-full animate-in fade-in duration-300">
            <header className="mb-6 flex justify-between items-end border-b border-bbs-panel pb-2">
                <div>
                    <h2 className="text-2xl font-bold uppercase tracking-widest text-bbs-cyan drop-shadow-[0_0_8px_var(--color-bbs-cyan-dim)] flex items-center space-x-3">
                        <Download size={28} />
                        <span>Install Node</span>
                    </h2>
                    <p className="text-bbs-muted text-sm mt-1">Deploy Static Binaries, Raspberry Pi 4 Hubs & CLI/TUI Clients</p>
                </div>
                <a
                    href={RELEASES_URL}
                    target="_blank"
                    rel="noreferrer"
                    className="bbs-button-cyan text-xs flex items-center space-x-2"
                >
                    <span>GitHub Releases</span>
                    <ExternalLink size={14} />
                </a>
            </header>

            <div className="flex-1 overflow-y-auto space-y-6 pr-4 custom-scrollbar pb-8">

                {/* Release Archives */}
                <section className="border border-bbs-panel bg-bbs-surface/30 p-4 rounded-sm">
                    <div className="flex items-center space-x-2 mb-4 border-b border-bbs-panel pb-2">
                        <Monitor className="text-bbs-cyan" size={18} />
                        <h3 className="text-lg font-bold text-bbs-cyan uppercase tracking-wider">Precompiled Release Archives</h3>
                    </div>

                    <p className="text-sm text-bbs-muted mb-4 leading-relaxed">
                        Every release archive bundles static <code className="text-bbs-text">vaultd</code> + <code className="text-bbs-text">vault</code> binaries alongside the compiled Web UI (<code className="text-bbs-text">web/dist</code>). Zero CGO or SQLite system libraries required on Linux.
                    </p>

                    <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                        <a
                            href={`${RELEASES_URL}/download/resilient-darwin-arm64.tar.gz`}
                            target="_blank"
                            rel="noreferrer"
                            className="flex flex-col items-start p-4 border border-bbs-panel hover:border-bbs-cyan transition-colors group"
                        >
                            <span className="font-bold text-[#e0e0e0] group-hover:text-bbs-cyan uppercase mb-1">macOS (Apple Silicon)</span>
                            <span className="text-xs text-bbs-muted font-mono">resilient-darwin-arm64.tar.gz</span>
                        </a>
                        <a
                            href={`${RELEASES_URL}/download/resilient-linux-amd64.tar.gz`}
                            target="_blank"
                            rel="noreferrer"
                            className="flex flex-col items-start p-4 border border-bbs-panel hover:border-bbs-cyan transition-colors group"
                        >
                            <span className="font-bold text-[#e0e0e0] group-hover:text-bbs-cyan uppercase mb-1">Linux (x86_64)</span>
                            <span className="text-xs text-bbs-muted font-mono">resilient-linux-amd64.tar.gz</span>
                        </a>
                        <a
                            href={`${RELEASES_URL}/download/resilient-windows-amd64.tar.gz`}
                            target="_blank"
                            rel="noreferrer"
                            className="flex flex-col items-start p-4 border border-bbs-panel hover:border-bbs-cyan transition-colors group"
                        >
                            <span className="font-bold text-[#e0e0e0] group-hover:text-bbs-cyan uppercase mb-1">Windows (x64)</span>
                            <span className="text-xs text-bbs-muted font-mono">resilient-windows-amd64.tar.gz</span>
                        </a>
                    </div>
                </section>

                {/* Raspberry Pi 4 Bare-Metal */}
                <section className="border border-bbs-panel bg-bbs-surface/30 p-4 rounded-sm relative overflow-hidden">
                    <div className="absolute top-0 right-0 bg-bbs-amber text-black text-[10px] font-bold px-2 py-1 uppercase tracking-widest rounded-bl-sm z-10">Field Ready</div>
                    <div className="flex items-center space-x-2 mb-4 border-b border-bbs-panel pb-2">
                        <Cpu className="text-bbs-amber" size={18} />
                        <h3 className="text-lg font-bold text-bbs-amber uppercase tracking-wider">Raspberry Pi 4 / ARM64 Bare-Metal Hub</h3>
                    </div>

                    <p className="text-sm text-bbs-muted mb-4 leading-relaxed">
                        Supports fully air-gapped field installation with a hardened <code className="text-bbs-text">systemd</code> service, dedicated <code className="text-bbs-text">resilient</code> user, LoRa serial (<code className="text-bbs-text">dialout</code>), and BlueZ BLE (<code className="text-bbs-text">bluetooth</code>) group permissions.
                    </p>

                    <div className="space-y-3">
                        <div>
                            <div className="text-xs uppercase text-bbs-muted mb-1">1. Build & copy offline ARM64 bundle (on workstation)</div>
                            <div
                                onClick={() => copyCommand('rpi-build', rpiBuildCmd)}
                                className="bg-black border border-bbs-panel hover:border-bbs-amber p-3 rounded-sm font-mono text-bbs-amber text-xs flex justify-between items-center cursor-pointer transition-colors"
                            >
                                <span className="truncate pr-2">$ {rpiBuildCmd}</span>
                                {copiedKey === 'rpi-build' ? <CheckCircle2 size={14} className="text-bbs-green shrink-0" /> : <Copy size={14} className="opacity-60 shrink-0" />}
                            </div>
                        </div>

                        <div>
                            <div className="text-xs uppercase text-bbs-muted mb-1">2. Install & start systemd service (on Raspberry Pi)</div>
                            <div
                                onClick={() => copyCommand('rpi-install', rpiInstallCmd)}
                                className="bg-black border border-bbs-panel hover:border-bbs-amber p-3 rounded-sm font-mono text-bbs-amber text-xs flex justify-between items-center cursor-pointer transition-colors"
                            >
                                <span className="truncate pr-2">$ {rpiInstallCmd}</span>
                                {copiedKey === 'rpi-install' ? <CheckCircle2 size={14} className="text-bbs-green shrink-0" /> : <Copy size={14} className="opacity-60 shrink-0" />}
                            </div>
                        </div>
                    </div>
                </section>

                {/* Universal Script */}
                <section className="border border-bbs-panel bg-bbs-surface/30 p-4 rounded-sm">
                    <div className="flex items-center space-x-2 mb-4 border-b border-bbs-panel pb-2">
                        <Terminal className="text-bbs-green" size={18} />
                        <h3 className="text-lg font-bold text-bbs-green uppercase tracking-wider">Universal Quick Installer</h3>
                    </div>

                    <p className="text-sm text-bbs-muted mb-4 leading-relaxed">
                        Auto-detects OS/architecture (<code className="text-bbs-text">amd64</code>, <code className="text-bbs-text">arm64</code>, <code className="text-bbs-text">armv7</code>), downloads the latest release archive, and registers <code className="text-bbs-text">vaultd.service</code> on systemd Linux hosts.
                    </p>

                    <div
                        onClick={() => copyCommand('universal', universalCmd)}
                        className="bg-black border border-bbs-panel hover:border-bbs-green p-3 rounded-sm font-mono text-bbs-green text-xs flex justify-between items-center cursor-pointer transition-colors"
                    >
                        <span className="truncate pr-2">$ {universalCmd}</span>
                        {copiedKey === 'universal' ? <CheckCircle2 size={14} className="text-bbs-green shrink-0" /> : <Copy size={14} className="opacity-60 shrink-0" />}
                    </div>
                </section>

            </div>
        </div>
    );
}
