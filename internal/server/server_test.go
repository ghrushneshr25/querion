package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func TestDaemonHTTP(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	keys := &store.MemoryKeyProvider{Keys: map[string][]byte{}}
	st := store.New(home+"/.querion/connections.json", keys)
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = []config.Profile{{
			Name: "local",
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 5432, Database: "db", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline", Password: "${TEST_PG_PASSWORD}"},
		}}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, err := New(Options{Home: home, Store: st, Tokens: &tk})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = d.Run(ctx) }()
	defer d.Stop()

	// Wait for the listener.
	deadline := time.Now().Add(5 * time.Second)
	var cl *control.Client
	for time.Now().Before(deadline) {
		cl = control.New(d.URL(), tk.Admin)
		if _, err := cl.Health(context.Background()); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := cl.Health(context.Background()); err != nil {
		t.Fatalf("health: %v", err)
	}
	stt, err := cl.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 1 || stt.StoreState != "ready" || stt.ControlAPIVersion != control.APIVersion {
		t.Fatalf("status: %+v", stt)
	}

	// Admin token is rejected on /mcp; MCP token is rejected on /status.
	if _, err := control.New(d.URL(), tk.MCP).Status(context.Background()); err == nil {
		t.Fatal("expected MCP token to be rejected on /status")
	}

	httpClient := &http.Client{Transport: bearerTransport{base: http.DefaultTransport, token: tk.MCP}}
	mc := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := mc.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint: d.URL() + "/mcp", HTTPClient: httpClient, MaxRetries: -1,
	}, &sdkmcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	tools, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "list_profiles" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list_profiles missing: %+v", tools.Tools)
	}
	res, err := sess.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "list_profiles"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("list_profiles error: %s", res.Content)
	}
	stt, err = cl.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(stt.Profiles) != 1 || stt.Profiles[0].ID == "" {
		t.Fatalf("status profile id missing: %+v", stt.Profiles)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), stt.Profiles[0].ID) {
		t.Fatalf("list_profiles did not include id %q: %s", stt.Profiles[0].ID, raw)
	}
}

func testProfile(name string) config.Profile {
	return config.Profile{
		Name: name,
		Connection: config.Connection{
			Host: "127.0.0.1", Port: 5432, Database: "db", User: "u", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "inline", Password: "${TEST_PG_PASSWORD}"},
		MaxRows:     1000,
	}
}

func startTestDaemon(t *testing.T, st *store.Store, tk tokens.Set) (*Daemon, *control.Client) {
	t.Helper()
	t.Setenv("TEST_PG_PASSWORD", "test")
	d, err := New(Options{Home: t.TempDir(), Store: st, Tokens: &tk})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = d.Run(ctx) }()
	t.Cleanup(func() { _ = d.Stop() })
	cl := control.New(d.URL(), tk.Admin)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := cl.Health(context.Background()); err == nil {
			return d, cl
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("daemon did not start")
	return nil, nil
}

func TestHostAndTokenBoundaries(t *testing.T) {
	home := t.TempDir()
	st := store.New(home+"/.querion/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = []config.Profile{testProfile("local")}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, _ := startTestDaemon(t, st, tk)

	missing, err := http.Get(d.URL() + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Body.Close()
	if missing.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", missing.StatusCode)
	}
	if missing.Header.Get("WWW-Authenticate") == "" {
		t.Fatal("missing WWW-Authenticate challenge")
	}

	req, err := http.NewRequest(http.MethodGet, d.URL()+"/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example" + strings.TrimPrefix(d.URL(), "http://127.0.0.1")
	req.Header.Set("Authorization", "Bearer "+tk.Admin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("forged host status = %d", resp.StatusCode)
	}

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	adminReq, err := http.NewRequest(http.MethodPost, d.URL()+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	adminReq.Header.Set("Authorization", "Bearer "+tk.Admin)
	adminReq.Header.Set("Content-Type", "application/json")
	adminResp, err := http.DefaultClient.Do(adminReq)
	if err != nil {
		t.Fatal(err)
	}
	defer adminResp.Body.Close()
	if adminResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin token on /mcp status = %d", adminResp.StatusCode)
	}
}

func TestReloadPreviewApplyAndStale(t *testing.T) {
	home := t.TempDir()
	st := store.New(home+"/.querion/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = []config.Profile{testProfile("local")}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	_, cl := startTestDaemon(t, st, tk)
	ctx := context.Background()

	preview, err := cl.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Diff.Added) != 0 || len(preview.Diff.Changed) != 0 || len(preview.Diff.Removed) != 0 {
		t.Fatalf("unexpected initial diff: %+v", preview.Diff)
	}

	updated, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, testProfile("added"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	preview, err = cl.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Diff.Added) != 1 || preview.Diff.Added[0] != "added" {
		t.Fatalf("added diff: %+v", preview.Diff)
	}
	applied, err := cl.Apply(ctx, preview.StoreRevision, preview.ContentHash)
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || applied.Generation != 2 {
		t.Fatalf("apply: %+v", applied)
	}
	stt, err := cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 2 || len(stt.Profiles) != 2 {
		t.Fatalf("status after reload: %+v", stt)
	}

	// A second save changes the store; the old preview must be rejected.
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, testProfile("third"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Apply(ctx, updated.Revision, updated.ContentHash); err == nil {
		t.Fatal("expected stale preview to conflict")
	}
	stt, err = cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 2 {
		t.Fatalf("stale apply changed generation: %+v", stt)
	}
}

func TestDraftTestDoesNotChangeGeneration(t *testing.T) {
	home := t.TempDir()
	st := store.New(home+"/.querion/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = []config.Profile{testProfile("local")}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	_, cl := startTestDaemon(t, st, tk)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	draft := testProfile("draft")
	draft.Connection.Host = "127.0.0.1"
	draft.Connection.Port = 1
	res, err := cl.Test(ctx, control.TestRequest{Name: "draft", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK {
		t.Fatal("expected the intentionally broken draft test to fail")
	}
	stt, err := cl.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 1 {
		t.Fatalf("draft test changed generation: %+v", stt)
	}
	if len(stt.Profiles) != 1 || stt.Profiles[0].Name != "local" {
		t.Fatalf("draft test changed profiles: %+v", stt.Profiles)
	}
}

func TestCorruptStoreStartsFailClosed(t *testing.T) {
	home := t.TempDir()
	dir := home + "/.querion"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/connections.json", []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	st := store.New(dir+"/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, cl := startTestDaemon(t, st, tk)
	stt, err := cl.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stt.StoreState != "corrupt" || len(stt.Profiles) != 0 {
		t.Fatalf("corrupt store status: %+v", stt)
	}
	if d.book == nil {
		t.Fatal("daemon logbook was not opened")
	}
	raw, err := os.ReadFile(d.book.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "corrupt") {
		t.Fatalf("daemon log missing store error: %s", raw)
	}
	if _, err := cl.Preview(context.Background()); err == nil {
		t.Fatal("expected corrupt store preview to fail")
	}
}
