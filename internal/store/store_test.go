package store

import (
	"path/filepath"
	"testing"
)

func TestStoreCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_vault.db")
	s, err := New(dbPath)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	defer s.Close()

	// Config default + persistence
	cfg, err := s.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig default failed: %v", err)
	}
	if cfg.NodeProfile != "hub" {
		t.Fatalf("expected default NodeProfile hub, got %q", cfg.NodeProfile)
	}
	cfg.NodeName = "Field-Pi-01"
	cfg.NodeProfile = "standard"
	cfg.BleEnabled = false
	if err := s.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	loadedCfg, err := s.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig after save failed: %v", err)
	}
	if loadedCfg.NodeName != "Field-Pi-01" || loadedCfg.NodeProfile != "standard" || loadedCfg.BleEnabled {
		t.Fatalf("unexpected persisted config: %+v", loadedCfg)
	}

	// Catalog -> Folder -> File hierarchy
	cat := &Catalog{
		ID:          "cat-1",
		Name:        "Field Manuals",
		Description: "Offline guides",
		RootHash:    "root-abc",
		CreatedAt:   1700000000,
	}
	if err := s.InsertCatalog(cat); err != nil {
		t.Fatalf("InsertCatalog failed: %v", err)
	}
	if !s.HasCatalog("cat-1") {
		t.Fatal("expected HasCatalog(cat-1) to be true")
	}

	folder := &Bundle{
		ID:        "folder-1",
		CatalogID: "cat-1",
		Type:      "folder",
		Name:      "Medical",
		CreatedAt: 1700000001,
	}
	if err := s.InsertBundle(folder); err != nil {
		t.Fatalf("InsertBundle failed: %v", err)
	}
	bundles, err := s.GetBundlesForCatalog("cat-1")
	if err != nil || len(bundles) != 1 || bundles[0].Type != "folder" {
		t.Fatalf("GetBundlesForCatalog mismatch: bundles=%+v err=%v", bundles, err)
	}

	file := &File{
		ID:          "file-1",
		CatalogID:   "cat-1",
		BundleID:    "folder-1",
		Title:       "First Aid Handbook",
		Path:        "first_aid.pdf",
		Size:        1024,
		ChunkHashes: `["abc"]`,
		SourceURL:   "https://example.invalid/first_aid.pdf",
	}
	if err := s.InsertFile(file); err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}
	gotFile, err := s.GetFileByID("file-1")
	if err != nil {
		t.Fatalf("GetFileByID failed: %v", err)
	}
	if gotFile.Title != "First Aid Handbook" || gotFile.SourceURL != file.SourceURL {
		t.Fatalf("unexpected file record: %+v", gotFile)
	}

	// Peer insert + name update preservation
	if err := s.InsertPeer(&Peer{
		ID:         "12D3KooWTestPeer",
		Multiaddr:  "/ip4/192.168.1.10/tcp/4001",
		LastSeen:   1700000005,
		TrustLevel: 1,
		Name:       "Alpha-Relay",
	}); err != nil {
		t.Fatalf("InsertPeer failed: %v", err)
	}
	// Re-inserting with empty name should preserve existing name
	if err := s.InsertPeer(&Peer{
		ID:        "12D3KooWTestPeer",
		Multiaddr: "/ip4/192.168.1.10/tcp/4001",
		LastSeen:  1700000010,
	}); err != nil {
		t.Fatalf("InsertPeer update failed: %v", err)
	}
	peers, err := s.GetPeers()
	if err != nil || len(peers) != 1 || peers[0].Name != "Alpha-Relay" {
		t.Fatalf("expected peer name preserved, got peers=%+v err=%v", peers, err)
	}

	// Social messages
	if err := s.InsertSocialMessage(&SocialMessage{
		ID:          "msg-1",
		Topic:       "/resilient/chat/global",
		AuthorID:    "12D3KooWTestPeer",
		Content:     "mesh check-in",
		RefTargetID: "file-1",
		CreatedAt:   1700000020,
	}); err != nil {
		t.Fatalf("InsertSocialMessage failed: %v", err)
	}
	msgs, err := s.GetSocialMessages("/resilient/chat/global", 10)
	if err != nil || len(msgs) != 1 || msgs[0].Content != "mesh check-in" {
		t.Fatalf("GetSocialMessages mismatch: msgs=%+v err=%v", msgs, err)
	}
	refMsgs, err := s.GetSocialMessagesByRef("file-1", 10)
	if err != nil || len(refMsgs) != 1 {
		t.Fatalf("GetSocialMessagesByRef mismatch: refMsgs=%+v err=%v", refMsgs, err)
	}
}
