package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/network"

	"resilient/internal/store"
)

func TestDialBootstrapAndSavedPeersSkipsBlocked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hA, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("host A failed: %v", err)
	}
	defer hA.Close()

	hBootstrap, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("bootstrap host failed: %v", err)
	}
	defer hBootstrap.Close()

	hBlocked, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("blocked host failed: %v", err)
	}
	defer hBlocked.Close()

	st, err := store.New(filepath.Join(t.TempDir(), "disc.db"))
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	defer st.Close()

	// Save blocked peer into SQLite — auto-reconnect MUST NOT dial it
	blockedAddr := hBlocked.Addrs()[0].String() + "/p2p/" + hBlocked.ID().String()
	_ = st.InsertPeer(&store.Peer{
		ID:         hBlocked.ID().String(),
		Multiaddr:  blockedAddr,
		LastSeen:   time.Now().Unix(),
		TrustLevel: -1,
	})

	bootstrapAddr := hBootstrap.Addrs()[0].String() + "/p2p/" + hBootstrap.ID().String()
	count := dialBootstrapAndSavedPeers(ctx, hA, st, []string{bootstrapAddr}, nil)
	if count != 1 {
		t.Fatalf("expected 1 auto-connected peer (bootstrap only), got %d", count)
	}
	if hA.Network().Connectedness(hBootstrap.ID()) != network.Connected {
		t.Fatal("expected hA to be connected to bootstrap peer")
	}
	if hA.Network().Connectedness(hBlocked.ID()) == network.Connected {
		t.Fatal("expected blocked peer NOT to be dialed")
	}
}
