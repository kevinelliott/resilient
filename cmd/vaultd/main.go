package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"resilient/internal/api"
	"resilient/internal/config"
	"resilient/internal/daemon"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "inspect":
			inspectCmd := flag.NewFlagSet("inspect", flag.ExitOnError)
			cfgFile := inspectCmd.String("config", "", "Path to a YAML configuration file")
			apiOverride := inspectCmd.String("api-url", "", "Override the Daemon API URL")
			inspectCmd.Parse(os.Args[2:])
			if inspectCmd.NArg() < 1 {
				fmt.Println("Usage: vaultd inspect [--api-url=http://127.0.0.1:8080] <url>")
				os.Exit(1)
			}
			runInspectClient(resolveClientAPIURL(*cfgFile, *apiOverride), inspectCmd.Arg(0))
			return
		case "import":
			importCmd := flag.NewFlagSet("import", flag.ExitOnError)
			cfgFile := importCmd.String("config", "", "Path to a YAML configuration file")
			apiOverride := importCmd.String("api-url", "", "Override the Daemon API URL")
			strategy := importCmd.String("strategy", "hybrid", "Download strategy: http, mesh, hybrid")
			importCmd.Parse(os.Args[2:])
			if importCmd.NArg() < 1 {
				fmt.Println("Usage: vaultd import [--strategy=hybrid|mesh|http] [--api-url=http://127.0.0.1:8080] <url>")
				os.Exit(1)
			}
			runImportClient(resolveClientAPIURL(*cfgFile, *apiOverride), importCmd.Arg(0), *strategy)
			return
		case "generate-config":
			generateCmd := flag.NewFlagSet("generate-config", flag.ExitOnError)
			outPath := generateCmd.String("out", "config.yaml", "Output path for the generated configuration file")
			generateCmd.Parse(os.Args[2:])

			if err := config.GenerateTemplate(*outPath); err != nil {
				fmt.Printf("Failed to generate config: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("Successfully generated annotated configuration at: %s\n", *outPath)
			return
		}
	}

	// Default: Start Daemon
	configPath := flag.String("config", "", "Path to a YAML configuration file")
	dbPath := flag.String("db", "", "Path to the local SQLite database")
	casDir := flag.String("cas-dir", "", "Path to the CAS storage directory")
	webDir := flag.String("web-dir", "", "Path to the compiled Web UI directory")
	apiHost := flag.String("api-host", "", "Host/interface for the HTTP API (e.g. 127.0.0.1 or 0.0.0.0)")
	apiPort := flag.Int("api-port", 0, "Port for the local HTTP API")
	p2pPort := flag.Int("p2p-port", 0, "Port for libp2p networking")
	profile := flag.String("profile", "", "Node profile: standard, hub, or stealth")
	flag.Parse()

	// Load Configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Configuration error: %v", err)
	}

	// Override config with any explicitly provided CLI flags
	if *dbPath != "" {
		cfg.Daemon.DBPath = *dbPath
	}
	if *casDir != "" {
		cfg.Daemon.CASDir = *casDir
	}
	if *webDir != "" {
		cfg.Daemon.WebDir = *webDir
	}
	if *apiHost != "" {
		cfg.Daemon.APIHost = *apiHost
	}
	if *apiPort != 0 {
		cfg.Daemon.APIPort = *apiPort
	}
	if *p2pPort != 0 {
		cfg.Daemon.P2PPort = *p2pPort
	}
	if *profile != "" {
		cfg.Daemon.Profile = *profile
	}

	log.Println("Starting vaultd...")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initialize the daemon
	d, err := daemon.New(ctx, &daemon.Config{
		DBPath:         cfg.Daemon.DBPath,
		CASDir:         cfg.Daemon.CASDir,
		WebDir:         cfg.Daemon.WebDir,
		APIHost:        cfg.Daemon.APIHost,
		APIPort:        cfg.Daemon.APIPort,
		P2PPort:        cfg.Daemon.P2PPort,
		Profile:        cfg.Daemon.Profile,
		BootstrapPeers: cfg.Daemon.BootstrapPeers,
	})
	if err != nil {
		log.Fatalf("Failed to initialize daemon: %v", err)
	}

	// Start the daemon
	if err := d.Start(); err != nil {
		log.Fatalf("Failed to start daemon: %v", err)
	}

	// Wait for termination signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down vaultd...")
	if err := d.Stop(); err != nil {
		log.Printf("Error during shutdown: %v", err)
	}
	log.Println("Shutdown complete.")
}

func resolveClientAPIURL(configPath, apiOverride string) string {
	cfg, err := config.Load(configPath)
	if err != nil {
		log.Fatalf("Configuration error: %v", err)
	}
	if apiOverride != "" {
		return apiOverride
	}
	return cfg.Client.APIUrl
}

func runInspectClient(apiBase string, url string) {
	fmt.Printf("Inspecting RVX: %s\n", url)
	payload, _ := json.Marshal(map[string]string{"url": url})
	resp, err := http.Post(apiBase+"/api/inspect", "application/json", bytes.NewBuffer(payload))
	if err != nil {
		log.Fatalf("Failed to connect to vaultd daemon at %s: %v", apiBase, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Fatalf("Inspection failed: %s", string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		log.Fatalf("Invalid inspect response: %v", err)
	}

	header, ok := result["header"].(map[string]interface{})
	if !ok {
		log.Fatalf("Unexpected inspect response: missing header")
	}
	mesh, ok := result["mesh_availability"].(map[string]interface{})
	if !ok {
		log.Fatalf("Unexpected inspect response: missing mesh_availability")
	}

	fmt.Printf("\n--- RVX METADATA ---\n")
	fmt.Printf("Type:  .%s\n", header["type"])

	if metaData, ok := header["metadata"].(map[string]interface{}); ok {
		if title, ok := metaData["title"]; ok {
			fmt.Printf("Title: %v\n", title)
		} else if name, ok := metaData["name"]; ok {
			fmt.Printf("Name:  %v\n", name)
		}
	}

	fmt.Printf("\n--- MESH AVAILABILITY ---\n")
	fmt.Printf("Total Chunks Required: %v\n", mesh["total_chunks"])
	fmt.Printf("Local Chunks:          %v\n", mesh["local_chunks"])
	fmt.Printf("Mesh Peer Chunks:      %v\n", mesh["peer_chunks"])
	fmt.Printf("\nReady to import. Run 'vaultd import %s' to begin.\n", url)
}

func runImportClient(apiBase string, url string, strategy string) {
	fmt.Printf("Starting RVX Import (%s mode)...\n", strategy)

	// 1. Inspect first to get header
	payload, _ := json.Marshal(map[string]string{"url": url})
	resp, err := http.Post(apiBase+"/api/inspect", "application/json", bytes.NewBuffer(payload))
	if err != nil {
		log.Fatalf("Failed to connect to vaultd daemon at %s: %v", apiBase, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Fatalf("Inspection failed: %s", string(body))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		log.Fatalf("Invalid inspect response: %v", err)
	}

	// Convert arbitrary header map struct to strict JSON for API
	headerBytes, _ := json.Marshal(result["header"])
	var strictHeader api.RVXHeader
	if err := json.Unmarshal(headerBytes, &strictHeader); err != nil {
		log.Fatalf("Failed to parse RVX header: %v", err)
	}

	// 2. Execute Import
	execPayload, _ := json.Marshal(map[string]interface{}{
		"url":      url,
		"header":   strictHeader,
		"strategy": strategy,
	})

	execResp, err := http.Post(apiBase+"/api/import/rvx", "application/json", bytes.NewBuffer(execPayload))
	if err != nil {
		log.Fatalf("Failed to execute import: %v", err)
	}
	defer execResp.Body.Close()

	if execResp.StatusCode == http.StatusAccepted {
		fmt.Println("Success: Native ingestion engine started securely in the background.")
	} else {
		body, _ := io.ReadAll(execResp.Body)
		fmt.Printf("Error: %s\n", string(body))
	}
}
