package cas

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChunkWriteReadAndVerify(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	payload := []byte("resilient-knowledge-vault-chunk-data-" + strings.Repeat("A", 4096))
	hash, err := store.WriteChunk(payload)
	if err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}
	if len(hash) != 64 {
		t.Fatalf("expected 64-char sha256 hex hash, got %q", hash)
	}
	if !store.HasChunk(hash) {
		t.Fatalf("expected HasChunk(%s) to be true", hash)
	}

	got, err := store.ReadChunk(hash)
	if err != nil {
		t.Fatalf("ReadChunk failed: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d bytes", len(got), len(payload))
	}

	// Idempotent rewrite should return the same hash without error
	hash2, err := store.WriteChunk(payload)
	if err != nil || hash2 != hash {
		t.Fatalf("idempotent WriteChunk failed: hash2=%q err=%v", hash2, err)
	}
}

func TestReadChunkDetectsCorruption(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	hash, err := store.WriteChunk([]byte("original uncorrupted content"))
	if err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}

	// Tamper with stored chunk using valid zstd of different payload
	tampered := store.enc.EncodeAll([]byte("tampered content"), nil)
	chunkPath := filepath.Join(dir, hash[:2], hash[2:4], hash)
	if err := os.WriteFile(chunkPath, tampered, 0644); err != nil {
		t.Fatalf("failed to tamper chunk file: %v", err)
	}

	if _, err := store.ReadChunk(hash); err == nil {
		t.Fatal("expected ReadChunk to fail on tampered chunk, but got nil error")
	}
}

func TestRejectsInvalidAndPathTraversalHashes(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	badHashes := []string{
		"",
		"abc",
		"../../../../etc/passwd",
		strings.Repeat("z", 64),
		strings.Repeat("a", 63),
	}
	for _, h := range badHashes {
		if store.HasChunk(h) {
			t.Errorf("HasChunk(%q) should return false", h)
		}
		if _, err := store.ReadChunk(h); err == nil {
			t.Errorf("ReadChunk(%q) should return error", h)
		}
	}
}

func TestIngestStreamAndAssembleFile(t *testing.T) {
	dir := t.TempDir()
	store, err := New(filepath.Join(dir, "cas"))
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	// Span multiple chunks (> 1MB)
	original := bytes.Repeat([]byte("0123456789abcdef"), (ChunkSize/16)+123)
	hashes, total, err := store.IngestStream(bytes.NewReader(original))
	if err != nil {
		t.Fatalf("IngestStream failed: %v", err)
	}
	if total != int64(len(original)) {
		t.Fatalf("expected total size %d, got %d", len(original), total)
	}
	if len(hashes) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(hashes))
	}

	outPath := filepath.Join(dir, "assembled.bin")
	if err := store.AssembleFile(hashes, outPath); err != nil {
		t.Fatalf("AssembleFile failed: %v", err)
	}

	assembled, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("reading assembled file failed: %v", err)
	}
	if !bytes.Equal(assembled, original) {
		t.Fatalf("assembled content mismatch (got %d bytes, want %d)", len(assembled), len(original))
	}
}

func TestCASStats(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	count, totalBytes, err := store.Stats()
	if err != nil || count != 0 || totalBytes != 0 {
		t.Fatalf("expected empty CAS stats, got count=%d bytes=%d err=%v", count, totalBytes, err)
	}

	if _, err := store.WriteChunk([]byte("chunk-alpha-payload")); err != nil {
		t.Fatalf("WriteChunk 1 failed: %v", err)
	}
	if _, err := store.WriteChunk([]byte("chunk-beta-payload")); err != nil {
		t.Fatalf("WriteChunk 2 failed: %v", err)
	}

	count, totalBytes, err = store.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if count != 2 || totalBytes <= 0 {
		t.Fatalf("expected 2 chunks with positive bytes, got count=%d bytes=%d", count, totalBytes)
	}
}

func TestCASDeleteAndPrune(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New CAS store failed: %v", err)
	}
	defer store.Close()

	h1, err := store.WriteChunk([]byte("oldest-" + strings.Repeat("1", 4096)))
	if err != nil {
		t.Fatalf("WriteChunk 1 failed: %v", err)
	}
	h2, err := store.WriteChunk([]byte("middle-" + strings.Repeat("2", 4096)))
	if err != nil {
		t.Fatalf("WriteChunk 2 failed: %v", err)
	}
	h3, err := store.WriteChunk([]byte("newest-" + strings.Repeat("3", 4096)))
	if err != nil {
		t.Fatalf("WriteChunk 3 failed: %v", err)
	}

	// Set deterministic modTimes so h1 is oldest and h3 is newest
	now := time.Now()
	p1, _ := store.ChunkPath(h1)
	p2, _ := store.ChunkPath(h2)
	p3, _ := store.ChunkPath(h3)
	_ = os.Chtimes(p1, now.Add(-3*time.Hour), now.Add(-3*time.Hour))
	_ = os.Chtimes(p2, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(p3, now.Add(-1*time.Hour), now.Add(-1*time.Hour))

	info3, err := os.Stat(p3)
	if err != nil {
		t.Fatalf("stat p3 failed: %v", err)
	}

	// Prune down to fit only the newest chunk
	removed, freed, err := store.Prune(info3.Size())
	if err != nil {
		t.Fatalf("Prune failed: %v", err)
	}
	if removed != 2 || freed <= 0 {
		t.Fatalf("expected 2 chunks pruned, got removed=%d freed=%d", removed, freed)
	}
	if store.HasChunk(h1) || store.HasChunk(h2) || !store.HasChunk(h3) {
		t.Fatalf("expected only newest chunk h3 retained (h1=%v h2=%v h3=%v)", store.HasChunk(h1), store.HasChunk(h2), store.HasChunk(h3))
	}

	// DeleteChunk removes h3 cleanly
	if err := store.DeleteChunk(h3); err != nil {
		t.Fatalf("DeleteChunk failed: %v", err)
	}
	if store.HasChunk(h3) {
		t.Fatal("expected h3 to be deleted")
	}
}
