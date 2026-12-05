package cas

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/klauspost/compress/zstd"
)

const ChunkSize = 1024 * 1024 // 1MB chunks

type Store struct {
	baseDir string
	enc     *zstd.Encoder
	dec     *zstd.Decoder
}

func New(baseDir string) (*Store, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, err
	}
	
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		return nil, err
	}
	
	dec, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}

	return &Store{
		baseDir: baseDir,
		enc:     enc,
		dec:     dec,
	}, nil
}

// Close releases underlying zstd encoder and decoder resources.
func (s *Store) Close() {
	if s.enc != nil {
		s.enc.Close()
	}
	if s.dec != nil {
		s.dec.Close()
	}
}

// isValidHash strictly validates a lowercase/hex SHA-256 hash to prevent path traversal.
func isValidHash(hashStr string) bool {
	if len(hashStr) != 64 {
		return false
	}
	for i := 0; i < len(hashStr); i++ {
		c := hashStr[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// GetStoreDir returns the underlying directory on disk where CAS objects are saved
func (s *Store) GetStoreDir() string {
	return s.baseDir
}

// ChunkPath returns the validated two-level sharded filesystem path for a CAS chunk hash.
func (s *Store) ChunkPath(hashStr string) (string, error) {
	if !isValidHash(hashStr) {
		return "", fmt.Errorf("invalid hash format")
	}
	return filepath.Join(s.baseDir, hashStr[:2], hashStr[2:4], hashStr), nil
}

// Stats walks the CAS directory and returns the count of valid stored chunks and total compressed bytes on disk.
func (s *Store) Stats() (chunkCount int, totalBytes int64, err error) {
	err = filepath.WalkDir(s.baseDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() || !isValidHash(d.Name()) {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		chunkCount++
		totalBytes += info.Size()
		return nil
	})
	return chunkCount, totalBytes, err
}

// DeleteChunk removes a single validated chunk from local CAS storage.
func (s *Store) DeleteChunk(hashStr string) error {
	p, err := s.ChunkPath(hashStr)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Prune evicts the oldest-modified CAS chunks until total compressed size on disk
// is at or below maxBytes. Returns the number of chunks removed and bytes reclaimed.
func (s *Store) Prune(maxBytes int64) (removed int, freedBytes int64, err error) {
	if maxBytes < 0 {
		return 0, 0, fmt.Errorf("maxBytes must be non-negative")
	}

	type chunkEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	var entries []chunkEntry
	var total int64

	err = filepath.WalkDir(s.baseDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !isValidHash(d.Name()) {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		entries = append(entries, chunkEntry{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if total <= maxBytes {
		return 0, 0, nil
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})

	for _, e := range entries {
		if total <= maxBytes {
			break
		}
		if rmErr := os.Remove(e.path); rmErr == nil {
			total -= e.size
			freedBytes += e.size
			removed++
		}
	}
	return removed, freedBytes, nil
}

// GetChunk mimics ReadChunk for external accessor interfaces
func (s *Store) GetChunk(hashStr string) ([]byte, error) {
	return s.ReadChunk(hashStr)
}

// WriteChunk compresses and writes a chunk of data, returning its SHA-256 hash
func (s *Store) WriteChunk(data []byte) (string, error) {
	// Compress the data
	compressed := s.enc.EncodeAll(data, make([]byte, 0, len(data)))

	// Hash the UNCOMPRESSED data to get the stable ID
	hash := sha256.Sum256(data)
	hashStr := hex.EncodeToString(hash[:])

	// Subdivide into directories to avoid too many files in one place (e.g. objects/ab/cd...)
	dirPath := filepath.Join(s.baseDir, hashStr[:2], hashStr[2:4])
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return "", err
	}

	filePath := filepath.Join(dirPath, hashStr)
	
	// Fast path: if it already exists, don't rewrite it
	if _, err := os.Stat(filePath); err == nil {
		return hashStr, nil
	}

	// Atomic write via temporary file in the same directory so power loss cannot leave a corrupt chunk
	tmpFile, err := os.CreateTemp(dirPath, hashStr+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(compressed); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		os.Remove(tmpPath)
		return "", err
	}

	return hashStr, nil
}

// HasChunk checks if a chunk already exists locally to avoid downloading it again
func (s *Store) HasChunk(hashStr string) bool {
	if !isValidHash(hashStr) {
		return false
	}
	filePath := filepath.Join(s.baseDir, hashStr[:2], hashStr[2:4], hashStr)
	_, err := os.Stat(filePath)
	return err == nil
}

// ReadChunk reads and decompresses a chunk by its hash
func (s *Store) ReadChunk(hashStr string) ([]byte, error) {
	if !isValidHash(hashStr) {
		return nil, fmt.Errorf("invalid hash format")
	}

	filePath := filepath.Join(s.baseDir, hashStr[:2], hashStr[2:4], hashStr)
	
	compressed, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	decompressed, err := s.dec.DecodeAll(compressed, nil)
	if err != nil {
		return nil, err
	}

	// Verify the hash
	actualHash := sha256.Sum256(decompressed)
	actualHashStr := hex.EncodeToString(actualHash[:])
	
	if actualHashStr != hashStr {
		return nil, fmt.Errorf("hash mismatch: expected %s, got %s", hashStr, actualHashStr)
	}

	return decompressed, nil
}

// IngestFile chunks a file from disk, stores all chunks in CAS, and returns the slice of chunk hashes
func (s *Store) IngestFile(filePath string) ([]string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}

	var hashes []string
	buf := make([]byte, ChunkSize)

	for {
		n, err := f.Read(buf)
		if n > 0 {
			h, err := s.WriteChunk(buf[:n])
			if err != nil {
				return nil, 0, err
			}
			hashes = append(hashes, h)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
	}

	return hashes, stat.Size(), nil
}

// IngestStream reads from an io.Reader, stores all chunks in CAS, and returns the slice of chunk hashes
func (s *Store) IngestStream(r io.Reader) ([]string, int64, error) {
	var hashes []string
	buf := make([]byte, ChunkSize)
	var totalSize int64

	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			h, writErr := s.WriteChunk(buf[:n])
			if writErr != nil {
				return nil, totalSize, writErr
			}
			hashes = append(hashes, h)
			totalSize += int64(n)
		}
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			break
		}
		if err != nil {
			return nil, totalSize, err
		}
	}

	return hashes, totalSize, nil
}

// AssembleFile reconstitutes a file from a list of chunk hashes
func (s *Store) AssembleFile(hashes []string, outPath string) error {
	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer out.Close()

	for _, h := range hashes {
		data, err := s.ReadChunk(h)
		if err != nil {
			return fmt.Errorf("failed to read chunk %s: %w", h, err)
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
	}

	return nil
}
