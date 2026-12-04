package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"resilient/internal/cas"
	"resilient/internal/store"
)

const (
	CASProtocolID      = "/resilient/cas/1.0.0"
	chunkStreamTimeout = 30 * time.Second
)

type ChunkRequest struct {
	Hash string `json:"hash"`
}

type ChunkResponse struct {
	Hash  string `json:"hash"`
	Found bool   `json:"found"`
	Data  []byte `json:"data,omitempty"`
}

type ActiveDownload struct {
	FileID           string   `json:"file_id"`
	FileName         string   `json:"file_name"`
	TotalChunks      int      `json:"total_chunks"`
	DownloadedChunks int      `json:"downloaded_chunks"`
	Status           string   `json:"status"` // "downloading", "completed", "failed"
	StartTime        int64    `json:"start_time"`
	Peers            []string `json:"peers"`
}

type CASSyncManager struct {
	ctx context.Context
	h   host.Host
	cas *cas.Store

	mu              sync.RWMutex
	activeDownloads map[string]*ActiveDownload
}

func setupCASSyncManager(ctx context.Context, h host.Host, cStore *cas.Store) *CASSyncManager {
	mgr := &CASSyncManager{
		ctx:             ctx,
		h:               h,
		cas:             cStore,
		activeDownloads: make(map[string]*ActiveDownload),
	}

	h.SetStreamHandler(CASProtocolID, mgr.handleStream)
	return mgr
}

// GetActiveDownloads returns a race-free snapshot copy of active swarm downloads.
func (mgr *CASSyncManager) GetActiveDownloads() map[string]interface{} {
	mgr.mu.RLock()
	defer mgr.mu.RUnlock()
	res := make(map[string]interface{}, len(mgr.activeDownloads))
	for k, v := range mgr.activeDownloads {
		cp := *v
		if v.Peers != nil {
			cp.Peers = append([]string(nil), v.Peers...)
		}
		res[k] = cp
	}
	return res
}

// handleStream responds to incoming chunk requests from peers
func (mgr *CASSyncManager) handleStream(s network.Stream) {
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(chunkStreamTimeout))

	var req ChunkRequest
	if err := json.NewDecoder(s).Decode(&req); err != nil {
		log.Printf("Failed to read CAS chunk request: %v", err)
		return
	}

	res := ChunkResponse{Hash: req.Hash}
	data, err := mgr.cas.ReadChunk(req.Hash)
	if err == nil {
		res.Found = true
		res.Data = data
	}

	if err := json.NewEncoder(s).Encode(res); err != nil {
		log.Printf("Failed to write CAS chunk response: %v", err)
	}
}

// FetchChunk asks a specific peer for a chunk by its hash
func (mgr *CASSyncManager) FetchChunk(ctx context.Context, peerID peer.ID, hash string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, chunkStreamTimeout)
	defer cancel()

	s, err := mgr.h.NewStream(reqCtx, peerID, CASProtocolID)
	if err != nil {
		return nil, fmt.Errorf("failed to open stream to peer %s: %w", peerID, err)
	}
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(chunkStreamTimeout))

	req := ChunkRequest{Hash: hash}
	if err := json.NewEncoder(s).Encode(req); err != nil {
		return nil, fmt.Errorf("failed to send chunk request: %w", err)
	}

	var res ChunkResponse
	if err := json.NewDecoder(s).Decode(&res); err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("peer closed stream before response")
		}
		return nil, fmt.Errorf("failed to read chunk response: %w", err)
	}

	if !res.Found {
		return nil, fmt.Errorf("chunk %s not found on peer %s", hash, peerID)
	}

	return res.Data, nil
}

// FetchFile attempts to download an entire file sequentially from a given peer
func (mgr *CASSyncManager) FetchFile(ctx context.Context, peerID peer.ID, file *store.File, publish func(string, interface{})) error {
	var chunkHashes []string
	if err := json.Unmarshal([]byte(file.ChunkHashes), &chunkHashes); err != nil {
		return fmt.Errorf("invalid chunk hashes JSON: %w", err)
	}

	log.Printf("Starting download of file %s from peer %s (%d chunks)", file.ID, peerID.String(), len(chunkHashes))

	for i, hash := range chunkHashes {
		// Optimization: Check if we already have it
		if mgr.cas.HasChunk(hash) {
			continue // skip download
		}

		data, err := mgr.FetchChunk(ctx, peerID, hash)
		if err != nil {
			return fmt.Errorf("failed fetching chunk %d (%s): %w", i, hash, err)
		}

		// Validate chunk integrity cryptographically before saving
		actualHash := sha256.Sum256(data)
		actualHashStr := hex.EncodeToString(actualHash[:])
		if actualHashStr != hash {
			return fmt.Errorf("cryptographic mismatch: downloaded chunk %d hash %s does not match expected %s", i, actualHashStr, hash)
		}

		// Save chunk to CAS
		if _, err := mgr.cas.WriteChunk(data); err != nil {
			return fmt.Errorf("failed writing chunk to CAS: %w", err)
		}
	}

	log.Printf("Successfully downloaded all chunks for file %s", file.ID)
	return nil
}

// FetchFileSwarm downloads an entire file's chunks in parallel across a list of peers,
// automatically failing over to alternative peers if a peer is missing a chunk or sends invalid data.
func (mgr *CASSyncManager) FetchFileSwarm(ctx context.Context, peers []peer.ID, file *store.File, publish func(string, interface{})) error {
	var chunkHashes []string
	if err := json.Unmarshal([]byte(file.ChunkHashes), &chunkHashes); err != nil {
		return fmt.Errorf("invalid chunk hashes JSON: %w", err)
	}

	log.Printf("Starting swarm download of file %s (%d chunks) from %d peers", file.ID, len(chunkHashes), len(peers))

	if len(peers) == 0 {
		return fmt.Errorf("no peers available for swarm download")
	}

	peerStrings := make([]string, 0, len(peers))
	for _, p := range peers {
		peerStrings = append(peerStrings, p.String())
	}

	activeDL := &ActiveDownload{
		FileID:           file.ID,
		FileName:         file.Path,
		TotalChunks:      len(chunkHashes),
		DownloadedChunks: 0,
		Status:           "downloading",
		StartTime:        time.Now().Unix(),
		Peers:            peerStrings,
	}

	mgr.mu.Lock()
	mgr.activeDownloads[file.ID] = activeDL
	mgr.mu.Unlock()

	emitProgress := func() {
		if publish == nil {
			return
		}
		mgr.mu.RLock()
		payload := map[string]interface{}{
			"id":                activeDL.FileID,
			"file_id":           activeDL.FileID,
			"name":              activeDL.FileName,
			"file_name":         activeDL.FileName,
			"downloaded_chunks": activeDL.DownloadedChunks,
			"total_chunks":      activeDL.TotalChunks,
			"status":            activeDL.Status,
			"start_time":        activeDL.StartTime,
			"peers":             append([]string(nil), activeDL.Peers...),
		}
		mgr.mu.RUnlock()
		publish("cas_chunk_progress", payload)
	}

	markStatus := func(status string) {
		mgr.mu.Lock()
		activeDL.Status = status
		mgr.mu.Unlock()
		emitProgress()
	}

	if len(chunkHashes) == 0 {
		markStatus("completed")
		return nil
	}

	type chunkJob struct {
		index int
		hash  string
	}

	swarmCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan chunkJob, len(chunkHashes))
	for i, h := range chunkHashes {
		jobs <- chunkJob{index: i, hash: h}
	}
	close(jobs)

	// Cap worker concurrency to peer count (max 8 concurrent chunk workers)
	workerCount := len(peers)
	if workerCount > 8 {
		workerCount = 8
	}

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)

	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func(workerIdx int) {
			defer wg.Done()
			for j := range jobs {
				if swarmCtx.Err() != nil {
					return
				}

				if !mgr.cas.HasChunk(j.hash) {
					var (
						fetched []byte
						lastErr error
					)
					// Round-robin starting peer per chunk, failing over through every peer in the swarm
					for attempt := 0; attempt < len(peers); attempt++ {
						if swarmCtx.Err() != nil {
							return
						}
						peerID := peers[(j.index+workerIdx+attempt)%len(peers)]
						data, err := mgr.FetchChunk(swarmCtx, peerID, j.hash)
						if err != nil {
							lastErr = err
							log.Printf("Swarm failover: peer %s failed chunk %s (%v); trying next peer", peerID, j.hash, err)
							continue
						}

						actualHash := sha256.Sum256(data)
						actualHashStr := hex.EncodeToString(actualHash[:])
						if actualHashStr != j.hash {
							lastErr = fmt.Errorf("cryptographic mismatch from peer %s: got %s, expected %s", peerID, actualHashStr, j.hash)
							log.Printf("Swarm failover: %v", lastErr)
							continue
						}

						fetched = data
						break
					}

					if fetched == nil {
						errOnce.Do(func() {
							firstErr = fmt.Errorf("failed fetching chunk %s from all %d peers: %w", j.hash, len(peers), lastErr)
							cancel()
						})
						return
					}

					if _, err := mgr.cas.WriteChunk(fetched); err != nil {
						errOnce.Do(func() {
							firstErr = fmt.Errorf("failed writing chunk %s to CAS: %w", j.hash, err)
							cancel()
						})
						return
					}
				}

				mgr.mu.Lock()
				activeDL.DownloadedChunks++
				mgr.mu.Unlock()
				emitProgress()
			}
		}(w)
	}

	wg.Wait()

	if firstErr != nil {
		markStatus("failed")
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		markStatus("failed")
		return err
	}

	markStatus("completed")
	log.Printf("Successfully swarm downloaded %d chunks for file %s", len(chunkHashes), file.ID)
	return nil
}
