package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"

	"resilient/internal/cas"
	"resilient/internal/store"
)

type stubPublisher struct{}

func (stubPublisher) Publish(content string, refTargetID string) (*store.SocialMessage, error) {
	return &store.SocialMessage{ID: "stub", Content: content, RefTargetID: refTargetID}, nil
}

func (stubPublisher) PublishDirect(content string, recipientID string) (*store.SocialMessage, error) {
	return &store.SocialMessage{ID: "stub-dm", Content: content, RecipientID: recipientID}, nil
}

type stubFetcher struct{}

func (stubFetcher) FetchFile(ctx context.Context, peerID peer.ID, file *store.File, publish func(string, interface{})) error {
	return nil
}

func (stubFetcher) FetchFileSwarm(ctx context.Context, peers []peer.ID, file *store.File, publish func(string, interface{})) error {
	return nil
}

func (stubFetcher) GetActiveDownloads() map[string]interface{} {
	return map[string]interface{}{}
}

func newTestServer(t *testing.T) (*Server, *store.Store, *cas.Store) {
	t.Helper()
	dir := t.TempDir()

	st, err := store.New(filepath.Join(dir, "api_test.db"))
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	cs, err := cas.New(filepath.Join(dir, "cas"))
	if err != nil {
		st.Close()
		t.Fatalf("cas.New failed: %v", err)
	}
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		cs.Close()
		st.Close()
		t.Fatalf("libp2p.New failed: %v", err)
	}

	srv := New("127.0.0.1", 0, dir, h, time.Now(), st, cs, stubPublisher{}, stubFetcher{}, nil)
	t.Cleanup(func() {
		_ = srv.Stop(context.Background())
		_ = h.Close()
		cs.Close()
		_ = st.Close()
	})
	return srv, st, cs
}

func TestHealthInfoCatalogsAndConfigAPI(t *testing.T) {
	srv, _, _ := newTestServer(t)

	// 1. /api/health
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("unexpected /api/health response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. /api/info
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected /api/info status: %d", rec.Code)
	}
	var info map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("invalid /api/info json: %v", err)
	}
	if info["status"] != "online" || info["node_id"] == "" {
		t.Fatalf("unexpected /api/info payload: %+v", info)
	}
	if dial, ok := info["dial_addr"].(string); !ok || !strings.Contains(dial, "/p2p/") {
		t.Fatalf("expected valid dial_addr in /api/info, got %+v", info["dial_addr"])
	}

	// 3. POST & GET /api/catalogs
	catPayload := bytes.NewBufferString(`{"name":"Emergency Field Kit","description":"Core survival guides"}`)
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/catalogs", catPayload))
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("POST /api/catalogs failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/catalogs", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Emergency Field Kit") {
		t.Fatalf("GET /api/catalogs missing created catalog: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. POST & GET /api/config
	cfgPayload := bytes.NewBufferString(`{"node_profile":"hub","cas_limit_gb":100,"lora_port":"/dev/ttyUSB0","lora_baud":115200,"ble_enabled":true,"peer_retention_secs":180,"auto_zoom_delay_secs":45,"node_name":"RPi-Field-01"}`)
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/config", cfgPayload))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/config failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "RPi-Field-01") {
		t.Fatalf("GET /api/config missing node_name: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestVerifyFileEndpoint(t *testing.T) {
	srv, st, cs := newTestServer(t)

	h1, err := cs.WriteChunk([]byte("chunk-one-content"))
	if err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}
	hashesJSON, _ := json.Marshal([]string{h1})
	if err := st.InsertFile(&store.File{
		ID:          "verify-file-1",
		CatalogID:   "cat-verify",
		Path:        "manual.txt",
		Size:        17,
		ChunkHashes: string(hashesJSON),
	}); err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/verify", bytes.NewBufferString(`{"file_id":"verify-file-1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/verify failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode verify response failed: %v", err)
	}
	if res["status"] != "valid" {
		t.Fatalf("expected valid verification status, got %+v", res)
	}
}

func TestExportRVXEndpoint(t *testing.T) {
	srv, st, cs := newTestServer(t)

	payload := []byte("portable-rvx-survival-document-content")
	h1, err := cs.WriteChunk(payload)
	if err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}
	hashesJSON, _ := json.Marshal([]string{h1})
	if err := st.InsertFile(&store.File{
		ID:          "rvx-file-1",
		CatalogID:   "cat-rvx",
		Title:       "Water Filter Guide",
		Path:        "water.txt",
		Size:        int64(len(payload)),
		ChunkHashes: string(hashesJSON),
	}); err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/export?type=file&id=rvx-file-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/export failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	body := rec.Body.Bytes()
	if !bytes.HasPrefix(body, []byte("---RVX-EXPORT-V1---\n")) {
		t.Fatalf("RVX output missing V1 magic header: %q", string(body[:min(40, len(body))]))
	}
	marker := []byte("\n---DATA-START---\n")
	idx := bytes.Index(body, marker)
	if idx == -1 || idx+len(marker) >= len(body) {
		t.Fatal("RVX export missing DATA-START marker or binary chunk payload")
	}
	if !bytes.Contains(body[:idx], []byte("Water Filter Guide")) {
		t.Fatal("RVX export header missing expected metadata")
	}

	// Round-trip via /api/inspect over HTTP Range requests to verify local CAS availability detection
	rvxHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "water.rvx", time.Now(), bytes.NewReader(body))
	}))
	defer rvxHost.Close()

	inspectReqPayload, _ := json.Marshal(map[string]string{"url": rvxHost.URL + "/water.rvx"})
	inspectRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(inspectRec, httptest.NewRequest(http.MethodPost, "/api/inspect", bytes.NewReader(inspectReqPayload)))
	if inspectRec.Code != http.StatusOK {
		t.Fatalf("POST /api/inspect failed: code=%d body=%s", inspectRec.Code, inspectRec.Body.String())
	}
	var inspectRes struct {
		MeshAvailability struct {
			TotalChunks int `json:"total_chunks"`
			LocalChunks int `json:"local_chunks"`
		} `json:"mesh_availability"`
	}
	if err := json.Unmarshal(inspectRec.Body.Bytes(), &inspectRes); err != nil {
		t.Fatalf("failed to decode /api/inspect response: %v", err)
	}
	if inspectRes.MeshAvailability.TotalChunks != 1 || inspectRes.MeshAvailability.LocalChunks != 1 {
		t.Fatalf("expected 1/1 local chunk availability, got %+v", inspectRes.MeshAvailability)
	}
}

func TestRVXExportInspectAndHTTPImportEndToEnd(t *testing.T) {
	// Source node A with a catalog -> nested folder -> nested file (2 CAS chunks)
	srvA, stA, csA := newTestServer(t)

	chunk1 := []byte("field-guide-part-1-" + strings.Repeat("X", 2048))
	chunk2 := []byte("field-guide-part-2-" + strings.Repeat("Y", 2048))
	h1, err := csA.WriteChunk(chunk1)
	if err != nil {
		t.Fatalf("WriteChunk 1 failed: %v", err)
	}
	h2, err := csA.WriteChunk(chunk2)
	if err != nil {
		t.Fatalf("WriteChunk 2 failed: %v", err)
	}
	hashesJSON, _ := json.Marshal([]string{h1, h2})

	_ = stA.InsertCatalog(&store.Catalog{
		ID:          "cat-e2e",
		Name:        "Field Medical Pack",
		Description: "Portable RVX E2E test catalog",
		RootHash:    "root-e2e",
		CreatedAt:   1700000100,
	})
	_ = stA.InsertBundle(&store.Bundle{
		ID:        "folder-e2e",
		CatalogID: "cat-e2e",
		Type:      "folder",
		Name:      "Trauma Guides",
		CreatedAt: 1700000101,
	})
	_ = stA.InsertFile(&store.File{
		ID:          "file-e2e",
		CatalogID:   "cat-e2e",
		BundleID:    "folder-e2e",
		Title:       "Triage Pocket Manual",
		Path:        "triage.txt",
		Size:        int64(len(chunk1) + len(chunk2)),
		ChunkHashes: string(hashesJSON),
	})

	// 1. Export full catalog from Node A as .rvx
	exportRec := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(exportRec, httptest.NewRequest(http.MethodGet, "/api/export?type=catalog&id=cat-e2e", nil))
	if exportRec.Code != http.StatusOK {
		t.Fatalf("catalog RVX export failed: code=%d body=%s", exportRec.Code, exportRec.Body.String())
	}
	rvxBytes := exportRec.Body.Bytes()

	rvxHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "field-medical.rvx", time.Now(), bytes.NewReader(rvxBytes))
	}))
	defer rvxHost.Close()
	rvxURL := rvxHost.URL + "/field-medical.rvx"

	// 2. Inspect from fresh empty Node B
	srvB, stB, csB := newTestServer(t)

	inspectPayload, _ := json.Marshal(map[string]string{"url": rvxURL})
	inspectRec := httptest.NewRecorder()
	srvB.srv.Handler.ServeHTTP(inspectRec, httptest.NewRequest(http.MethodPost, "/api/inspect", bytes.NewReader(inspectPayload)))
	if inspectRec.Code != http.StatusOK {
		t.Fatalf("Node B /api/inspect failed: code=%d body=%s", inspectRec.Code, inspectRec.Body.String())
	}

	var inspectOut struct {
		Header           RVXHeader `json:"header"`
		MeshAvailability struct {
			TotalChunks int `json:"total_chunks"`
			LocalChunks int `json:"local_chunks"`
		} `json:"mesh_availability"`
	}
	if err := json.Unmarshal(inspectRec.Body.Bytes(), &inspectOut); err != nil {
		t.Fatalf("decode inspect output failed: %v", err)
	}
	if inspectOut.MeshAvailability.TotalChunks != 2 || inspectOut.MeshAvailability.LocalChunks != 0 {
		t.Fatalf("expected 0/2 local chunks on empty Node B, got %+v", inspectOut.MeshAvailability)
	}

	// 3. Subscribe to Node B EventBus and execute HTTP RVX import
	evCh := srvB.eventBus.Subscribe()
	defer srvB.eventBus.Unsubscribe(evCh)

	execPayload, _ := json.Marshal(map[string]interface{}{
		"url":      rvxURL,
		"header":   inspectOut.Header,
		"strategy": "http",
	})
	execRec := httptest.NewRecorder()
	srvB.srv.Handler.ServeHTTP(execRec, httptest.NewRequest(http.MethodPost, "/api/import/rvx", bytes.NewReader(execPayload)))
	if execRec.Code != http.StatusAccepted {
		t.Fatalf("Node B /api/import/rvx failed: code=%d body=%s", execRec.Code, execRec.Body.String())
	}

	// Wait for HTTP RVX ingestion completion SSE event
	deadline := time.After(5 * time.Second)
	completed := false
	for !completed {
		select {
		case ev := <-evCh:
			if ev.Type == "cas_chunk_progress" {
				if m, ok := ev.Payload.(map[string]interface{}); ok && m["status"] == "completed" {
					completed = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for HTTP RVX ingestion to complete")
		}
	}

	// 4. Verify Node B reconstructed catalog -> nested folder -> nested file AND verified CAS chunks!
	if !stB.HasCatalog("cat-e2e") {
		t.Fatal("Node B missing imported catalog cat-e2e")
	}
	bundlesB, err := stB.GetAllBundlesForCatalog("cat-e2e")
	if err != nil || len(bundlesB) != 1 || bundlesB[0].ID != "folder-e2e" {
		t.Fatalf("Node B missing imported nested folder: bundles=%+v err=%v", bundlesB, err)
	}
	filesB, err := stB.GetAllFilesForCatalog("cat-e2e")
	if err != nil || len(filesB) != 1 || filesB[0].ID != "file-e2e" || filesB[0].BundleID != "folder-e2e" {
		t.Fatalf("Node B missing imported nested file: files=%+v err=%v", filesB, err)
	}

	got1, err := csB.ReadChunk(h1)
	if err != nil || !bytes.Equal(got1, chunk1) {
		t.Fatalf("Node B chunk 1 mismatch: err=%v", err)
	}
	got2, err := csB.ReadChunk(h2)
	if err != nil || !bytes.Equal(got2, chunk2) {
		t.Fatalf("Node B chunk 2 mismatch: err=%v", err)
	}
}

func TestStatsEndpoint(t *testing.T) {
	srv, st, cs := newTestServer(t)

	if _, err := cs.WriteChunk([]byte("telemetry-chunk-data")); err != nil {
		t.Fatalf("WriteChunk failed: %v", err)
	}
	_ = st.InsertCatalog(&store.Catalog{ID: "cat-stats", Name: "Stats Cat", CreatedAt: 1700000200})
	_ = st.InsertFile(&store.File{ID: "file-stats", CatalogID: "cat-stats", Path: "a.txt", ChunkHashes: "[]"})

	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/stats failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	var stats map[string]float64
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("invalid /api/stats JSON: %v", err)
	}
	if stats["cas_chunks"] != 1 || stats["cas_bytes"] <= 0 {
		t.Fatalf("unexpected CAS stats: %+v", stats)
	}
	if stats["catalog_count"] != 1 || stats["file_count"] != 1 {
		t.Fatalf("unexpected DB counts: %+v", stats)
	}
}

func TestSearchRepairAndPruneEndpoints(t *testing.T) {
	srv, st, cs := newTestServer(t)

	hGood, err := cs.WriteChunk([]byte("good-radio-handbook-chunk"))
	if err != nil {
		t.Fatalf("WriteChunk good failed: %v", err)
	}
	hBad, err := cs.WriteChunk([]byte("to-be-corrupted-chunk"))
	if err != nil {
		t.Fatalf("WriteChunk bad failed: %v", err)
	}
	// Corrupt hBad on disk
	badPath, err := cs.ChunkPath(hBad)
	if err != nil {
		t.Fatalf("ChunkPath failed: %v", err)
	}
	if err := os.WriteFile(badPath, []byte("not-valid-zstd-bytes"), 0644); err != nil {
		t.Fatalf("corrupting chunk file failed: %v", err)
	}

	hashesJSON, _ := json.Marshal([]string{hGood, hBad})
	_ = st.InsertCatalog(&store.Catalog{ID: "cat-sr", Name: "Amateur Radio Atlas", Description: "HF/VHF guides", CreatedAt: 1700000300})
	_ = st.InsertBundle(&store.Bundle{ID: "bnd-sr", CatalogID: "cat-sr", Type: "folder", Name: "Antenna Schematics", CreatedAt: 1700000301})
	_ = st.InsertFile(&store.File{ID: "file-sr", CatalogID: "cat-sr", BundleID: "bnd-sr", Title: "Dipole Radio Manual", Path: "dipole.pdf", Size: 42, ChunkHashes: string(hashesJSON)})

	// 1. /api/search?q=radio should match catalog + file
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/search?q=radio", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/search failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var searchRes store.SearchResults
	if err := json.Unmarshal(rec.Body.Bytes(), &searchRes); err != nil {
		t.Fatalf("decode search response failed: %v", err)
	}
	if len(searchRes.Catalogs) != 1 || len(searchRes.Files) != 1 {
		t.Fatalf("unexpected search results: %+v", searchRes)
	}

	// 2. /api/verify must distinguish corrupted=1 vs missing=0
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/verify", bytes.NewBufferString(`{"file_id":"file-sr"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/verify failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var verifyRes map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &verifyRes)
	if verifyRes["status"] != "corrupted" || verifyRes["corrupted"] != float64(1) || verifyRes["missing"] != float64(0) || verifyRes["valid"] != float64(1) {
		t.Fatalf("expected 1 valid / 1 corrupted / 0 missing, got %+v", verifyRes)
	}

	// 3. /api/repair purges the corrupted chunk while preserving the good chunk
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/repair", bytes.NewBufferString(`{"file_id":"file-sr"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/repair failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var repairRes map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &repairRes)
	if repairRes["purged_chunks"] != float64(1) {
		t.Fatalf("expected 1 purged chunk, got %+v", repairRes)
	}
	if cs.HasChunk(hBad) || !cs.HasChunk(hGood) {
		t.Fatalf("expected hBad deleted and hGood retained (hBad=%v hGood=%v)", cs.HasChunk(hBad), cs.HasChunk(hGood))
	}

	// 4. /api/cas/prune with max_bytes=0 reclaims remaining chunk
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/cas/prune", bytes.NewBufferString(`{"max_bytes":0}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/cas/prune failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var pruneRes map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &pruneRes)
	if pruneRes["removed_chunks"] != float64(1) || cs.HasChunk(hGood) {
		t.Fatalf("expected remaining chunk pruned, got %+v", pruneRes)
	}
}

func TestUploadAndDeleteEndpoints(t *testing.T) {
	srv, st, cs := newTestServer(t)

	_ = st.InsertCatalog(&store.Catalog{ID: "cat-up", Name: "Airgap Drops", CreatedAt: 1700000400})
	_ = st.InsertBundle(&store.Bundle{ID: "bnd-up", CatalogID: "cat-up", Type: "folder", Name: "Field Notes", CreatedAt: 1700000401})

	// 1. Streaming multipart upload into CAS
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("catalog_id", "cat-up")
	_ = mw.WriteField("bundle_id", "bnd-up")
	_ = mw.WriteField("title", "Solar Inverter Wiring")
	part, err := mw.CreateFormFile("file", "solar.txt")
	if err != nil {
		t.Fatalf("CreateFormFile failed: %v", err)
	}
	fileData := []byte("24V LiFePO4 busbar wiring diagram and fuse ratings")
	_, _ = part.Write(fileData)
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/upload failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	var uploaded store.File
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("decode upload response failed: %v", err)
	}
	if uploaded.Title != "Solar Inverter Wiring" || uploaded.Path != "solar.txt" || uploaded.Size != int64(len(fileData)) {
		t.Fatalf("unexpected uploaded file metadata: %+v", uploaded)
	}

	var hashes []string
	if err := json.Unmarshal([]byte(uploaded.ChunkHashes), &hashes); err != nil || len(hashes) != 1 {
		t.Fatalf("expected 1 CAS chunk hash, got %q", uploaded.ChunkHashes)
	}
	stored, err := cs.ReadChunk(hashes[0])
	if err != nil || !bytes.Equal(stored, fileData) {
		t.Fatalf("stored CAS chunk mismatch: err=%v", err)
	}

	// 2. Verify uploaded file is immediately viewable via /api/archives/<id>/
	viewRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(viewRec, httptest.NewRequest(http.MethodGet, "/api/archives/"+uploaded.ID+"/", nil))
	if viewRec.Code != http.StatusOK || !bytes.Equal(viewRec.Body.Bytes(), fileData) {
		t.Fatalf("GET /api/archives/%s/ mismatch: code=%d body=%q", uploaded.ID, viewRec.Code, viewRec.Body.String())
	}

	// 2b. Verify direct download via /api/download/<id> (full + HTTP Range 206)
	dlRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(dlRec, httptest.NewRequest(http.MethodGet, "/api/download/"+uploaded.ID, nil))
	if dlRec.Code != http.StatusOK || !bytes.Equal(dlRec.Body.Bytes(), fileData) {
		t.Fatalf("GET /api/download/%s failed: code=%d body=%q", uploaded.ID, dlRec.Code, dlRec.Body.String())
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="solar.txt"`) {
		t.Fatalf("expected attachment Content-Disposition, got %q", cd)
	}

	rangeReq := httptest.NewRequest(http.MethodGet, "/api/download/"+uploaded.ID, nil)
	rangeReq.Header.Set("Range", "bytes=0-9")
	rangeRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent || !bytes.Equal(rangeRec.Body.Bytes(), fileData[:10]) {
		t.Fatalf("Range GET /api/download failed: code=%d body=%q", rangeRec.Code, rangeRec.Body.String())
	}

	// 3. DELETE file, bundle, and catalog
	delFileRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(delFileRec, httptest.NewRequest(http.MethodDelete, "/api/files/"+uploaded.ID, nil))
	if delFileRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/files failed: code=%d body=%s", delFileRec.Code, delFileRec.Body.String())
	}
	if _, err := st.GetFileByID(uploaded.ID); err == nil {
		t.Fatal("expected file to be deleted")
	}

	delBndRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(delBndRec, httptest.NewRequest(http.MethodDelete, "/api/bundles/bnd-up", nil))
	if delBndRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bundles failed: code=%d body=%s", delBndRec.Code, delBndRec.Body.String())
	}

	delCatRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(delCatRec, httptest.NewRequest(http.MethodDelete, "/api/catalogs/cat-up", nil))
	if delCatRec.Code != http.StatusOK || st.HasCatalog("cat-up") {
		t.Fatalf("DELETE /api/catalogs failed: code=%d hasCat=%v", delCatRec.Code, st.HasCatalog("cat-up"))
	}
}

func TestPeerTrustEndpoint(t *testing.T) {
	srv, st, _ := newTestServer(t)

	pid := "12D3KooWTrustTestPeer1234567890"
	_ = st.InsertPeer(&store.Peer{
		ID:         pid,
		Multiaddr:  "/ip4/198.51.100.42/tcp/4001",
		LastSeen:   time.Now().Unix(),
		TrustLevel: 0,
	})

	// Mark peer as Trusted (1)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/peers/trust", bytes.NewBufferString(`{"peer_id":"`+pid+`","trust_level":1}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/peers/trust (1) failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	peersRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(peersRec, httptest.NewRequest(http.MethodGet, "/api/peers", nil))
	if !strings.Contains(peersRec.Body.String(), `"trust":"Trusted"`) {
		t.Fatalf("expected Trusted badge in /api/peers, got %s", peersRec.Body.String())
	}

	// Mark peer as Blocked (-1)
	rec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/peers/trust", bytes.NewBufferString(`{"peer_id":"`+pid+`","trust_level":-1}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/peers/trust (-1) failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	peersRec = httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(peersRec, httptest.NewRequest(http.MethodGet, "/api/peers", nil))
	if !strings.Contains(peersRec.Body.String(), `"trust":"Blocked"`) {
		t.Fatalf("expected Blocked badge in /api/peers, got %s", peersRec.Body.String())
	}
}

func TestEventBusAndSSEShutdown(t *testing.T) {
	srv, _, _ := newTestServer(t)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events failed: %v", err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "event: connected") {
		t.Fatalf("expected initial connected event, got %q", scanner.Text())
	}

	// Publish custom event and verify receipt
	srv.PublishEvent("cas_chunk_progress", map[string]interface{}{"file_id": "f1", "status": "completed"})

	gotEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: cas_chunk_progress" {
			gotEvent = true
			break
		}
	}
	if !gotEvent {
		t.Fatal("did not receive published cas_chunk_progress SSE event")
	}

	// Stopping the server should immediately terminate open SSE handlers cleanly
	done := make(chan struct{})
	go func() {
		for scanner.Scan() {
		}
		close(done)
	}()

	_ = srv.Stop(context.Background())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("SSE stream did not close promptly after Server.Stop()")
	}
}
