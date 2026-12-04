package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"resilient/internal/cas"
	"resilient/internal/store"
)

func TestFetchFileSwarmFailoverAndIntegrity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Create 3 local hosts: leecher, badPeer (serves corrupt data), goodPeer (serves real chunks)
	leecherHost, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("leecher host failed: %v", err)
	}
	defer leecherHost.Close()

	badHost, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("bad host failed: %v", err)
	}
	defer badHost.Close()

	goodHost, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("good host failed: %v", err)
	}
	defer goodHost.Close()

	// Seed real chunks on goodPeer
	goodCAS, err := cas.New(filepath.Join(t.TempDir(), "good_cas"))
	if err != nil {
		t.Fatalf("good CAS failed: %v", err)
	}
	defer goodCAS.Close()

	chunks := [][]byte{
		[]byte("survival-manual-chunk-1"),
		[]byte("survival-manual-chunk-2"),
		[]byte("survival-manual-chunk-3"),
	}
	hashes := make([]string, 0, len(chunks))
	for _, c := range chunks {
		h, err := goodCAS.WriteChunk(c)
		if err != nil {
			t.Fatalf("goodCAS WriteChunk failed: %v", err)
		}
		hashes = append(hashes, h)
	}
	setupCASSyncManager(ctx, goodHost, goodCAS)

	// Register a malicious/corrupt handler on badHost that always sends tampered data
	badHost.SetStreamHandler(CASProtocolID, func(s network.Stream) {
		defer s.Close()
		var req ChunkRequest
		if err := json.NewDecoder(s).Decode(&req); err != nil {
			return
		}
		_ = json.NewEncoder(s).Encode(ChunkResponse{
			Hash:  req.Hash,
			Found: true,
			Data:  []byte("corrupted-by-bad-peer"),
		})
	})

	// Connect leecher to both peers
	for _, target := range []peer.AddrInfo{
		{ID: badHost.ID(), Addrs: badHost.Addrs()},
		{ID: goodHost.ID(), Addrs: goodHost.Addrs()},
	} {
		if err := leecherHost.Connect(ctx, target); err != nil {
			t.Fatalf("failed to connect to peer %s: %v", target.ID, err)
		}
	}

	leecherCAS, err := cas.New(filepath.Join(t.TempDir(), "leecher_cas"))
	if err != nil {
		t.Fatalf("leecher CAS failed: %v", err)
	}
	defer leecherCAS.Close()

	mgr := setupCASSyncManager(ctx, leecherHost, leecherCAS)

	hashesJSON, _ := json.Marshal(hashes)
	file := &store.File{
		ID:          "swarm-test-file",
		Path:        "handbook.pdf",
		ChunkHashes: string(hashesJSON),
	}

	var (
		mu       sync.Mutex
		statuses []string
	)
	publish := func(evType string, payload interface{}) {
		if evType != "cas_chunk_progress" {
			return
		}
		if m, ok := payload.(map[string]interface{}); ok {
			if st, ok := m["status"].(string); ok {
				mu.Lock()
				statuses = append(statuses, st)
				mu.Unlock()
			}
		}
	}

	// Put badHost first so failover to goodHost is exercised on mismatched chunks
	if err := mgr.FetchFileSwarm(ctx, []peer.ID{badHost.ID(), goodHost.ID()}, file, publish); err != nil {
		t.Fatalf("FetchFileSwarm should have succeeded via failover, got error: %v", err)
	}

	// Verify all chunks were persisted and pass integrity read
	for i, h := range hashes {
		got, err := leecherCAS.ReadChunk(h)
		if err != nil {
			t.Fatalf("leecher missing/corrupt chunk %d (%s): %v", i, h, err)
		}
		if string(got) != string(chunks[i]) {
			t.Fatalf("chunk %d content mismatch: got %q, want %q", i, string(got), string(chunks[i]))
		}
	}

	// Verify race-free snapshot reports completed
	snap := mgr.GetActiveDownloads()
	dl, ok := snap["swarm-test-file"].(ActiveDownload)
	if !ok {
		t.Fatalf("expected ActiveDownload value copy in snapshot, got %T", snap["swarm-test-file"])
	}
	if dl.Status != "completed" || dl.DownloadedChunks != len(hashes) {
		t.Fatalf("unexpected download state: %+v", dl)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(statuses) == 0 || statuses[len(statuses)-1] != "completed" {
		t.Fatalf("expected final SSE status 'completed', got %v", statuses)
	}
}
