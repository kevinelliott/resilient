package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfigAndTemplate(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Daemon.APIHost != "127.0.0.1" {
		t.Fatalf("expected default api_host 127.0.0.1, got %q", cfg.Daemon.APIHost)
	}
	if cfg.Daemon.WebDir != "web/dist" {
		t.Fatalf("expected default web_dir web/dist, got %q", cfg.Daemon.WebDir)
	}

	tmp := t.TempDir()
	path := filepath.Join(tmp, "config.yaml")
	if err := GenerateTemplate(path); err != nil {
		t.Fatalf("GenerateTemplate failed: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load template failed: %v", err)
	}
	if loaded.Daemon.APIPort != 8080 || loaded.Daemon.P2PPort != 4001 {
		t.Fatalf("unexpected template defaults: %+v", loaded.Daemon)
	}
}

func TestLoadRaspberryPiConfig(t *testing.T) {
	rpiCfg := filepath.Join("..", "..", "deploy", "config.rpi.yaml")
	if _, err := os.Stat(rpiCfg); err != nil {
		t.Fatalf("deploy/config.rpi.yaml missing: %v", err)
	}
	cfg, err := Load(rpiCfg)
	if err != nil {
		t.Fatalf("failed to load deploy/config.rpi.yaml: %v", err)
	}
	if cfg.Daemon.APIHost != "0.0.0.0" {
		t.Errorf("expected api_host 0.0.0.0, got %q", cfg.Daemon.APIHost)
	}
	if cfg.Daemon.WebDir != "/opt/resilient/web/dist" {
		t.Errorf("expected web_dir /opt/resilient/web/dist, got %q", cfg.Daemon.WebDir)
	}
	if cfg.Daemon.Profile != "hub" {
		t.Errorf("expected profile hub, got %q", cfg.Daemon.Profile)
	}
}
