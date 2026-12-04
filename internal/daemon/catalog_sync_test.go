package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"

	"resilient/internal/store"
)

func TestCatalogSyncReplicatesNestedFoldersAndFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hA, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("host A failed: %v", err)
	}
	defer hA.Close()

	hB, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("host B failed: %v", err)
	}
	defer hB.Close()

	if err := hA.Connect(ctx, peer.AddrInfo{ID: hB.ID(), Addrs: hB.Addrs()}); err != nil {
		t.Fatalf("connect A->B failed: %v", err)
	}

	psA, err := pubsub.NewGossipSub(ctx, hA)
	if err != nil {
		t.Fatalf("pubsub A failed: %v", err)
	}
	psB, err := pubsub.NewGossipSub(ctx, hB)
	if err != nil {
		t.Fatalf("pubsub B failed: %v", err)
	}

	storeA, err := store.New(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatalf("store A failed: %v", err)
	}
	defer storeA.Close()

	storeB, err := store.New(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatalf("store B failed: %v", err)
	}
	defer storeB.Close()

	// Seed catalog + nested folder + nested file on Node A
	if err := BootstrapDefaultData(storeA); err != nil {
		t.Fatalf("bootstrap A failed: %v", err)
	}

	caA, err := setupCatalogAnnouncer(ctx, hA, psA, storeA)
	if err != nil {
		t.Fatalf("catalog announcer A failed: %v", err)
	}
	caB, err := setupCatalogAnnouncer(ctx, hB, psB, storeB)
	if err != nil {
		t.Fatalf("catalog announcer B failed: %v", err)
	}

	syncedCh := make(chan struct{}, 1)
	caB.SetEventPublisher(func(ev string, _ interface{}) {
		if ev == "catalog_updated" {
			select {
			case syncedCh <- struct{}{}:
			default:
			}
		}
	})

	// Retry announcing briefly while GossipSub mesh forms between A and B
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	synced := false
	for !synced {
		_ = caA.Announce("bootstrap-cat-survival")
		select {
		case <-syncedCh:
			synced = true
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("timed out waiting for catalog sync from A to B")
		}
	}

	// Verify Node B received not just the root catalog, but also its nested folders and files!
	if !storeB.HasCatalog("bootstrap-cat-survival") {
		t.Fatal("Node B missing synced catalog")
	}
	bundlesB, err := storeB.GetAllBundlesForCatalog("bootstrap-cat-survival")
	if err != nil || len(bundlesB) != 2 {
		t.Fatalf("expected 2 synced folders on Node B, got %d (err=%v)", len(bundlesB), err)
	}
	filesB, err := storeB.GetAllFilesForCatalog("bootstrap-cat-survival")
	if err != nil || len(filesB) != 2 {
		t.Fatalf("expected 2 synced nested files on Node B, got %d (err=%v)", len(filesB), err)
	}
}
