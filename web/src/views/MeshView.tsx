import { Map as MapIcon, Wifi, Radio, Lock, Copy, CheckCircle2, Network, Plus, ShieldAlert } from 'lucide-react';
import { useState, useEffect, useRef } from 'react';
import ForceGraph2D, { type ForceGraphMethods, type NodeObject, type LinkObject } from 'react-force-graph-2d';

type Peer = {
    id: string;
    name?: string;
    status: string;
    latency: string;
    route: string;
    trust: string;
};

type MeshNode = NodeObject & {
    id: string;
    group: string;
    status?: string;
    name?: string;
    currentRadius?: number;
};

type MeshLink = LinkObject<MeshNode> & {
    source: string | MeshNode;
    target: string | MeshNode;
};

type MeshConfig = {
    auto_zoom_delay_secs?: number;
};

export function MeshView() {
    const [peers, setPeers] = useState<Peer[]>([]);
    const [dimensions, setDimensions] = useState({ width: 0, height: 0 });
    const [copiedId, setCopiedId] = useState<string | null>(null);
    const [hoverNode, setHoverNode] = useState<MeshNode | null>(null);
    const [selectedNode, setSelectedNode] = useState<string | null>(null);
    const [info, setInfo] = useState<{ node_id: string; node_name?: string; dial_addr?: string } | null>(null);
    const [config, setConfig] = useState<MeshConfig | null>(null);

    const fgRef = useRef<ForceGraphMethods<MeshNode, MeshLink> | undefined>(undefined);
    const lastInteractionTime = useRef<number>(0);
    const lastPeerCount = useRef<number>(0);
    const containerRef = useRef<HTMLDivElement>(null);
    const listRef = useRef<HTMLDivElement>(null);
    const itemRefs = useRef<{ [key: string]: HTMLDivElement | null }>({});

    // Manual Dial State
    const [showAddPeer, setShowAddPeer] = useState(false);
    const [peerAddress, setPeerAddress] = useState('');
    const [peerStatus, setPeerStatus] = useState<'idle' | 'connecting' | 'success' | 'error'>('idle');
    const [peerStatusMessage, setPeerStatusMessage] = useState('');

    const handleAddPeer = async (e: React.FormEvent) => {
        e.preventDefault();
        if (!peerAddress.trim()) return;
        setPeerStatus('connecting');
        setPeerStatusMessage('Dialing remote peer...');
        try {
            const res = await fetch('/api/peers/connect', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ multiaddr: peerAddress.trim() }),
            });
            if (res.ok) {
                const data = await res.json();
                setPeerStatus('success');
                setPeerStatusMessage(`Connected to ${data.peer_id || 'peer'}`);
                setPeerAddress('');
                setTimeout(() => {
                    setShowAddPeer(false);
                    setPeerStatus('idle');
                    setPeerStatusMessage('');
                }, 2000);
            } else {
                const errText = await res.text();
                setPeerStatus('error');
                setPeerStatusMessage(errText || 'Connection failed');
            }
        } catch (err: unknown) {
            setPeerStatus('error');
            setPeerStatusMessage(err instanceof Error ? err.message : 'Network error');
        }
    };

    const handleCopy = (id: string) => {
        navigator.clipboard.writeText(id);
        setCopiedId(id);
        setTimeout(() => setCopiedId(null), 2000);
    };

    const handleCycleTrust = (e: React.MouseEvent, peer: Peer) => {
        e.stopPropagation();
        // Cycle: Trusted (1) -> Blocked (-1) -> Standard (0) -> Trusted (1)
        const nextLevel = peer.trust === 'Trusted' ? -1 : peer.trust === 'Blocked' ? 0 : 1;
        fetch('/api/peers/trust', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ peer_id: peer.id, trust_level: nextLevel }),
        }).catch(err => console.error('Failed to update peer trust', err));
    };

    useEffect(() => {
        const fetchPeers = () => {
            fetch('/api/peers')
                .then(res => res.json())
                .then(data => setPeers(data || []))
                .catch(err => console.error("Failed to fetch peers", err));
        };
        fetchPeers();

        const events = new EventSource('/api/events');
        events.addEventListener('mesh_state', (e) => {
            try {
                const data = JSON.parse(e.data);
                setPeers(data || []);
            } catch {
                // Ignore malformed SSE frames
            }
        });

        fetch('/api/info')
            .then(res => res.json())
            .then(data => setInfo(data))
            .catch(err => console.error("Failed to fetch info", err));

        fetch('/api/config')
            .then(res => res.json())
            .then(data => setConfig(data))
            .catch(err => console.error("Failed to fetch config", err));

        return () => {
            events.close();
        };
    }, []);

    useEffect(() => {
        if (containerRef.current) {
            setDimensions({
                width: containerRef.current.offsetWidth,
                height: containerRef.current.offsetHeight
            });
        }
        const handleResize = () => {
            if (containerRef.current) {
                setDimensions({
                    width: containerRef.current.offsetWidth,
                    height: containerRef.current.offsetHeight
                });
            }
        };
        window.addEventListener('resize', handleResize);
        return () => window.removeEventListener('resize', handleResize);
    }, []);

    // Apply custom physics to spread nodes out and prevent label overlap
    useEffect(() => {
        if (fgRef.current) {
            const charge = fgRef.current.d3Force('charge') as { strength?: (n: number) => void } | undefined;
            charge?.strength?.(-400); // Default is -30. High negative means intense repulsion.
            const link = fgRef.current.d3Force('link') as { distance?: (n: number) => void } | undefined;
            link?.distance?.(70); // Default is 30. Increase tether distance.
        }
    }, [peers.length]);

    // Dynamic Auto-Zoom on Topology Change and Physics Drift
    useEffect(() => {
        // If a new node joins the network, FORCE the interaction timer forward.
        // D3 physics needs 5-10 seconds to physically push the new node outward to expand the bounding box.
        // If we zoomToFit immediately, we zoom into a microscopic clump before it expands.
        if (peers.length > lastPeerCount.current) {
            lastInteractionTime.current = Date.now();
        }
        lastPeerCount.current = peers.length;

        const autoZoomInterval = setInterval(() => {
            if (fgRef.current && dimensions.width > 0 && peers.length > 0) {
                // Buffer the delay slightly higher to ensure animations have absolutely settled
                const delayMs = ((config?.auto_zoom_delay_secs ?? 60) + 2) * 1000;
                if (Date.now() - lastInteractionTime.current > delayMs) {
                    fgRef.current.zoomToFit(2000, Math.min(dimensions.width, dimensions.height) * 0.15);
                }
            }
        }, 3000);

        return () => clearInterval(autoZoomInterval);
    }, [peers.length, dimensions, config]);

    const prevNodesMap = useRef<Map<string, MeshNode>>(new Map());
    const prevLinksMap = useRef<Map<string, MeshLink>>(new Map());

    // Maintain stable object and array references for ForceGraph bounds detection
    const nodesRef = useRef<MeshNode[]>([]);
    const linksRef = useRef<MeshLink[]>([]);
    const [graphDataProp, setGraphDataProp] = useState<{ nodes: MeshNode[]; links: MeshLink[] }>({ nodes: [], links: [] });

    useEffect(() => {
        let structuralChange = false;

        let selfNode = prevNodesMap.current.get("self");
        if (!selfNode) {
            selfNode = { id: "self", group: "self", currentRadius: 0 };
            prevNodesMap.current.set("self", selfNode);
            nodesRef.current.push(selfNode);
            structuralChange = true;
        }

        // Track active peer IDs to prune dead nodes
        const activeIds = new Set<string>(["self"]);

        // Add or update nodes (Mutable)
        peers.forEach(p => {
            activeIds.add(p.id);
            const existingNode = prevNodesMap.current.get(p.id);
            if (existingNode) {
                // Mutate existing object so ForceGraph picks up the changes on next repaint without a structural reset
                existingNode.status = p.status;
                if (existingNode.name !== p.name) existingNode.name = p.name;
            } else {
                const newNode: MeshNode = { id: p.id, group: "peer", status: p.status, name: p.name, currentRadius: 0 };
                prevNodesMap.current.set(p.id, newNode);
                nodesRef.current.push(newNode);
                structuralChange = true;
            }

            // Guarantee a link exists for this peer
            const existingLink = prevLinksMap.current.get(p.id);
            if (!existingLink) {
                const newLink: MeshLink = { source: "self", target: p.id };
                prevLinksMap.current.set(p.id, newLink);
                linksRef.current.push(newLink);
                structuralChange = true;
            }
        });

        // Prune stale nodes by mutating original array
        for (let i = nodesRef.current.length - 1; i >= 0; i--) {
            const n = nodesRef.current[i];
            if (!activeIds.has(n.id)) {
                nodesRef.current.splice(i, 1);
                prevNodesMap.current.delete(n.id);
                structuralChange = true;
            }
        }

        // Prune stale links by mutating original array
        for (let i = linksRef.current.length - 1; i >= 0; i--) {
            const l = linksRef.current[i];
            const targetId = typeof l.target === 'object' ? String(l.target.id) : String(l.target);
            if (!activeIds.has(targetId)) {
                linksRef.current.splice(i, 1);
                prevLinksMap.current.delete(targetId);
                structuralChange = true;
            }
        }

        // ONLY update React state if physical topology changed. 
        // Eliminates D3 reheats (twitches) on every interval tick.
        if (structuralChange) {
            setGraphDataProp({ nodes: [...nodesRef.current], links: [...linksRef.current] });
        }
    }, [peers]);

    // Format ID to first...last
    const formatId = (id: string) => {
        if (!id) return '';
        if (id === 'self') return 'Self';
        if (id.length <= 12) return id;
        return `${id.substring(0, 6)}...${id.substring(id.length - 4)}`;
    };

    const handleNodeClick = (node: MeshNode) => {
        const id = node.id === 'self' ? info?.node_id : node.id;
        if (id) {
            setSelectedNode(id);
            // Scroll to item in list
            if (itemRefs.current[id]) {
                itemRefs.current[id]?.scrollIntoView({ behavior: 'smooth', block: 'center' });
            }
        }
    };

    return (
        <div className="h-full flex flex-col pt-4 animate-in fade-in duration-300">
            <header className="mb-6 flex justify-between items-end border-b border-bbs-panel pb-2">
                <div>
                    <h2 className="text-2xl font-bold uppercase tracking-widest text-bbs-green drop-shadow-[0_0_8px_var(--color-bbs-green-dim)] flex items-center space-x-2">
                        <MapIcon size={24} />
                        <span>Mesh Topology</span>
                    </h2>
                    <p className="text-bbs-muted text-sm mt-1">Peer Discovery & Routing Visualization</p>
                </div>
                <div className="text-xs flex space-x-3 items-center">
                    {info?.dial_addr && (
                        <button
                            onClick={() => handleCopy(info.dial_addr!)}
                            className="flex items-center space-x-1 px-3 py-1 bg-black text-bbs-amber border border-bbs-amber/50 hover:bg-bbs-amber/10 hover:border-bbs-amber rounded-sm transition-colors cursor-pointer"
                            title={info.dial_addr}
                        >
                            {copiedId === info.dial_addr ? <CheckCircle2 size={14} className="text-bbs-green" /> : <Copy size={14} />}
                            <span>{copiedId === info.dial_addr ? 'Copied Dial Addr' : 'Copy My Multiaddr'}</span>
                        </button>
                    )}
                    <button
                        onClick={() => setShowAddPeer(true)}
                        className="flex items-center space-x-1 px-3 py-1 bg-black text-bbs-cyan border border-bbs-cyan/50 hover:bg-bbs-cyan/10 hover:border-bbs-cyan rounded-sm transition-colors cursor-pointer"
                    >
                        <Plus size={14} /> <span>Manually Dial Peer</span>
                    </button>
                    <span className="px-2 py-1 border border-bbs-amber text-bbs-amber bg-bbs-amber/10">DHT: Bootstrap</span>
                    <span className="px-2 py-1 border border-bbs-cyan text-bbs-cyan bg-bbs-cyan/10">mDNS: Active</span>
                </div>
            </header>

            {showAddPeer && (
                <div className="fixed inset-0 bg-black/80 backdrop-blur-sm z-50 flex items-center justify-center p-4">
                    <div className="bg-black border border-bbs-cyan w-full max-w-lg p-6 rounded-sm shadow-[0_0_30px_rgba(51,255,255,0.15)] animate-in zoom-in-95 duration-200">
                        <div className="flex justify-between items-start mb-6">
                            <h3 className="text-xl font-bold uppercase tracking-widest text-bbs-cyan drop-shadow-[0_0_8px_rgba(51,255,255,0.4)] flex items-center space-x-2">
                                <Network size={20} />
                                <span>Dial Remote Node</span>
                            </h3>
                            <button
                                onClick={() => { setShowAddPeer(false); setPeerStatus('idle'); setPeerStatusMessage(''); }}
                                className="text-bbs-muted hover:text-white bg-transparent border-none text-xl p-0 cursor-pointer"
                            >
                                ×
                            </button>
                        </div>

                        <form onSubmit={handleAddPeer} className="space-y-4">
                            {info?.dial_addr && (
                                <div className="bg-bbs-surface/60 border border-bbs-panel p-3 rounded-sm">
                                    <div className="flex items-center justify-between mb-1">
                                        <span className="text-[10px] font-bold uppercase tracking-wider text-bbs-muted">This Node&apos;s Shareable Multiaddr</span>
                                        <button
                                            type="button"
                                            onClick={() => handleCopy(info.dial_addr!)}
                                            className="text-[10px] text-bbs-amber hover:text-white flex items-center space-x-1 cursor-pointer"
                                        >
                                            {copiedId === info.dial_addr ? <CheckCircle2 size={12} className="text-bbs-green" /> : <Copy size={12} />}
                                            <span>{copiedId === info.dial_addr ? 'Copied' : 'Copy'}</span>
                                        </button>
                                    </div>
                                    <div className="font-mono text-[11px] text-bbs-cyan break-all select-all">{info.dial_addr}</div>
                                </div>
                            )}
                            <div>
                                <label className="block text-xs font-bold text-bbs-amber mb-2 uppercase tracking-wide">Peer Multiaddress</label>
                                <input
                                    type="text"
                                    value={peerAddress}
                                    onChange={e => setPeerAddress(e.target.value)}
                                    placeholder="/ip4/192.168.x.x/tcp/4001/p2p/12D3..."
                                    className="w-full bg-black border border-bbs-panel text-bbs-text p-3 font-mono text-sm focus:border-bbs-cyan focus:outline-none transition-colors"
                                    autoFocus
                                />
                                <p className="text-xs text-bbs-muted mt-2">Enter the full Libp2p Multiaddress of the remote hub to establish a direct connection and append them to the Mesh Topology map.</p>
                            </div>

                            {peerStatusMessage && (
                                <div className={`p-3 text-sm flex items-center space-x-2 border rounded-sm ${peerStatus === 'error' ? 'text-bbs-red border-bbs-red/30 bg-bbs-red/10' : peerStatus === 'success' ? 'text-bbs-green border-bbs-green/30 bg-bbs-green/10' : 'text-bbs-cyan border-bbs-cyan/30 bg-bbs-cyan/10'}`}>
                                    {peerStatus === 'error' && <ShieldAlert size={14} className="shrink-0" />}
                                    <span className="break-all">{peerStatusMessage}</span>
                                </div>
                            )}

                            <div className="pt-2 flex justify-end space-x-3">
                                <button
                                    type="button"
                                    onClick={() => { setShowAddPeer(false); setPeerStatus('idle'); setPeerStatusMessage(''); }}
                                    className="px-4 py-2 border border-bbs-panel text-bbs-muted hover:text-white hover:border-bbs-text bg-transparent transition-colors text-sm uppercase tracking-wide cursor-pointer"
                                >
                                    Cancel
                                </button>
                                <button
                                    type="submit"
                                    disabled={!peerAddress.trim() || peerStatus === 'connecting'}
                                    className="px-4 py-2 bg-bbs-cyan/10 border border-bbs-cyan text-bbs-cyan font-bold hover:bg-bbs-cyan hover:text-black transition-all text-sm uppercase tracking-wide cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                                >
                                    {peerStatus === 'connecting' ? 'Dialing...' : 'Connect'}
                                </button>
                            </div>
                        </form>
                    </div>
                </div>
            )}

            <div className="grid grid-cols-1 md:grid-cols-2 gap-4 h-[calc(100%-80px)]">
                {/* Abstract Map Area */}
                <div ref={containerRef} className="border border-bbs-panel bg-bbs-surface/40 relative overflow-hidden flex items-center justify-center min-h-[300px]">
                    {dimensions.width > 0 && (
                        <ForceGraph2D
                            ref={fgRef}
                            width={dimensions.width}
                            height={dimensions.height}
                            graphData={graphDataProp}
                            nodeAutoColorBy="group"
                            nodeRelSize={6}
                            linkColor={() => "rgba(42, 196, 171, 0.3)"} // cyan-ish lines
                            onZoom={() => lastInteractionTime.current = Date.now()}
                            onNodeDragEnd={() => lastInteractionTime.current = Date.now()}
                            onNodeHover={(node) => setHoverNode(node)}
                            onNodeClick={handleNodeClick}
                            nodeCanvasObjectMode={() => "replace"} // completely override default node drawing
                            nodeCanvasObject={(node, ctx, globalScale) => {
                                const isSelf = node.id === 'self';
                                const peerData = isSelf ? null : peers.find(p => p.id === node.id);
                                const isOffline = peerData && peerData.status === 'Offline';
                                const isSelected = node.id === selectedNode || (isSelf && selectedNode === info?.node_id);
                                const isHovered = hoverNode === node;
                                let label = formatId(node.id as string);
                                if (isSelf && info && info.node_name) {
                                    label = info.node_name;
                                } else if (peerData && peerData.name) {
                                    label = peerData.name;
                                }
                                const fontSize = 12 / globalScale;

                                // Animated Radius Pop-in/out
                                const targetRadius = isHovered ? 6 : (isSelected ? 5 : 4);
                                node.currentRadius = node.currentRadius ?? 0;
                                node.currentRadius += (targetRadius - node.currentRadius) * 0.15; // Smooth 60fps native easing interpolation
                                const r = Math.max(0.1, node.currentRadius);

                                // Node Circle
                                ctx.beginPath();
                                ctx.arc(node.x || 0, node.y || 0, r, 0, 2 * Math.PI, false);

                                if (isSelf) {
                                    ctx.fillStyle = '#2ac4ab'; // cyan
                                } else if (isOffline) {
                                    ctx.fillStyle = '#52525b'; // zinc-600 / grey
                                } else {
                                    ctx.fillStyle = '#d27d2d'; // amber
                                }
                                ctx.fill();

                                // Selection ring
                                if (isSelected) {
                                    ctx.strokeStyle = '#2ac4ab';
                                    ctx.lineWidth = 1.5;
                                    ctx.stroke();
                                }

                                // Basic Label text
                                ctx.font = `${fontSize}px Sans-Serif`;
                                ctx.textAlign = 'center';
                                ctx.textBaseline = 'middle';
                                ctx.fillStyle = isOffline ? '#71717a' : '#a1a1aa';
                                ctx.fillText(label, node.x || 0, (node.y || 0) + (isHovered ? 12 : 8));

                                // Hover Tooltip
                                if (isHovered) {
                                    const tooltipText = isSelf
                                        ? `Self: ${info?.node_id ? formatId(info.node_id) : 'Unknown'}`
                                        : `RTT: ${peerData?.latency || 'N/A'} | ${peerData?.route || 'Unknown'}`;

                                    const textWidth = ctx.measureText(tooltipText).width;
                                    const bckgDimensions = [textWidth, fontSize].map(n => n + fontSize * 0.8) as [number, number];

                                    ctx.fillStyle = 'rgba(0, 0, 0, 0.85)';
                                    ctx.fillRect((node.x || 0) - bckgDimensions[0] / 2, (node.y || 0) - bckgDimensions[1] - 8, bckgDimensions[0], bckgDimensions[1]);

                                    ctx.strokeStyle = '#2ac4ab';
                                    ctx.lineWidth = 0.5;
                                    ctx.strokeRect((node.x || 0) - bckgDimensions[0] / 2, (node.y || 0) - bckgDimensions[1] - 8, bckgDimensions[0], bckgDimensions[1]);

                                    ctx.textAlign = 'center';
                                    ctx.textBaseline = 'middle';
                                    ctx.fillStyle = '#2ac4ab';
                                    ctx.fillText(tooltipText, node.x || 0, (node.y || 0) - bckgDimensions[1] / 2 - 8);
                                }
                            }}
                            d3AlphaDecay={0.02}
                            d3VelocityDecay={0.3}
                        />
                    )}
                </div>

                {/* Peer List */}
                <div className="border border-bbs-panel bg-black flex flex-col overflow-hidden">
                    <div className="bg-bbs-panel/30 p-2 text-xs font-bold uppercase tracking-widest text-bbs-muted border-b border-bbs-panel flex justify-between">
                        <span>Known Routing Table</span>
                        <span>Count: {peers.length}</span>
                    </div>
                    <div className="p-2 space-y-2 overflow-y-auto custom-scrollbar" ref={listRef}>
                        {peers.map((p, i) => (
                            <div
                                key={i}
                                ref={el => { itemRefs.current[p.id] = el; }}
                                onClick={() => setSelectedNode(p.id)}
                                className={`p-3 border cursor-pointer transition-colors grid grid-cols-2 gap-2 text-sm ${selectedNode === p.id ? 'border-bbs-cyan bg-bbs-cyan/10' : 'border-bbs-panel/50 hover:border-bbs-green/50 hover:bg-bbs-green/5'}`}
                            >
                                <div
                                    className="col-span-2 text-bbs-text font-mono text-xs opacity-80 border-b border-bbs-panel/30 pb-1 mb-1 flex items-center justify-between cursor-pointer group hover:text-white transition-colors"
                                    onClick={() => handleCopy(p.id)}
                                    title="Click to copy full Peer ID"
                                >
                                    <span className="truncate w-10/12">
                                        {p.name ? <><span className="text-bbs-amber font-bold">{p.name}</span> <span className="opacity-50">({formatId(p.id)})</span></> : p.id}
                                    </span>
                                    <span className="text-bbs-muted group-hover:text-bbs-green transition-colors w-4 h-4 flex-shrink-0">
                                        {copiedId === p.id ? <CheckCircle2 size={14} className="text-bbs-green" /> : <Copy size={14} />}
                                    </span>
                                </div>
                                <div className="flex items-center space-x-2 text-bbs-muted">
                                    <div className={`w-1.5 h-1.5 rounded-full ${p.status === 'Active' ? 'bg-bbs-green shadow-[0_0_3px_var(--color-bbs-green)]' : 'bg-bbs-muted'}`} />
                                    <span className="uppercase text-xs">{p.status}</span>
                                </div>
                                <div className="text-right text-bbs-muted text-xs font-mono">{p.latency}</div>
                                <div className="flex items-center space-x-1 text-xs text-bbs-amber">
                                    {p.route.includes('WiFi') ? <Wifi size={10} /> : <Radio size={10} />}
                                    <span>{p.route}</span>
                                </div>
                                <div className="flex justify-end items-center space-x-1 text-xs">
                                    <button
                                        onClick={(e) => handleCycleTrust(e, p)}
                                        className={`flex items-center space-x-1 px-1.5 py-0.5 border rounded-sm transition-colors cursor-pointer ${p.trust === 'Blocked' ? 'text-bbs-red border-bbs-red/50 hover:bg-bbs-red/10' : p.trust === 'Trusted' ? 'text-bbs-green border-bbs-green/50 hover:bg-bbs-green/10' : 'text-bbs-cyan border-bbs-panel hover:border-bbs-cyan'}`}
                                        title="Click to cycle peer trust (Trusted / Blocked / Standard)"
                                    >
                                        <Lock size={10} />
                                        <span className="uppercase">{p.trust}</span>
                                    </button>
                                </div>
                            </div>
                        ))}
                    </div>
                </div>
            </div>
        </div>
    );
}
