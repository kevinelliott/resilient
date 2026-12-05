package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestPersistentIdentityKeyAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "vault.db.key")

	priv1, err := loadOrCreateIdentityKey(keyPath)
	if err != nil {
		t.Fatalf("first loadOrCreateIdentityKey failed: %v", err)
	}
	id1, err := peer.IDFromPrivateKey(priv1)
	if err != nil {
		t.Fatalf("IDFromPrivateKey 1 failed: %v", err)
	}

	// Verify 0600 file permissions
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat keyPath failed: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("expected key permissions 0600, got %04o", perm)
	}

	// Simulate daemon restart: reloading must yield the exact same Peer ID
	priv2, err := loadOrCreateIdentityKey(keyPath)
	if err != nil {
		t.Fatalf("second loadOrCreateIdentityKey failed: %v", err)
	}
	id2, err := peer.IDFromPrivateKey(priv2)
	if err != nil {
		t.Fatalf("IDFromPrivateKey 2 failed: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("Peer ID changed across restart: first=%s second=%s", id1, id2)
	}

	// Distinct key path produces a distinct Peer ID
	priv3, err := loadOrCreateIdentityKey(filepath.Join(dir, "nodeB.db.key"))
	if err != nil {
		t.Fatalf("third loadOrCreateIdentityKey failed: %v", err)
	}
	id3, _ := peer.IDFromPrivateKey(priv3)
	if id3 == id1 {
		t.Fatal("expected distinct Peer ID for distinct key file")
	}
}
