package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
