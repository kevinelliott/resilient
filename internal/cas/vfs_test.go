package cas

import (
	"bytes"
	"io"
	"testing"
)

func TestVirtualFileReadSeekAndCrossChunkReadAt(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("cas.New failed: %v", err)
	}
	defer store.Close()

	// Create 2.25 MB deterministic payload spanning 3 CAS chunks
	size := ChunkSize*2 + ChunkSize/4
	original := make([]byte, size)
	for i := range original {
		original[i] = byte((i*31 + 17) % 251)
	}

	hashes, total, err := store.IngestStream(bytes.NewReader(original))
	if err != nil {
		t.Fatalf("IngestStream failed: %v", err)
	}
	if len(hashes) != 3 || total != int64(size) {
		t.Fatalf("unexpected ingest result: chunks=%d total=%d", len(hashes), total)
	}

	vf := store.NewVirtualFile(hashes, total)
	defer vf.Close()

	// 1. Cross-chunk ReadAt spanning the chunk 0 -> chunk 1 boundary
	crossOff := int64(ChunkSize - 64)
	crossBuf := make([]byte, 128)
	n, err := vf.ReadAt(crossBuf, crossOff)
	if err != nil || n != 128 {
		t.Fatalf("cross-chunk ReadAt failed: n=%d err=%v", n, err)
	}
	if !bytes.Equal(crossBuf, original[crossOff:crossOff+128]) {
		t.Fatal("cross-chunk ReadAt content mismatch")
	}

	// 2. Repeated reads in same chunk should hit the in-memory cache accurately
	sameChunkBuf := make([]byte, 32)
	if _, err := vf.ReadAt(sameChunkBuf, int64(ChunkSize+10)); err != nil {
		t.Fatalf("cached ReadAt failed: %v", err)
	}
	if !bytes.Equal(sameChunkBuf, original[ChunkSize+10:ChunkSize+42]) {
		t.Fatal("cached ReadAt content mismatch")
	}

	// 3. Negative offsets must return an error, never panic
	if _, err := vf.ReadAt(sameChunkBuf, -5); err == nil {
		t.Fatal("expected error for negative ReadAt offset")
	}
	if _, err := vf.Seek(-1, io.SeekStart); err == nil {
		t.Fatal("expected error for negative Seek offset")
	}

	// 4. SeekEnd + Read to EOF
	pos, err := vf.Seek(-16, io.SeekEnd)
	if err != nil || pos != total-16 {
		t.Fatalf("SeekEnd failed: pos=%d err=%v", pos, err)
	}
	tail, err := io.ReadAll(vf)
	if err != nil {
		t.Fatalf("ReadAll tail failed: %v", err)
	}
	if !bytes.Equal(tail, original[size-16:]) {
		t.Fatal("tail content mismatch")
	}
}
