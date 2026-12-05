package daemon

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	"github.com/libp2p/go-libp2p/core/crypto"
)

// loadOrCreateIdentityKey loads a persisted libp2p Ed25519 private key from keyPath,
// or generates and atomically saves a new one (0600) so the node maintains a stable
// cryptographic Peer ID across daemon restarts and device reboots.
func loadOrCreateIdentityKey(keyPath string) (crypto.PrivKey, error) {
	if raw, err := os.ReadFile(keyPath); err == nil && len(raw) > 0 {
		priv, err := crypto.UnmarshalPrivateKey(raw)
		if err != nil {
			return nil, fmt.Errorf("failed to parse identity key %s: %w", keyPath, err)
		}
		return priv, nil
	} else if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to read identity key %s: %w", keyPath, err)
	}

	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate Ed25519 identity key: %w", err)
	}

	raw, err := crypto.MarshalPrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal identity key: %w", err)
	}

	dir := filepath.Dir(keyPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return nil, fmt.Errorf("failed to create identity key directory: %w", err)
		}
	}

	tmp, err := os.CreateTemp(dir, ".identity-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp identity key file: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return nil, err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, keyPath); err != nil {
		os.Remove(tmpPath)
		return nil, err
	}

	return priv, nil
}
