package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"resilient/internal/config"
)

var apiUrl string

func main() {
	configPath := flag.String("config", "", "Path to a YAML configuration file")
	apiOverride := flag.String("api-url", "", "Override the Daemon API URL")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Printf("Configuration error: %v\n", err)
		os.Exit(1)
	}

	apiUrl = cfg.Client.APIUrl
	if *apiOverride != "" {
		apiUrl = *apiOverride
	}

	args := flag.Args()
	if len(args) < 1 {
		printUsage()
		os.Exit(1)
	}

	command := args[0]

	switch command {
	case "status":
		handleStatus()
	case "stats":
		handleStats()
	case "catalogs":
		handleCatalogs()
	case "search":
		handleSearch(args[1:])
	case "chat":
		handleChat(args[1:])
	case "peers":
		handlePeers()
	case "inspect":
		handleInspect(args[1:])
	case "import":
		handleImport(args[1:])
	case "upload":
		handleUpload(args[1:])
	case "download":
		handleDownload(args[1:])
	case "bootstrap":
		handleBootstrap()
	case "config":
		handleConfig()
	case "tui":
		LaunchTUI()
	default:
		fmt.Printf("Unknown command: %s\n\n", command)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("Resilient Knowledge Vault CLI")
	fmt.Println("\nUsage:")
	fmt.Println("  vault [flags] <command> [arguments]")
	fmt.Println("\nFlags:")
	fmt.Println("  -config string    Path to configuration file")
	fmt.Println("  -api-url string   Override configuration API endpoint (default: http://127.0.0.1:8080)")
	fmt.Println("\nCommands:")
	fmt.Println("  status                           Check the status of the local daemon")
	fmt.Println("  stats                            Show CAS storage, catalog, and peer metrics")
	fmt.Println("  catalogs                         List all available catalogs")
	fmt.Println("  search <query>                   Search catalogs, folders, and files")
	fmt.Println("  peers                            List connected mesh peers")
	fmt.Println("  config                           View the current node configuration")
	fmt.Println("  bootstrap                        Trigger a fresh DHT network bootstrap")
	fmt.Println("  inspect <url>                    Inspect a remote RVX payload")
	fmt.Println("  import [--strategy=hybrid] <url> Import an RVX payload via HTTP/Mesh/Hybrid")
	fmt.Println("  upload --catalog <id> <file>     Upload a local file directly into CAS")
	fmt.Println("  download [-o path] <file_id>     Download an assembled file from CAS to disk")
	fmt.Println("  chat <msg>                       Transmit a message to the mesh")
	fmt.Println("  tui                              Launch the interactive TUI mode")
}

func handleStatus() {
	resp, err := http.Get(apiUrl + "/api/info")
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("Daemon returned status: %s\n", resp.Status)
		return
	}

	body, _ := io.ReadAll(resp.Body)
	var status map[string]interface{}
	json.Unmarshal(body, &status)

	fmt.Printf("Vault Daemon Status: %s\n", status["status"])
	fmt.Printf("Node ID: %s\n", status["node_id"])
	if dial, ok := status["dial_addr"].(string); ok && dial != "" {
		fmt.Printf("Dial Addr: %s\n", dial)
	}
	fmt.Printf("Version: %s\n", status["version"])
}

func formatBytes(b float64) string {
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", b/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.2f MB", b/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", b/1024)
	default:
		return fmt.Sprintf("%.0f B", b)
	}
}

func handleStats() {
	resp, err := http.Get(apiUrl + "/api/stats")
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("Daemon returned status: %s\n", resp.Status)
		return
	}

	var stats map[string]float64
	if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
		fmt.Printf("Failed to decode stats: %v\n", err)
		return
	}

	fmt.Println("Resilient Node Telemetry")
	fmt.Println("------------------------")
	fmt.Printf("CAS Storage:   %s / %.0f GB (%.0f chunks)\n", formatBytes(stats["cas_bytes"]), stats["cas_limit_gb"], stats["cas_chunks"])
	fmt.Printf("Vault Index:   %.0f catalogs, %.0f files\n", stats["catalog_count"], stats["file_count"])
	fmt.Printf("Mesh Peers:    %.0f active / %.0f known\n", stats["active_peers"], stats["peer_count"])
	fmt.Printf("Uptime:        %.0fs\n", stats["uptime_seconds"])
}

func handleCatalogs() {
	resp, err := http.Get(apiUrl + "/api/catalogs")
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var catalogs []map[string]interface{}
	json.Unmarshal(body, &catalogs)

	fmt.Printf("Available Catalogs:\n")
	fmt.Printf("-------------------\n")
	for _, c := range catalogs {
		hash := c["root_hash"].(string)
		if len(hash) > 10 {
			hash = hash[:10]
		}
		fmt.Printf("- %s (ID: %s) [Root: %s...]\n", c["name"], c["id"], hash)
	}
}

func handleSearch(args []string) {
	if len(args) == 0 {
		fmt.Println("Usage: vault search <query>")
		return
	}
	q := strings.Join(args, " ")
	resp, err := http.Get(apiUrl + "/api/search?q=" + url.QueryEscape(q))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("Search failed: %s\n", resp.Status)
		return
	}

	var res struct {
		Catalogs []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"catalogs"`
		Bundles []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"bundles"`
		Files []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Path  string `json:"path"`
			Size  int64  `json:"size"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		fmt.Printf("Failed to parse search response: %v\n", err)
		return
	}

	fmt.Printf("Search results for %q:\n", q)
	fmt.Println("--------------------------------")
	for _, c := range res.Catalogs {
		fmt.Printf("[CAT]  %s (ID: %s)\n", c.Name, c.ID)
	}
	for _, b := range res.Bundles {
		fmt.Printf("[%s]  %s (ID: %s)\n", strings.ToUpper(b.Type), b.Name, b.ID)
	}
	for _, f := range res.Files {
		label := f.Title
		if label == "" {
			label = f.Path
		}
		fmt.Printf("[FILE] %s (%s) [ID: %s]\n", label, formatBytes(float64(f.Size)), f.ID)
	}
	if len(res.Catalogs) == 0 && len(res.Bundles) == 0 && len(res.Files) == 0 {
		fmt.Println("No matches found.")
	}
}

func handleChat(args []string) {
	if len(args) == 0 {
		fmt.Println("Error: please provide a message to send.")
		return
	}

	msg := args[0]
	for i := 1; i < len(args); i++ {
		msg += " " + args[i]
	}

	payloadBytes, _ := json.Marshal(map[string]string{"message": msg})
	resp, err := http.Post(apiUrl+"/api/chat", "application/json", bytes.NewBuffer(payloadBytes))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		fmt.Println("Message transmitted to the mesh.")
	} else {
		fmt.Printf("Failed to transmit. Status: %s\n", resp.Status)
	}
}

func handlePeers() {
	resp, err := http.Get(apiUrl + "/api/peers")
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var peers []map[string]interface{}
	json.Unmarshal(body, &peers)

	fmt.Printf("Connected Mesh Peers:\n")
	fmt.Printf("---------------------\n")
	for _, p := range peers {
		name := ""
		if n, ok := p["name"].(string); ok && n != "" {
			name = n + " "
		}
		fmt.Printf("- %s(ID: %s) [%s]\n", name, p["id"], p["status"])
	}
}

func handleConfig() {
	resp, err := http.Get(apiUrl + "/api/config")
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("Daemon Configuration:\n%s\n", string(body))
}

func handleBootstrap() {
	resp, err := http.Post(apiUrl+"/api/bootstrap", "application/json", nil)
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()
	fmt.Println("Triggered DHT Bootstrap cycle.")
}

func handleInspect(args []string) {
	if len(args) == 0 {
		fmt.Println("Usage: vault inspect <url>")
		return
	}
	payload, _ := json.Marshal(map[string]string{"url": args[0]})
	resp, err := http.Post(apiUrl+"/api/inspect", "application/json", bytes.NewBuffer(payload))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("%s\n", string(body))
}

func handleImport(args []string) {
	importCmd := flag.NewFlagSet("import", flag.ContinueOnError)
	strategy := importCmd.String("strategy", "hybrid", "Download strategy: http, mesh, hybrid")
	if err := importCmd.Parse(args); err != nil || importCmd.NArg() < 1 {
		fmt.Println("Usage: vault import [--strategy=hybrid|mesh|http] <url>")
		return
	}
	targetURL := importCmd.Arg(0)

	// 1. Inspect RVX header first so execute receives the full manifest
	inspectPayload, _ := json.Marshal(map[string]string{"url": targetURL})
	inspectResp, err := http.Post(apiUrl+"/api/inspect", "application/json", bytes.NewBuffer(inspectPayload))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer inspectResp.Body.Close()
	if inspectResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(inspectResp.Body)
		fmt.Printf("Inspection failed (%s): %s\n", inspectResp.Status, string(body))
		return
	}

	var inspectResult map[string]interface{}
	if err := json.NewDecoder(inspectResp.Body).Decode(&inspectResult); err != nil {
		fmt.Printf("Invalid inspect response: %v\n", err)
		return
	}

	// 2. Execute RVX import with inspected header and chosen strategy
	execPayload, _ := json.Marshal(map[string]interface{}{
		"url":      targetURL,
		"header":   inspectResult["header"],
		"strategy": *strategy,
	})
	resp, err := http.Post(apiUrl+"/api/import/rvx", "application/json", bytes.NewBuffer(execPayload))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("%s\n", string(body))
}

func handleUpload(args []string) {
	upCmd := flag.NewFlagSet("upload", flag.ContinueOnError)
	catalogID := upCmd.String("catalog", "", "Target catalog ID (required)")
	bundleID := upCmd.String("bundle", "", "Optional target folder/bundle ID")
	title := upCmd.String("title", "", "Optional human-readable title")
	if err := upCmd.Parse(args); err != nil || upCmd.NArg() < 1 || *catalogID == "" {
		fmt.Println("Usage: vault upload --catalog <catalog_id> [--bundle <bundle_id>] [--title \"Title\"] <file_path>")
		return
	}

	filePath := upCmd.Arg(0)
	f, err := os.Open(filePath)
	if err != nil {
		fmt.Printf("Failed to open file %s: %v\n", filePath, err)
		return
	}
	defer f.Close()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		defer mw.Close()
		_ = mw.WriteField("catalog_id", *catalogID)
		if *bundleID != "" {
			_ = mw.WriteField("bundle_id", *bundleID)
		}
		if *title != "" {
			_ = mw.WriteField("title", *title)
		}
		part, err := mw.CreateFormFile("file", filepath.Base(filePath))
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(part, f); err != nil {
			pw.CloseWithError(err)
			return
		}
	}()

	req, err := http.NewRequest(http.MethodPost, apiUrl+"/api/upload", pr)
	if err != nil {
		fmt.Printf("Failed to construct upload request: %v\n", err)
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		fmt.Printf("Upload failed (%s): %s\n", resp.Status, string(body))
		return
	}
	fmt.Printf("Uploaded successfully:\n%s\n", string(body))
}

func handleDownload(args []string) {
	dlCmd := flag.NewFlagSet("download", flag.ContinueOnError)
	outPath := dlCmd.String("o", "", "Output file path (defaults to filename from server or <file_id>.bin)")
	if err := dlCmd.Parse(args); err != nil || dlCmd.NArg() < 1 {
		fmt.Println("Usage: vault download [-o output_path] <file_id>")
		return
	}

	fileID := dlCmd.Arg(0)
	resp, err := http.Get(apiUrl + "/api/download/" + url.PathEscape(fileID))
	if err != nil {
		fmt.Printf("Error contacting daemon: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		fmt.Printf("Download failed (%s): %s\n", resp.Status, string(body))
		return
	}

	dest := *outPath
	if dest == "" {
		dest = fileID + ".bin"
		if cd := resp.Header.Get("Content-Disposition"); cd != "" {
			if idx := strings.Index(cd, "filename="); idx != -1 {
				name := strings.Trim(cd[idx+len("filename="):], "\"' ")
				if base := filepath.Base(name); base != "" && base != "." && base != "/" {
					dest = base
				}
			}
		}
	}

	out, err := os.Create(dest)
	if err != nil {
		fmt.Printf("Failed to create output file %s: %v\n", dest, err)
		return
	}
	defer out.Close()

	written, err := io.Copy(out, resp.Body)
	if err != nil {
		fmt.Printf("Failed writing output file: %v\n", err)
		return
	}
	fmt.Printf("Downloaded %s (%s)\n", dest, formatBytes(float64(written)))
}
