package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secrets"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func defaultTestTokens() tokens.Set {
	return tokens.Set{Generation: "gen-1", MCP: "mcp-token-1", Admin: "admin-token-1"}
}

func seedStore(t *testing.T, path string, profiles ...config.Profile) *store.Store {
	t.Helper()
	st := store.New(path, &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profiles...)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	return st
}

func startDaemonWith(t *testing.T, home string, st *store.Store, tk tokens.Set, sec *secrets.Resolver, tunnel registry.TunnelRunner) (*server.Daemon, *control.Client) {
	t.Helper()
	registerMocks()
	d, err := server.New(server.Options{
		Addr:    "127.0.0.1:0",
		Version: "test-version",
		Home:    home,
		Store:   st,
		Tokens:  &tk,
		Secrets: sec,
		Tunnel:  tunnel,
		Logger:  log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = d.Run(ctx) }()
	t.Cleanup(func() { _ = d.Stop() })
	cl := control.New(d.URL(), tk.Admin)
	waitFor(t, "daemon health", func() bool {
		_, err := cl.Health(context.Background())
		return err == nil
	})
	return d, cl
}

type testDescriptor struct {
	Version           string `json:"version"`
	ControlAPIVersion int    `json:"control_api_version"`
	Instance          string `json:"instance"`
	Nonce             string `json:"nonce"`
	URL               string `json:"url"`
	Port              int    `json:"port"`
	TokenGeneration   string `json:"token_generation"`
}

func readTestDescriptor(t *testing.T, home string) testDescriptor {
	t.Helper()
	path := filepath.Join(home, ".querion", "server.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("descriptor mode = %o, want 0600", fi.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var d testDescriptor
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func adminRequest(t *testing.T, method, url, token string, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func apiStatus(t *testing.T, err error) (int, string) {
	t.Helper()
	var api *control.APIError
	if !errors.As(err, &api) {
		t.Fatalf("expected control APIError, got %T: %v", err, err)
	}
	return api.StatusCode, api.Kind
}

func TestDaemonLifecycleWithMockedBackends(t *testing.T) {
	env := newMockEnv()
	setMockEnv(env)
	registerMocks()
	home := t.TempDir()
	path := filepath.Join(home, ".querion", "connections.db")
	st := seedStore(t, path, mockProfile("mock"), secureSSMProfile("secure"))
	tk := defaultTestTokens()
	sm := &mockSecrets{}
	tunnel := &mockTunnel{port: 15432}
	d, cl := startDaemonWith(t, home, st, tk, secrets.NewResolver(sm), tunnel)
	ctx := context.Background()

	// Descriptor and status reflect the running daemon and store.
	desc := readTestDescriptor(t, home)
	if desc.Version != "test-version" || desc.ControlAPIVersion != control.APIVersion || desc.TokenGeneration != tk.Generation {
		t.Fatalf("descriptor: %+v", desc)
	}
	if desc.URL != d.URL() || desc.Nonce == "" || desc.Instance == "" {
		t.Fatalf("descriptor identity: %+v", desc)
	}
	nonce, err := cl.Health(ctx)
	if err != nil || nonce != desc.Nonce {
		t.Fatalf("health nonce=%q desc=%q err=%v", nonce, desc.Nonce, err)
	}
	stt, err := cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Version != "test-version" || stt.ControlAPIVersion != control.APIVersion ||
		stt.Generation != 1 || stt.StoreState != "ready" || stt.Encryption != "none" ||
		stt.PID != os.Getpid() || stt.URL != d.URL()+"/mcp" {
		t.Fatalf("status: %+v", stt)
	}
	if len(stt.Profiles) != 2 {
		t.Fatalf("profiles: %+v", stt.Profiles)
	}
	byName := map[string]control.ProfileInfo{}
	for _, p := range stt.Profiles {
		if p.ID == "" {
			t.Fatalf("profile missing id: %+v", p)
		}
		byName[p.Name] = p
	}
	if byName["mock"].Engine != mockEngine || byName["mock"].Database != "app" || byName["mock"].MaxRows != 100 {
		t.Fatalf("mock profile info: %+v", byName["mock"])
	}
	if byName["secure"].AllowWrites || byName["secure"].MaxRows != 50 {
		t.Fatalf("secure profile info: %+v", byName["secure"])
	}

	// Auth, host, method, and query-string token boundaries.
	if resp := adminRequest(t, http.MethodGet, d.URL()+"/status", tk.MCP, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("MCP token on /status = %d", resp.StatusCode)
	}
	if resp := adminRequest(t, http.MethodGet, d.URL()+"/status?token="+tk.Admin, "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query-string token status = %d", resp.StatusCode)
	}
	if resp := adminRequest(t, http.MethodPost, d.URL()+"/status", tk.Admin, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /status = %d", resp.StatusCode)
	}
	if resp := adminRequest(t, http.MethodGet, d.URL()+"/shutdown", tk.Admin, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /shutdown = %d", resp.StatusCode)
	}

	// Saved and draft connection tests use the mocked engine without changing
	// the daemon generation.
	res, err := cl.Test(ctx, control.TestRequest{Name: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Draft || res.Name != "mock" || res.Error != "" {
		t.Fatalf("saved test result: %+v", res)
	}
	draft := mockProfile("draft")
	draft.Connection.Database = "draftdb"
	res, err = cl.Test(ctx, control.TestRequest{Name: "draft", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || !res.Draft {
		t.Fatalf("draft test result: %+v", res)
	}
	env.mu.Lock()
	connects := append([]registry.ConnectParams(nil), env.connects...)
	env.mu.Unlock()
	foundDraft := false
	for _, c := range connects {
		if c.Profile == "draft" && c.Database == "draftdb" && c.User == "appuser" && c.Password == "app-secret" {
			foundDraft = true
		}
	}
	if !foundDraft {
		t.Fatalf("draft connect params missing: %+v", connects)
	}
	// Draft validation failure is reported without saving or reloading.
	badDraft := mockProfile("bad")
	badDraft.Connection.Database = ""
	res, err = cl.Test(ctx, control.TestRequest{Name: "bad", Draft: &badDraft})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Error == "" {
		t.Fatalf("invalid draft test result: %+v", res)
	}
	// Backend failure surfaces the database error kind.
	env.mu.Lock()
	env.connectErr = errors.New("simulated connect failure")
	env.mu.Unlock()
	res, err = cl.Test(ctx, control.TestRequest{Name: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.ErrorKind != "database" || !strings.Contains(res.Error, "simulated connect failure") {
		t.Fatalf("failing test result: %+v", res)
	}
	env.mu.Lock()
	env.connectErr = nil
	env.mu.Unlock()
	// Unknown saved profiles list what is available.
	res, err = cl.Test(ctx, control.TestRequest{Name: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.ErrorKind != "unknown_profile" || !strings.Contains(res.Error, "mock") || !strings.Contains(res.Error, "secure") {
		t.Fatalf("unknown profile test result: %+v", res)
	}

	// SSM tunnel + Secrets Manager profile: tunnel and secret mock are used and
	// the resolved credentials reach the engine.
	res, err = cl.Test(ctx, control.TestRequest{Name: "secure"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Error != "" {
		t.Fatalf("secure test result: %+v", res)
	}
	sm.mu.Lock()
	secretCalls := append([]mockSecretCall(nil), sm.calls...)
	sm.mu.Unlock()
	if len(secretCalls) != 1 {
		t.Fatalf("secret fetch calls = %+v", secretCalls)
	}
	wantCall := mockSecretCall{
		profile:  "querion-dev",
		region:   "us-east-1",
		secretID: "arn:aws:secretsmanager:us-east-1:123456789012:secret:querion/test",
		stage:    "AWSCURRENT",
	}
	if secretCalls[0] != wantCall {
		t.Fatalf("secret fetch call = %+v, want %+v", secretCalls[0], wantCall)
	}
	tunnel.mu.Lock()
	tunnelCalls := append([]registry.TunnelProfile(nil), tunnel.calls...)
	stops := tunnel.stops
	tunnel.mu.Unlock()
	if len(tunnelCalls) != 1 {
		t.Fatalf("tunnel calls = %+v", tunnelCalls)
	}
	tp := tunnelCalls[0]
	if tp.Target != "i-0123456789abcdef0" || tp.DocumentName != "AWS-StartPortForwardingSessionToRemoteHost" ||
		tp.AWSProfile != "querion-dev" || tp.AWSRegion != "us-east-1" {
		t.Fatalf("tunnel profile = %+v", tp)
	}
	if tp.Parameters["localPortNumber"] != "15432" || tp.Parameters["host"] != "db.internal" || tp.Parameters["portNumber"] != "5432" {
		t.Fatalf("tunnel parameters = %+v", tp.Parameters)
	}
	if stops < 1 {
		t.Fatalf("tunnel was not stopped after the test session closed")
	}
	env.mu.Lock()
	var secureConn *registry.ConnectParams
	for i := range env.connects {
		if env.connects[i].Profile == "secure" {
			c := env.connects[i]
			secureConn = &c
		}
	}
	env.mu.Unlock()
	if secureConn == nil {
		t.Fatal("secure profile never connected")
	}
	if secureConn.Host != "127.0.0.1" || secureConn.Port != 15432 || secureConn.Database != "app" ||
		secureConn.User != "secret-user" || secureConn.Password != "secret-pass" ||
		secureConn.SSLMode != "verify-full" || secureConn.TLSServerName != "db.internal" {
		t.Fatalf("secure connect params = %+v", *secureConn)
	}

	// Database discovery works for saved and draft profiles and does not
	// change the daemon generation.
	list, err := cl.ListDatabases(ctx, control.TestRequest{Name: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	if list.MaintenanceDatabase != "postgres" || !reflect.DeepEqual(list.Databases, []string{"app", "analytics", "reporting"}) {
		t.Fatalf("databases: %+v", list)
	}
	draftDB := mockProfile("draftdb")
	list, err = cl.ListDatabases(ctx, control.TestRequest{Name: "draftdb", Draft: &draftDB})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Databases) != 3 {
		t.Fatalf("draft databases: %+v", list)
	}
	// Discovery reports failures and unknown profiles as API errors.
	env.mu.Lock()
	env.connectErr = errors.New("discovery backend offline")
	env.mu.Unlock()
	_, err = cl.ListDatabases(ctx, control.TestRequest{Name: "mock"})
	if status, kind := apiStatus(t, err); status != http.StatusUnprocessableEntity || kind != "database" {
		t.Fatalf("discovery failure status=%d kind=%q err=%v", status, kind, err)
	}
	env.mu.Lock()
	env.connectErr = nil
	env.mu.Unlock()
	_, err = cl.ListDatabases(ctx, control.TestRequest{Name: "nope"})
	if status, kind := apiStatus(t, err); status != http.StatusUnprocessableEntity || kind != "unknown_profile" {
		t.Fatalf("unknown discovery status=%d kind=%q", status, kind)
	}

	stt, err = cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 1 || len(stt.Profiles) != 2 {
		t.Fatalf("tests changed daemon generation: %+v", stt)
	}

	// Reload preview/apply reports added, changed, and removed profiles and
	// bumps the generation.
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		kept := make([]config.Profile, 0, len(c.Profiles))
		for _, p := range c.Profiles {
			switch p.Name {
			case "secure":
				continue
			case "mock":
				p.Connection.Database = "app2"
			}
			kept = append(kept, p)
		}
		c.Profiles = append(kept, mockProfile("added"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	preview, err := cl.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantDiff := control.Diff{
		Added:            []string{"added"},
		Removed:          []string{"secure"},
		Changed:          []string{"mock"},
		SecurityRelevant: true,
		SecurityDetail:   []string{"added (added)", "mock", "secure (removed)"},
	}
	if !reflect.DeepEqual(preview.Diff, wantDiff) || preview.Generation != 1 {
		t.Fatalf("preview: gen=%d diff=%+v", preview.Generation, preview.Diff)
	}
	// A wrong preview hash is rejected without reloading.
	_, err = cl.Apply(ctx, preview.StoreRevision, "wrong-hash")
	if status, kind := apiStatus(t, err); status != http.StatusConflict || kind != "conflict" {
		t.Fatalf("wrong hash apply status=%d kind=%q", status, kind)
	}
	applied, err := cl.Apply(ctx, preview.StoreRevision, preview.ContentHash)
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || applied.Generation != 2 || !reflect.DeepEqual(applied.Diff, wantDiff) {
		t.Fatalf("apply: %+v", applied)
	}
	stt, err = cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 2 || len(stt.Profiles) != 2 || stt.StoreRevision != preview.StoreRevision {
		t.Fatalf("status after apply: %+v", stt)
	}
	// A stale preview is rejected and leaves the generation untouched.
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, mockProfile("third"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	_, err = cl.Apply(ctx, preview.StoreRevision, preview.ContentHash)
	if status, kind := apiStatus(t, err); status != http.StatusConflict || kind != "conflict" {
		t.Fatalf("stale apply status=%d kind=%q", status, kind)
	}
	stt, err = cl.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 2 {
		t.Fatalf("stale apply changed generation: %+v", stt)
	}

	// Token rotation invalidates the old admin token and updates the
	// descriptor and local token file.
	rotated, err := cl.RotateTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.TokenGeneration == "" || rotated.TokenGeneration == tk.Generation {
		t.Fatalf("rotate result: %+v", rotated)
	}
	if _, err := cl.Status(ctx); err == nil {
		t.Fatal("old admin token still accepted after rotation")
	} else if status, _ := apiStatus(t, err); status != http.StatusUnauthorized {
		t.Fatalf("old token status = %d", status)
	}
	loaded, err := tokens.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Generation != rotated.TokenGeneration || loaded.Admin == tk.Admin || loaded.MCP == tk.MCP {
		t.Fatalf("rotated tokens: %+v", loaded)
	}
	cl = control.New(d.URL(), loaded.Admin)
	if _, err := cl.Status(ctx); err != nil {
		t.Fatalf("new admin token rejected: %v", err)
	}
	if desc := readTestDescriptor(t, home); desc.TokenGeneration != rotated.TokenGeneration {
		t.Fatalf("descriptor token generation = %q", desc.TokenGeneration)
	}

	// Shutdown marks the daemon unavailable and removes its descriptor.
	if err := cl.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "daemon shutdown", func() bool {
		_, err := cl.Health(context.Background())
		return err != nil
	})
	waitFor(t, "descriptor removal", func() bool {
		_, err := os.Stat(filepath.Join(home, ".querion", "server.json"))
		return os.IsNotExist(err)
	})
}

func TestDaemonStartLockAllowsOnlyOneInstance(t *testing.T) {
	registerMocks()
	home := t.TempDir()
	seedStore(t, filepath.Join(home, ".querion", "connections.db"), mockProfile("mock"))
	tk := defaultTestTokens()
	d, _ := startDaemonWith(t, home, store.New(filepath.Join(home, ".querion", "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}}), tk, nil, nil)

	secondTokens := tokens.Set{Generation: "gen-2", MCP: "mcp-2", Admin: "admin-2"}
	_, err := server.New(server.Options{
		Home:   home,
		Store:  store.New(filepath.Join(home, ".querion", "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}}),
		Tokens: &secondTokens,
		Logger: log.New(io.Discard, "", 0),
	})
	if err == nil || !strings.Contains(err.Error(), "another querion daemon is running") {
		t.Fatalf("second daemon start error = %v", err)
	}
	if err := d.Stop(); err != nil {
		t.Fatal(err)
	}
	// Once the first daemon stops, the start lock is released.
	d2, err := server.New(server.Options{
		Home:   home,
		Store:  store.New(filepath.Join(home, ".querion", "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}}),
		Tokens: &secondTokens,
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatalf("restart after stop: %v", err)
	}
	_ = d2.Stop()
}
