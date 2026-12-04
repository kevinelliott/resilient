package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/libp2p/go-libp2p/core/peer"
	"resilient/internal/store"
)

const (
	rvxMagicHeader  = "---RVX-EXPORT-V1---\n"
	rvxDataMarker   = "\n---DATA-START---\n"
	rvxLengthDigits = 16
)

func (s *Server) handleInspectRVX(w http.ResponseWriter, r *http.Request) {
	setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		http.Error(w, "Valid RVX URL is required", http.StatusBadRequest)
		return
	}

	meta, _, err := fetchRVXHeader(r.Context(), req.URL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	// Check local CAS availability for each required chunk
	availableChunks := 0
	for _, h := range meta.ChunkHashes {
		if s.cas.HasChunk(h) {
			availableChunks++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"header": meta,
		"mesh_availability": map[string]interface{}{
			"total_chunks": len(meta.ChunkHashes),
			"local_chunks": availableChunks,
			"peer_chunks":  0,
		},
	})
}

// fetchRVXHeader performs tiered HTTP Range requests to parse the cleartext RVX header
// and returns the parsed header plus the exact byte offset where binary chunk data begins.
func fetchRVXHeader(ctx context.Context, rawURL string) (*RVXHeader, int64, error) {
	client := &http.Client{Timeout: 30 * time.Second}

	// Step 1: Fetch fixed-length prefix ("---RVX-EXPORT-V1---\n" + 16-byte length + "\n")
	prefixLen := len(rvxMagicHeader) + rvxLengthDigits + 1
	req1, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid URL: %w", err)
	}
	req1.Header.Set("Range", fmt.Sprintf("bytes=0-%d", prefixLen-1))

	resp1, err := client.Do(req1)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to fetch RVX header prefix: %w", err)
	}
	prefixBytes, err := io.ReadAll(io.LimitReader(resp1.Body, int64(prefixLen)))
	resp1.Body.Close()
	if err != nil || (resp1.StatusCode != http.StatusPartialContent && resp1.StatusCode != http.StatusOK) {
		return nil, 0, fmt.Errorf("remote server returned %d reading RVX prefix", resp1.StatusCode)
	}

	if !bytes.HasPrefix(prefixBytes, []byte(rvxMagicHeader)) || len(prefixBytes) < prefixLen {
		return nil, 0, fmt.Errorf("target file is not a valid RVX V1 archive")
	}

	lenStr := strings.TrimSpace(string(prefixBytes[len(rvxMagicHeader) : len(rvxMagicHeader)+rvxLengthDigits]))
	headerByteLen, err := strconv.ParseInt(lenStr, 10, 64)
	if err != nil || headerByteLen <= 0 || headerByteLen > 32*1024*1024 {
		return nil, 0, fmt.Errorf("corrupt RVX header length field: %q", lenStr)
	}

	// Step 2: Fetch exact variable-length JSON header
	headerStart := int64(prefixLen)
	headerEnd := headerStart + headerByteLen - 1

	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid URL: %w", err)
	}
	req2.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", headerStart, headerEnd))

	resp2, err := client.Do(req2)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to fetch RVX JSON manifest: %w", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusPartialContent && resp2.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("remote server returned %d reading RVX manifest", resp2.StatusCode)
	}

	var jsonBytes []byte
	if resp2.StatusCode == http.StatusPartialContent {
		jsonBytes, err = io.ReadAll(io.LimitReader(resp2.Body, headerByteLen))
	} else {
		// Server ignored Range header and sent full body from offset 0
		if _, err = io.CopyN(io.Discard, resp2.Body, headerStart); err == nil {
			jsonBytes, err = io.ReadAll(io.LimitReader(resp2.Body, headerByteLen))
		}
	}
	if err != nil {
		return nil, 0, fmt.Errorf("failed reading RVX JSON manifest: %w", err)
	}

	var meta RVXHeader
	if err := json.Unmarshal(jsonBytes, &meta); err != nil {
		return nil, 0, fmt.Errorf("invalid RVX header JSON: %w", err)
	}

	dataStartOffset := headerStart + headerByteLen + int64(len(rvxDataMarker))
	return &meta, dataStartOffset, nil
}

func (s *Server) handleExecuteRVX(w http.ResponseWriter, r *http.Request) {
	setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		URL      string    `json:"url"`
		Header   RVXHeader `json:"header"`
		Strategy string    `json:"strategy"` // http, mesh, hybrid
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Strategy == "" {
		req.Strategy = "hybrid"
	}

	// 1. Recursively reconstruct database records from header
	var newFiles []*store.File
	rawMeta, _ := json.Marshal(req.Header.Metadata)

	var ingestItems func(catalogID, parentBundleID string, items []interface{})
	ingestItems = func(catalogID, parentBundleID string, items []interface{}) {
		for _, rawItem := range items {
			item, ok := rawItem.(map[string]interface{})
			if !ok {
				continue
			}
			itemType, _ := item["type"].(string)
			if itemType == "file" {
				fileID, _ := item["file_id"].(string)
				if fileID == "" {
					fileID, _ = item["id"].(string)
				}
				title, _ := item["title"].(string)
				pathStr, _ := item["path"].(string)
				sourceURL, _ := item["source_url"].(string)
				var size int64
				if sz, ok := item["size"].(float64); ok {
					size = int64(sz)
				}
				hashBytes, _ := json.Marshal(item["chunk_hashes"])
				if string(hashBytes) == "null" {
					hashBytes = []byte("[]")
				}
				f := &store.File{
					ID:          fileID,
					CatalogID:   catalogID,
					BundleID:    parentBundleID,
					Title:       title,
					Path:        pathStr,
					Size:        size,
					ChunkHashes: string(hashBytes),
					SourceURL:   sourceURL,
				}
				if err := s.store.InsertFile(f); err != nil {
					log.Printf("[RVX Ingest] Failed to insert file %s: %v", f.ID, err)
					continue
				}
				newFiles = append(newFiles, f)
			} else {
				bundleID, _ := item["bundle_id"].(string)
				if bundleID == "" {
					bundleID, _ = item["id"].(string)
				}
				name, _ := item["name"].(string)
				desc, _ := item["description"].(string)
				if itemType == "" {
					itemType = "bundle"
				}
				b := &store.Bundle{
					ID:             bundleID,
					CatalogID:      catalogID,
					ParentBundleID: parentBundleID,
					Type:           itemType,
					Name:           name,
					Description:    desc,
					CreatedAt:      time.Now().Unix(),
				}
				if err := s.store.InsertBundle(b); err != nil {
					log.Printf("[RVX Ingest] Failed to insert bundle %s: %v", b.ID, err)
					continue
				}
				if children, ok := item["contents"].([]interface{}); ok && len(children) > 0 {
					ingestItems(catalogID, b.ID, children)
				}
			}
		}
	}

	switch req.Header.Type {
	case "catalog":
		var c store.Catalog
		if err := json.Unmarshal(rawMeta, &c); err == nil && c.ID != "" {
			_ = s.store.InsertCatalog(&c)
			ingestItems(c.ID, "", req.Header.Contents)
			s.PublishEvent("catalog_updated", &c)
		}
	case "bundle", "folder":
		var b store.Bundle
		if err := json.Unmarshal(rawMeta, &b); err == nil && b.ID != "" {
			_ = s.store.InsertBundle(&b)
			ingestItems(b.CatalogID, b.ID, req.Header.Contents)
		}
	case "file":
		var f store.File
		if err := json.Unmarshal(rawMeta, &f); err == nil && f.ID != "" {
			hashBytes, _ := json.Marshal(req.Header.ChunkHashes)
			f.ChunkHashes = string(hashBytes)
			_ = s.store.InsertFile(&f)
			newFiles = append(newFiles, &f)
		}
	}

	// 2. Execute chunk retrieval engine in background
	go func() {
		log.Printf("[RVX Ingest] Starting engine using '%s' strategy for %d chunks...", req.Strategy, len(req.Header.ChunkHashes))

		if req.Strategy == "mesh" || req.Strategy == "hybrid" {
			if s.fetcher != nil {
				dbPeers, _ := s.store.GetPeers()
				var pids []peer.ID
				for _, dbp := range dbPeers {
					if pid, err := peer.Decode(dbp.ID); err == nil && dbp.ID != "" {
						pids = append(pids, pid)
					}
				}
				if len(pids) > 0 {
					for _, nf := range newFiles {
						if err := s.fetcher.FetchFileSwarm(context.Background(), pids, nf, s.PublishEvent); err != nil {
							log.Printf("[RVX Ingest] Mesh swarm fetch for %s returned: %v", nf.ID, err)
						}
					}
				}
			}
		}

		if (req.Strategy == "http" || req.Strategy == "hybrid") && req.URL != "" {
			if err := s.ingestRVXChunksOverHTTP(context.Background(), req.URL, &req.Header); err != nil {
				log.Printf("[RVX Ingest] HTTP chunk ingestion failed: %v", err)
			}
		}
	}()

	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]string{"status": "ingestion_started"})
}

// ingestRVXChunksOverHTTP downloads any locally-missing CAS chunks from an RVX archive URL
// using exact HTTP Range byte offsets (when ChunkSizes are present in the manifest),
// cryptographically verifies each chunk's SHA-256 hash, and stores it atomically in local CAS.
func (s *Server) ingestRVXChunksOverHTTP(ctx context.Context, rawURL string, header *RVXHeader) error {
	if len(header.ChunkHashes) == 0 {
		return nil
	}

	// Re-fetch header to compute exact dataStartOffset (and obtain ChunkSizes if omitted by caller)
	remoteHeader, dataStartOffset, err := fetchRVXHeader(ctx, rawURL)
	if err != nil {
		return err
	}
	hashes := remoteHeader.ChunkHashes
	sizes := remoteHeader.ChunkSizes
	if len(hashes) == 0 {
		hashes = header.ChunkHashes
	}
	if len(sizes) != len(hashes) {
		return fmt.Errorf("RVX manifest missing chunk_sizes (%d sizes for %d chunks); cannot range-fetch", len(sizes), len(hashes))
	}

	dec, err := zstd.NewReader(nil)
	if err != nil {
		return err
	}
	defer dec.Close()

	client := &http.Client{Timeout: 60 * time.Second}
	ingestID := fmt.Sprintf("rvx-%s", header.DataHash)
	if len(ingestID) > 16 {
		ingestID = ingestID[:16]
	}

	emit := func(done int, status string) {
		s.PublishEvent("cas_chunk_progress", map[string]interface{}{
			"id":                ingestID,
			"file_id":           ingestID,
			"name":              rawURL,
			"file_name":         rawURL,
			"downloaded_chunks": done,
			"total_chunks":      len(hashes),
			"status":            status,
		})
	}

	var offset int64 = dataStartOffset
	completed := 0
	for i, h := range hashes {
		chunkLen := sizes[i]
		chunkStart := offset
		chunkEnd := offset + chunkLen - 1
		offset += chunkLen

		if s.cas.HasChunk(h) {
			completed++
			emit(completed, "downloading")
			continue
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			emit(completed, "failed")
			return err
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", chunkStart, chunkEnd))

		resp, err := client.Do(req)
		if err != nil {
			emit(completed, "failed")
			return fmt.Errorf("HTTP range fetch failed for chunk %s: %w", h, err)
		}

		var compressed []byte
		if resp.StatusCode == http.StatusPartialContent {
			compressed, err = io.ReadAll(io.LimitReader(resp.Body, chunkLen))
		} else if resp.StatusCode == http.StatusOK {
			if _, err = io.CopyN(io.Discard, resp.Body, chunkStart); err == nil {
				compressed, err = io.ReadAll(io.LimitReader(resp.Body, chunkLen))
			}
		} else {
			err = fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
		}
		resp.Body.Close()
		if err != nil {
			emit(completed, "failed")
			return fmt.Errorf("failed reading chunk %s over HTTP: %w", h, err)
		}

		plain, err := dec.DecodeAll(compressed, nil)
		if err != nil {
			emit(completed, "failed")
			return fmt.Errorf("zstd decode failed for chunk %s: %w", h, err)
		}

		sum := sha256.Sum256(plain)
		if hex.EncodeToString(sum[:]) != h {
			emit(completed, "failed")
			return fmt.Errorf("cryptographic mismatch for HTTP chunk %s", h)
		}

		if _, err := s.cas.WriteChunk(plain); err != nil {
			emit(completed, "failed")
			return fmt.Errorf("CAS write failed for chunk %s: %w", h, err)
		}

		completed++
		emit(completed, "downloading")
	}

	emit(completed, "completed")
	log.Printf("[RVX Ingest] Successfully ingested %d/%d chunks over HTTP from %s", completed, len(hashes), rawURL)
	return nil
}
