package daemon

import (
	"path/filepath"
	"strings"
	"testing"

	"resilient/internal/store"
)

func TestBootstrapDefaultDataIdempotentAndCleanIDs(t *testing.T) {
	s, err := store.New(filepath.Join(t.TempDir(), "bootstrap.db"))
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	defer s.Close()

	if err := BootstrapDefaultData(s); err != nil {
		t.Fatalf("first BootstrapDefaultData failed: %v", err)
	}
	if err := BootstrapDefaultData(s); err != nil {
		t.Fatalf("second BootstrapDefaultData failed: %v", err)
	}

	cats, err := s.GetCatalogs()
	if err != nil {
		t.Fatalf("GetCatalogs failed: %v", err)
	}
	if len(cats) != 1 || cats[0].ID != "bootstrap-cat-survival" {
		t.Fatalf("expected 1 deterministic survival catalog, got %+v", cats)
	}

	bundles, err := s.GetBundlesForCatalog("bootstrap-cat-survival")
	if err != nil {
		t.Fatalf("GetBundlesForCatalog failed: %v", err)
	}
	if len(bundles) != 2 {
		t.Fatalf("expected 2 bootstrap folders, got %d", len(bundles))
	}

	for _, b := range bundles {
		files, err := s.GetFilesForBundle(b.ID)
		if err != nil {
			t.Fatalf("GetFilesForBundle(%s) failed: %v", b.ID, err)
		}
		if len(files) == 0 {
			t.Fatalf("expected bootstrap files inside bundle %s", b.ID)
		}
		for _, f := range files {
			if strings.ContainsRune(f.ID, '\x00') {
				t.Errorf("file ID contains NUL byte: %q", f.ID)
			}
			if !strings.HasSuffix(f.ID, "-0") {
				t.Errorf("expected numeric file ID suffix, got %q", f.ID)
			}
		}
	}
}

func TestDetectLocalIPv4ReturnsValidAddress(t *testing.T) {
	ip := detectLocalIPv4()
	if ip == "" || strings.Count(ip, ".") != 3 {
		t.Fatalf("expected IPv4 string, got %q", ip)
	}
}
