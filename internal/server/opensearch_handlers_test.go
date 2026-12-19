package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

type testOSBackend struct {
	mu       sync.Mutex
	requests []string
}

func (m *testOSBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.requests = append(m.requests, r.Method+" "+r.URL.Path)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/":
		_, _ = io.WriteString(w, `{"cluster_name":"api-test","cluster_uuid":"u1","version":{"number":"2.17.0","distribution":"opensearch"}}`)
	case r.URL.Path == "/_cat/plugins":
		_, _ = io.WriteString(w, `[{"component":"opensearch-security"}]`)
	case r.URL.Path == "/logs/_search":
		_, _ = io.WriteString(w, `{"took":1,"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"1"}]}}`)
	case r.URL.Path == "/newindex" && r.Method == http.MethodPut:
		_, _ = io.WriteString(w, `{"acknowledged":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"type":"index_not_found_exception","reason":"missing"}}`)
	}
}

func (m *testOSBackend) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

func TestOpenSearchRESTAPIEndpoints(t *testing.T) {
	mock := &testOSBackend{}
	osSrv := httptest.NewServer(mock)
	defer osSrv.Close()

	home := t.TempDir()
	st := store.New(filepath.Join(home, ".querion", "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	profile := config.Profile{
		Name: "os",
		Connection: config.Connection{
			Engine:         config.EngineOpenSearch,
			Endpoint:       osSrv.URL,
			DeploymentType: config.DeploymentSelfManaged,
			AuthType:       config.AuthTypeNone,
		},
		Credentials: config.Credentials{Provider: "inline"},
	}
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		// Save assigns IDs later, but EnsureIDs in store does it before Normalize.
		c.Profiles = append(c.Profiles, profile)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "g", MCP: "mcp-token", Admin: "admin-token"}
	d, err := New(Options{
		Home: home, Store: st, Tokens: &tk, Version: "test", UI: true,
		PersonalAuth: "none", PersonalAuthFile: filepath.Join(t.TempDir(), "auth.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = d.Run(ctx) }()
	defer d.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(d.URL() + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	base := "http://" + d.ListenerAddr().String()
	client := &http.Client{}
	do := func(method, path, body string, headers map[string]string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	ui := map[string]string{"X-Querion-UI": "1", "Content-Type": "application/json"}
	getHeaders := map[string]string{"X-Querion-UI": "1"}

	// GET connection returns sanitized profile with allow_writes.
	status, conn := do(http.MethodGet, "/api/connections/os", "", getHeaders)
	if status != http.StatusOK || conn["allow_writes"] != false || conn["name"] != "os" {
		t.Fatalf("GET connection status=%d body=%v", status, conn)
	}
	// Capabilities.
	status, caps := do(http.MethodGet, "/api/connections/os/capabilities", "", getHeaders)
	if status != http.StatusOK || caps["version"] != "2.17.0" {
		t.Fatalf("capabilities status=%d body=%v", status, caps)
	}
	// Search (POST-based read allowed in read-only mode).
	status, search := do(http.MethodPost, "/api/connections/os/search?index=logs", `{"query":{"match_all":{}}}`, ui)
	if status != http.StatusOK {
		t.Fatalf("search status=%d body=%v", status, search)
	}
	bodyMap, _ := search["body"].(map[string]any)
	if bodyMap == nil || bodyMap["hits"] == nil {
		t.Fatalf("search body = %v", search)
	}
	// Mutation blocked while allow_writes=false and never reaches OpenSearch.
	before := mock.count()
	status, blocked := do(http.MethodPut, "/api/connections/os/indices/newindex", `{}`, ui)
	if status != http.StatusForbidden {
		t.Fatalf("blocked mutation status=%d body=%v", status, blocked)
	}
	errObj, _ := blocked["error"].(map[string]any)
	if errObj["kind"] != "read_only_restriction" {
		t.Fatalf("blocked error = %v", blocked)
	}
	if mock.count() != before {
		t.Fatal("blocked mutation reached OpenSearch")
	}
	// Change access via PATCH (allow_writes), then mutation succeeds.
	status, updated := do(http.MethodPatch, "/api/connections/os", `{"allow_writes":true}`, ui)
	if status != http.StatusOK || updated["allow_writes"] != true {
		t.Fatalf("PATCH status=%d body=%v", status, updated)
	}
	status, created := do(http.MethodPut, "/api/connections/os/indices/newindex", `{}`, ui)
	if status != http.StatusOK {
		t.Fatalf("mutation after PATCH status=%d body=%v", status, created)
	}
	// Audit history includes events.
	status, audit := do(http.MethodGet, "/api/connections/os/audit", "", getHeaders)
	if status != http.StatusOK {
		t.Fatalf("audit status=%d body=%v", status, audit)
	}
	items, _ := audit["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("audit items empty: %v", audit)
	}
	// Generic operation endpoint rejects unknown operation.
	status, unknown := do(http.MethodPost, "/api/connections/os/opensearch/does.not.exist", `{}`, ui)
	if status != http.StatusNotFound {
		t.Fatalf("unknown operation status=%d body=%v", status, unknown)
	}
	// Existing legacy state route still works.
	status, _ = do(http.MethodGet, "/api/state", "", getHeaders)
	if status != http.StatusOK {
		t.Fatalf("legacy /api/state status = %d", status)
	}
	// Dynamic integration catalog endpoint returns integration metadata and form
	// field schemas for both connection-capable integrations.
	status, catalog := do(http.MethodGet, "/api/integrations", "", getHeaders)
	if status != http.StatusOK {
		t.Fatalf("GET /api/integrations status=%d body=%v", status, catalog)
	}
	rawIntegrations, _ := catalog["integrations"].([]any)
	if len(rawIntegrations) < 2 {
		t.Fatalf("integration catalog missing entries: %v", catalog)
	}
	seen := map[string]map[string]any{}
	for _, item := range rawIntegrations {
		entry, _ := item.(map[string]any)
		id, _ := entry["id"].(string)
		seen[id] = entry
	}
	for _, id := range []string{"postgres", "opensearch"} {
		entry := seen[id]
		if entry == nil {
			t.Fatalf("integration %q missing from catalog: %v", id, catalog)
		}
		if entry["supports_connections"] != true {
			t.Fatalf("integration %q should support connections: %v", id, entry)
		}
		fields, _ := entry["fields"].([]any)
		if len(fields) == 0 {
			t.Fatalf("integration %q fields empty: %v", id, entry)
		}
		profile, _ := entry["default_profile"].(map[string]any)
		connection, _ := profile["connection"].(map[string]any)
		if connection["engine"] != id {
			t.Fatalf("integration %q default profile engine = %v", id, connection["engine"])
		}
	}
	if seen["aws"] != nil && seen["aws"]["supports_connections"] != false {
		t.Fatalf("aws should not be a connection engine: %v", seen["aws"])
	}
	status, catalogV1 := do(http.MethodGet, "/api/v1/integrations", "", getHeaders)
	if status != http.StatusOK || catalogV1["integrations"] == nil {
		t.Fatalf("GET /api/v1/integrations status=%d body=%v", status, catalogV1)
	}
	_ = bytes.MinRead
}
