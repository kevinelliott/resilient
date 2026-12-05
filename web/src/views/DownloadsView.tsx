import { Terminal, Download, HardDrive, Network } from 'lucide-react';
import { useState, useEffect } from 'react';
import { CopyableID } from '../components/CopyableID';

type ActiveDownload = {
    file_id: string;
    file_name: string;
    total_chunks: number;
    downloaded_chunks: number;
    status: string; // "downloading", "completed", "failed"
    start_time: number;
    peers: string[];
    error?: string;
};

export function DownloadsView() {
    const [downloads, setDownloads] = useState<Record<string, ActiveDownload>>({});
    const [peerPopoverID, setPeerPopoverID] = useState<string | null>(null);

    const fetchDownloads = () => {
        fetch('/api/downloads')
            .then(res => res.json())
            .then(data => setDownloads(data?.transfers || {}))
            .catch(err => console.error("Failed to fetch downloads", err));
    };

    useEffect(() => {
        fetchDownloads();

        const events = new EventSource('/api/events');
        events.addEventListener('cas_chunk_progress', (e) => {
            try {
                const dl = JSON.parse(e.data);
                const fileId = dl.file_id || dl.id;
                if (!fileId) return;
                setDownloads(prev => {
                    const existing = prev[fileId] || {
                        file_id: fileId,
                        file_name: dl.file_name || dl.name || 'Virtual Payload',
                        total_chunks: 0,
                        downloaded_chunks: 0,
                        status: 'downloading',
                        start_time: dl.start_time || Math.floor(Date.now() / 1000),
                        peers: dl.peers || []
                    };
                    return {
                        ...prev,
                        [fileId]: {
                            ...existing,
                            total_chunks: dl.total_chunks !== undefined ? dl.total_chunks : existing.total_chunks,
                            downloaded_chunks: dl.downloaded_chunks !== undefined ? dl.downloaded_chunks : existing.downloaded_chunks,
                            status: dl.status || existing.status,
                            error: dl.error || existing.error
                        }
                    };
                });
            } catch {
                // Ignore malformed SSE frames
            }
        });

        return () => {
            events.close();
        };
    }, []);

    const dlArray = Object.values(downloads).sort((a, b) => b.start_time - a.start_time);

    return (
        <div className="flex flex-col h-full animate-in fade-in duration-300">
            <header className="mb-4 flex justify-between items-end border-b border-bbs-panel pb-2">
                <div>
                    <h2 className="text-2xl font-bold uppercase tracking-widest text-bbs-cyan drop-shadow-[0_0_8px_rgba(51,255,255,0.4)] flex items-center space-x-2">
                        <Terminal size={24} />
                        <span>Transfers</span>
                    </h2>
                    <p className="text-bbs-muted text-sm mt-1">HTTP Origin Ingestion</p>
                </div>
                <div className="text-xs text-bbs-muted flex items-center space-x-4">
                    <span className="flex items-center space-x-1"><div className="w-2 h-2 bg-bbs-green rounded-full shadow-[0_0_5px_var(--color-bbs-green)]" /> <span>CAS Active</span></span>
                </div>
            </header>

            <div className="flex-1 overflow-y-auto space-y-4 pr-2 custom-scrollbar">
                {dlArray.length === 0 && (
                    <div className="text-bbs-muted text-sm italic text-center mt-12 bg-black/40 p-8 border border-bbs-panel/50 rounded-sm">
                        No active transfers detected.
                    </div>
                )}

                {dlArray.map(dl => {
                    const progress = dl.total_chunks > 0 ? (dl.downloaded_chunks / dl.total_chunks) * 100 : 0;

                    let statusColor = 'text-bbs-amber';
                    let bgStatusColor = 'bg-bbs-amber';
                    if (dl.status === 'completed') {
                        statusColor = 'text-bbs-green';
                        bgStatusColor = 'bg-bbs-green';
                    } else if (dl.status === 'failed') {
                        statusColor = 'text-bbs-red';
                        bgStatusColor = 'bg-bbs-red';
                    }

                    return (
                        <div key={dl.file_id} className="border border-bbs-panel bg-bbs-surface/50 p-4 rounded-sm relative group">
                            <div className="absolute inset-0 bg-gradient-to-r from-bbs-panel/10 to-transparent pointer-events-none rounded-sm" />

                            <div className="flex justify-between items-start mb-2 relative z-10">
                                <div className="flex-1 min-w-0 pr-4">
                                    <h3 className="text-lg font-bold text-[#e0e0e0] flex items-center space-x-2 truncate hover:text-white transition-colors">
                                        <Download size={16} className={`${statusColor} shrink-0`} />
                                        <span className="truncate">{dl.file_name || 'Virtual Payload'}</span>
                                    </h3>
                                    <div className="mt-1">
                                        <CopyableID label="ID" value={dl.file_id} />
                                    </div>
                                </div>
                                <span className={`text-[10px] font-bold uppercase tracking-wider px-2 py-1 border rounded-sm bg-black ${statusColor} border-current`}>
                                    {dl.status}
                                </span>
                            </div>

                            <div className="mt-4 space-y-2 relative z-10">
                                {dl.error && (
                                    <div className="text-bbs-red text-xs mb-2 font-mono uppercase bg-red-900/20 p-2 rounded-sm border border-red-900/50">
                                        Error: {dl.error}
                                    </div>
                                )}
                                <div className="flex justify-between text-xs text-bbs-muted relative">
                                    <span className="flex items-center space-x-1">
                                        <HardDrive size={12} /> <span>Chunks: {dl.downloaded_chunks} / {dl.total_chunks > 0 ? dl.total_chunks : '?'} {dl.total_chunks > 0 && `(${Math.round((dl.downloaded_chunks / dl.total_chunks) * 100)}%)`}</span>
                                    </span>

                                    <button
                                        onClick={() => setPeerPopoverID(peerPopoverID === dl.file_id ? null : dl.file_id)}
                                        className="flex items-center space-x-1 text-bbs-cyan opacity-80 hover:opacity-100 transition-opacity bg-transparent border-none p-0 cursor-pointer"
                                    >
                                        <Network size={12} /> <span>{Array.isArray(dl.peers) ? dl.peers.length : (typeof dl.peers === 'number' ? dl.peers : 0)} Connected Nodes</span>
                                    </button>

                                    {peerPopoverID === dl.file_id && (
                                        <div className="absolute right-0 top-6 w-64 bg-black border border-bbs-cyan text-bbs-text p-3 rounded-sm z-50 shadow-[0_0_15px_var(--color-bbs-cyan-dim)]">
                                            <h4 className="border-b border-bbs-panel pb-1 mb-2 font-bold text-bbs-cyan uppercase text-[10px] tracking-wider">Active Peers</h4>
                                            <ul className="space-y-1 max-h-40 overflow-y-auto custom-scrollbar font-mono text-[10px]">
                                                {Array.isArray(dl.peers) && dl.peers.length > 0 ? (
                                                    dl.peers.map((p, i) => (
                                                        <li key={i} className="truncate text-bbs-muted hover:text-white pointer-events-none" title={p}>{p}</li>
                                                    ))
                                                ) : (
                                                    <li className="text-bbs-red italic">No peer details available.</li>
                                                )}
                                            </ul>
                                        </div>
                                    )}
                                </div>
                                <div className="w-full bg-black h-2 rounded-sm border border-bbs-panel overflow-hidden">
                                    <div
                                        className={`h-full ${bgStatusColor} transition-all duration-500 shadow-[0_0_10px_currentColor]`}
                                        style={{ width: `${progress}%` }}
                                    />
                                </div>
                            </div>
                        </div>
                    );
                })}
            </div>
        </div>
    );
}
