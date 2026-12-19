package opensearch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

type recordedRequest struct {
	Method string
	Path   string
	Body   string
	Header http.Header
}

type mockOpenSearch struct {
	mu       sync.Mutex
	requests []recordedRequest
	plugins  []string
	fail     map[string]struct {
		status int
		body   string
	}
	basicUser string
	basicPass string
}

func newMockOpenSearch() *mockOpenSearch {
	return &mockOpenSearch{
		plugins: []string{"opensearch-security", "opensearch-index-management", "opensearch-knn"},
		fail: map[string]struct {
			status int
			body   string
		}{},
	}
}

func (m *mockOpenSearch) setFail(path string, status int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail[path] = struct {
		status int
		body   string
	}{status, body}
}

func (m *mockOpenSearch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body strings.Builder
	if r.Body != nil {
		buf := make([]byte, 64<<10)
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				body.Write(buf[:n])
			}
			if err != nil {
				break
			}
		}
	}
	m.mu.Lock()
	m.requests = append(m.requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Body: body.String(), Header: r.Header.Clone()})
	fail, hasFail := m.fail[r.URL.Path]
	plugins := append([]string(nil), m.plugins...)
	user, pass := m.basicUser, m.basicPass
	m.mu.Unlock()
	if user != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			writeJSONBody(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"type": "security_exception", "reason": "Unauthorized"}})
			return
		}
	}
	if hasFail {
		writeJSONBody(w, fail.status, json.RawMessage(fail.body))
		return
	}
	switch {
	case r.URL.Path == "/":
		writeJSONBody(w, http.StatusOK, map[string]any{
			"cluster_name": "test-cluster",
			"cluster_uuid": "test-uuid",
			"version":      map[string]any{"number": "2.17.0", "distribution": "opensearch"},
		})
	case r.URL.Path == "/_cat/plugins":
		rows := make([]map[string]string, 0, len(plugins))
		for _, p := range plugins {
			rows = append(rows, map[string]string{"component": p, "version": "2.17.0"})
		}
		writeJSONBody(w, http.StatusOK, rows)
	case r.URL.Path == "/logs/_search" || r.URL.Path == "/_search":
		writeJSONBody(w, http.StatusOK, map[string]any{
			"took": 2,
			"hits": map[string]any{"total": map[string]any{"value": 1, "relation": "eq"}, "hits": []any{map[string]any{"_id": "1", "_source": map[string]any{"message": "hello"}}}},
		})
	case r.URL.Path == "/logs/_mapping" || r.URL.Path == "/_mapping":
		writeJSONBody(w, http.StatusOK, map[string]any{"logs": map[string]any{"mappings": map[string]any{"properties": map[string]any{"message": map[string]any{"type": "text"}}}}})
	case r.URL.Path == "/_bulk":
		writeJSONBody(w, http.StatusOK, map[string]any{"took": 1, "errors": true, "items": []any{map[string]any{"index": map[string]any{"status": 201}}}})
	case r.URL.Path == "/_plugins/_security/api/internalusers":
		writeJSONBody(w, http.StatusOK, map[string]any{"admin": map[string]any{"hash": "x"}})
	case r.URL.Path == "/newindex" && r.Method == http.MethodPut:
		writeJSONBody(w, http.StatusOK, map[string]any{"acknowledged": true, "shards_acknowledged": true, "index": "newindex"})
	case r.URL.Path == "/logs/_doc/1" && r.Method == http.MethodGet:
		writeJSONBody(w, http.StatusOK, map[string]any{"_index": "logs", "_id": "1", "found": true, "_source": map[string]any{"message": "hello"}})
	default:
		writeJSONBody(w, http.StatusNotFound, map[string]any{"error": map[string]any{"type": "index_not_found_exception", "reason": "no such index"}})
	}
}

func writeJSONBody(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mockOpenSearch) snapshotRequests() []recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedRequest, len(m.requests))
	copy(out, m.requests)
	return out
}

func (m *mockOpenSearch) countPath(path string) int {
	n := 0
	for _, req := range m.snapshotRequests() {
		if req.Path == path {
			n++
		}
	}
	return n
}

func newOSStore(t *testing.T, profiles ...config.Profile) *store.Store {
	t.Helper()
	st := store.New(filepath.Join(t.TempDir(), "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profiles...)
		return nil
	}}); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	return st
}

func osProfile(name, endpoint string, allowWrites bool, authType string) config.Profile {
	p := config.Profile{
		Name:        name,
		AllowWrites: allowWrites,
		Connection: config.Connection{
			Engine:         config.EngineOpenSearch,
			Endpoint:       endpoint,
			DeploymentType: config.DeploymentSelfManaged,
			AuthType:       authType,
		},
		Credentials: config.Credentials{Provider: "inline"},
	}
	return p
}

func TestOpenSearchReadOnlyEnforcementAndAudit(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	profile := osProfile("os", srv.URL, false, config.AuthTypeNone)
	st := newOSStore(t, profile)
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()

	if _, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "search.execute", Params: map[string]string{"index": "logs"}, Body: []byte(`{"query":{"match_all":{}}}`)}); err != nil {
		t.Fatalf("read search: %v", err)
	}
	if mock.countPath("/logs/_search") != 1 {
		t.Fatalf("search did not reach OpenSearch: %+v", mock.snapshotRequests())
	}
	before := len(mock.snapshotRequests())
	_, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "indices.create", Params: map[string]string{"index": "newindex"}, Body: []byte(`{"settings":{}}`)})
	if err == nil {
		t.Fatal("expected read-only mutation error")
	}
	oe := AsError(err)
	if oe.Kind != KindReadOnlyRestriction || oe.Status() != http.StatusForbidden {
		t.Fatalf("error = %+v", oe)
	}
	if after := len(mock.snapshotRequests()); after != before {
		t.Fatalf("blocked mutation reached OpenSearch: before=%d after=%d requests=%+v", before, after, mock.snapshotRequests())
	}
	if mock.countPath("/newindex") != 0 {
		t.Fatal("blocked mutation endpoint was called")
	}
	audit, err := mgr.Audit(ctx, "os", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) == 0 || audit[0].Status != "denied" || audit[0].Operation != "indices.create" || audit[0].AllowWrites {
		t.Fatalf("audit = %+v", audit)
	}
}

func TestOpenSearchReadOnlyBlocksBeforeAnyRequest(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, false, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	_, err := mgr.Execute(context.Background(), Request{Connection: "os", Operation: "documents.delete", Params: map[string]string{"index": "logs", "doc_id": "1"}})
	if err == nil || AsError(err).Kind != KindReadOnlyRestriction {
		t.Fatalf("error = %v", err)
	}
	if got := len(mock.snapshotRequests()); got != 0 {
		t.Fatalf("blocked mutation made %d HTTP requests: %+v", got, mock.snapshotRequests())
	}
}

func TestOpenSearchAllowWritesAllowsMutation(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, true, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	resp, err := mgr.Execute(context.Background(), Request{Connection: "os", Operation: "indices.create", Params: map[string]string{"index": "newindex"}, Body: []byte(`{"settings":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !resp.AllowWrites {
		t.Fatalf("resp = %+v", resp)
	}
	if mock.countPath("/newindex") != 1 {
		t.Fatalf("create request count = %d", mock.countPath("/newindex"))
	}
}

func TestOpenSearchAccessModeUpdateUsesAllowWrites(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, false, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()
	if _, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "indices.create", Params: map[string]string{"index": "newindex"}, Body: []byte(`{}`)}); err == nil {
		t.Fatal("expected read-only block before update")
	}
	updated, err := mgr.UpdateConnection(ctx, "os", []byte(`{"allow_writes":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if !updated.AllowWrites {
		t.Fatalf("updated allow_writes = false")
	}
	if _, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "indices.create", Params: map[string]string{"index": "newindex"}, Body: []byte(`{}`)}); err != nil {
		t.Fatalf("mutation after update: %v", err)
	}
	if _, err := mgr.UpdateConnection(ctx, "os", []byte(`{"allow_writes":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "indices.create", Params: map[string]string{"index": "newindex"}, Body: []byte(`{}`)}); err == nil {
		t.Fatal("mutation should be blocked again after changing to read-only")
	}
}

func TestOpenSearchBasicAndAPIKeyAuth(t *testing.T) {
	mock := newMockOpenSearch()
	mock.basicUser = "alice"
	mock.basicPass = "secret"
	srv := httptest.NewServer(mock)
	defer srv.Close()
	basic := osProfile("basic", srv.URL, false, config.AuthTypeBasic)
	basic.Connection.User = "alice"
	basic.Credentials.Password = "secret"
	apiKey := osProfile("apikey", srv.URL, false, config.AuthTypeAPIKey)
	apiKey.Credentials.APIKey = "key-123"
	// basic endpoint authenticates, API key endpoint ignores basic auth (basicUser empty would
	// reject only if set); use a separate unauthenticated mock for API key.
	st := newOSStore(t, basic, apiKey)
	mgr := NewManager(st)
	defer mgr.Close()
	// The mock enforces basic auth on every path, so API key test uses its own server.
	if _, err := mgr.Execute(context.Background(), Request{Connection: "basic", Operation: "cluster.info"}); err != nil {
		t.Fatalf("basic auth: %v", err)
	}
	reqs := mock.snapshotRequests()
	if len(reqs) == 0 {
		t.Fatal("no requests recorded")
	}
	for _, req := range reqs {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:secret"))
		if req.Header.Get("Authorization") != want {
			t.Fatalf("basic auth header = %q, want %q", req.Header.Get("Authorization"), want)
		}
	}

	mock2 := newMockOpenSearch()
	srv2 := httptest.NewServer(mock2)
	defer srv2.Close()
	apiKey.Connection.Endpoint = srv2.URL
	st2 := newOSStore(t, apiKey)
	mgr2 := NewManager(st2)
	defer mgr2.Close()
	if _, err := mgr2.Execute(context.Background(), Request{Connection: "apikey", Operation: "cluster.info"}); err != nil {
		t.Fatalf("api key auth: %v", err)
	}
	for _, req := range mock2.snapshotRequests() {
		if req.Header.Get("Authorization") != "ApiKey key-123" {
			t.Fatalf("api key auth header = %q", req.Header.Get("Authorization"))
		}
	}
}

func TestOpenSearchCapabilityGatingAndDiscovery(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, false, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()
	if _, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "security.users.list"}); err != nil {
		t.Fatalf("security read with plugin: %v", err)
	}
	caps, err := mgr.Capabilities(ctx, "os")
	if err != nil {
		t.Fatal(err)
	}
	if caps.Version != "2.17.0" || !caps.Has("security") || !caps.Has("ism") || caps.Has("transform") || caps.Has("alerting") {
		t.Fatalf("capabilities = %+v", caps)
	}

	mock2 := newMockOpenSearch()
	mock2.plugins = nil
	srv2 := httptest.NewServer(mock2)
	defer srv2.Close()
	st2 := newOSStore(t, osProfile("os2", srv2.URL, false, config.AuthTypeNone))
	mgr2 := NewManager(st2)
	defer mgr2.Close()
	_, err = mgr2.Execute(ctx, Request{Connection: "os2", Operation: "security.users.list"})
	if err == nil || AsError(err).Kind != KindCapabilityUnavailable {
		t.Fatalf("security without plugin error = %v", err)
	}
	if mock2.countPath("/_plugins/_security/api/internalusers") != 0 {
		t.Fatal("unsupported operation reached OpenSearch")
	}
	_, err = mgr2.Execute(ctx, Request{Connection: "os2", Operation: "ism.policies.list"})
	if err == nil || AsError(err).Kind != KindCapabilityUnavailable {
		t.Fatalf("ism without plugin error = %v", err)
	}
}

func TestOpenSearchErrorMapping(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, false, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()
	cases := []struct {
		status int
		body   string
		kind   Kind
	}{
		{http.StatusUnauthorized, `{"error":{"type":"security_exception","reason":"Unauthorized"}}`, KindAuthenticationFailure},
		{http.StatusForbidden, `{"error":{"type":"security_exception","reason":"no permissions"}}`, KindAuthorizationFailure},
		{http.StatusNotFound, `{"error":{"type":"index_not_found_exception","reason":"no such index"}}`, KindIndexNotFound},
		{http.StatusBadRequest, `{"error":{"type":"parsing_exception","reason":"bad query"}}`, KindInvalidQuery},
		{http.StatusTooManyRequests, `{"error":{"type":"too_many_requests","reason":"try later"}}`, KindRateLimited},
	}
	for _, tc := range cases {
		mock.setFail("/logs/_search", tc.status, tc.body)
		_, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "search.execute", Params: map[string]string{"index": "logs"}, Body: []byte(`{}`)})
		if err == nil || AsError(err).Kind != tc.kind {
			t.Fatalf("status %d: error = %v, want kind %s", tc.status, err, tc.kind)
		}
	}
	// Timeout: context with an already short deadline against a slow handler.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		writeJSONBody(w, http.StatusOK, map[string]any{"ok": true})
	}))
	defer slow.Close()
	p := osProfile("slow", slow.URL, false, config.AuthTypeNone)
	p.Connection.RequestTimeoutSeconds = 1
	p.Connection.DeploymentType = config.DeploymentSelfManaged
	st2 := newOSStore(t, p)
	mgr2 := NewManager(st2)
	defer mgr2.Close()
	ctxTimeout, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := mgr2.Execute(ctxTimeout, Request{Connection: "slow", Operation: "cluster.info"})
	if err == nil || AsError(err).Kind != KindTimeout {
		t.Fatalf("timeout error = %v", err)
	}
}

func TestOpenSearchBulkPartialFailureAndUnknownOperation(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	st := newOSStore(t, osProfile("os", srv.URL, true, config.AuthTypeNone))
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()
	resp, err := mgr.Execute(ctx, Request{Connection: "os", Operation: "documents.bulk", Body: []byte("{\"index\":{\"_index\":\"logs\"}}\n{\"message\":\"hi\"}\n")})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.PartialFailure {
		t.Fatalf("partial failure not detected: %+v", resp)
	}
	before := len(mock.snapshotRequests())
	_, err = mgr.Execute(ctx, Request{Connection: "os", Operation: "does.not.exist"})
	if err == nil || AsError(err).Kind != KindUnsupportedOperation {
		t.Fatalf("unknown operation error = %v", err)
	}
	if len(mock.snapshotRequests()) != before {
		t.Fatal("unknown operation reached OpenSearch")
	}
	audit, err := mgr.Audit(ctx, "os", 10)
	if err != nil {
		t.Fatal(err)
	}
	foundUnknown := false
	for _, rec := range audit {
		if rec.Operation == "does.not.exist" && rec.Status == "denied" {
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatalf("unknown operation denial was not audited: %+v", audit)
	}
}

func TestBuildPathOptionalAndRequiredParams(t *testing.T) {
	search, _ := OperationByName("search.execute")
	path, err := BuildPath(search, map[string]string{"index": "logs-2026"})
	if err != nil || path != "/logs-2026/_search" {
		t.Fatalf("search path = %q err=%v", path, err)
	}
	path, err = BuildPath(search, nil)
	if err != nil || path != "/_search" {
		t.Fatalf("optional index path = %q err=%v", path, err)
	}
	create, _ := OperationByName("indices.create")
	if _, err := BuildPath(create, nil); err == nil {
		t.Fatal("expected missing required parameter error")
	}
	doc, _ := OperationByName("documents.get")
	path, err = BuildPath(doc, map[string]string{"index": "logs", "doc_id": "id/with space"})
	if err != nil || path != "/logs/_doc/id%2Fwith%20space" {
		t.Fatalf("escaped document path = %q err=%v", path, err)
	}
}

func TestRegisteredOperationsHaveValidMetadata(t *testing.T) {
	seen := map[string]bool{}
	for _, op := range RegisteredOperations() {
		if op.Name == "" || op.Description == "" || op.Capability == "" {
			t.Fatalf("incomplete operation metadata: %+v", op)
		}
		if op.Class != ClassRead && op.Class != ClassMutation {
			t.Fatalf("invalid class for %s: %q", op.Name, op.Class)
		}
		if seen[op.Name] {
			t.Fatalf("duplicate operation %s", op.Name)
		}
		seen[op.Name] = true
		if op.Class == ClassMutation && !isWriteCapability(string(op.Capability)) {
			t.Fatalf("mutation %s uses non-write capability %s", op.Name, op.Capability)
		}
	}
	// POST-based read operations must remain READ.
	for _, name := range []string{"search.execute", "search.msearch", "indices.validate_query"} {
		op, ok := OperationByName(name)
		if !ok || op.Class != ClassRead {
			t.Fatalf("%s class = %s, want READ", name, op.Class)
		}
	}
}

func isWriteCapability(cap string) bool {
	switch cap {
	case "opensearch.document.write", "opensearch.index.manage", "opensearch.cluster.manage", "opensearch.snapshot.manage", "opensearch.security.manage":
		return true
	}
	return false
}

func TestOpenSearchStoreRejectsInvalidProfileAndRedactsAPIKey(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	p := osProfile("os", srv.URL, false, config.AuthTypeAPIKey)
	p.Credentials.APIKey = "secret-key"
	if !store.HasInlineSecret(p) {
		t.Fatal("API key should be treated as an inline secret")
	}
	st := newOSStore(t, p)
	mgr := NewManager(st)
	defer mgr.Close()
	got, err := mgr.Profile(context.Background(), "os")
	if err != nil {
		t.Fatal(err)
	}
	if got.Credentials.APIKey != "" {
		t.Fatalf("API key was not redacted: %+v", got.Credentials)
	}
	bad := osProfile("bad", "ftp://example.com", false, config.AuthTypeNone)
	st2 := store.New(filepath.Join(t.TempDir(), "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st2.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, bad)
		return nil
	}}); err == nil {
		t.Fatal("invalid OpenSearch profile was accepted")
	}
}

var _ = errors.Is
