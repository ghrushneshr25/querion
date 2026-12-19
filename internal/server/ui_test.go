package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func uiTestStore(t *testing.T, home string) *store.Store {
	t.Helper()
	st := store.New(filepath.Join(home, ".querion", "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, testProfile("local"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	return st
}

func waitDaemonHealth(t *testing.T, d *Daemon, tk tokens.Set) *control.Client {
	t.Helper()
	cl := control.New(d.URL(), tk.Admin)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := cl.Health(context.Background()); err == nil {
			return cl
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon did not become healthy")
	return nil
}

func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func TestDaemonUIDisabledByDefault(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	st := uiTestStore(t, home)
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, err := New(Options{Home: home, Store: st, Tokens: &tk, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if d.UIEnabled() {
		t.Fatal("UI must be disabled unless explicitly requested")
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- d.Run(ctx) }()
	cl := waitDaemonHealth(t, d, tk)
	if _, err := cl.Status(context.Background()); err != nil {
		t.Fatalf("control API: %v", err)
	}

	base := "http://" + d.ListenerAddr().String()
	for _, path := range []string{"/", "/login", "/api/state"} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		drainClose(resp)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404 when UI is disabled", path, resp.StatusCode)
		}
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not shut down")
	}
	_ = d.Stop()
}

func TestDaemonServesEmbeddedUIAlongsideControlAPI(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	st := uiTestStore(t, home)
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, err := New(Options{Home: home, Store: st, Tokens: &tk, Version: "test", UI: true})
	if err != nil {
		t.Fatal(err)
	}
	if !d.UIEnabled() || d.UILoginToken() == "" {
		t.Fatal("UI was not enabled or login token missing")
	}
	if d.ListenerAddr().(*net.TCPAddr).Port == 0 {
		t.Fatal("listener has port 0")
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- d.Run(ctx) }()
	cl := waitDaemonHealth(t, d, tk)
	t.Cleanup(func() { _ = d.Stop() })

	// The existing bearer-protected daemon API remains available.
	if _, err := cl.Status(context.Background()); err != nil {
		t.Fatalf("daemon control status: %v", err)
	}
	base := "http://" + d.ListenerAddr().String()

	// UI routes require the session cookie.
	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	drainClose(resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous UI status = %d", resp.StatusCode)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err = client.Get(base + "/login?token=" + d.UILoginToken())
	if err != nil {
		t.Fatal(err)
	}
	drainClose(resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status = %d", resp.StatusCode)
	}

	resp, err = client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	index, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("index status = %d: %s", resp.StatusCode, index)
	}
	if !strings.Contains(string(index), `<div id="root"></div>`) {
		t.Fatalf("index is not the React shell: %s", index)
	}
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("security headers missing: %v", resp.Header)
	}

	// SPA fallback works for client routes.
	resp, err = client.Get(base + "/connections/some-id/edit")
	if err != nil {
		t.Fatal(err)
	}
	spa, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(spa), `<div id="root"></div>`) {
		t.Fatalf("SPA fallback: status=%d body=%s", resp.StatusCode, spa)
	}

	// Built static asset is served from the embed.
	asset := regexp.MustCompile(`/assets/[^"]+\.js`).FindString(string(index))
	if asset == "" {
		t.Fatal("index did not reference a JS asset")
	}
	resp, err = client.Get(base + asset)
	if err != nil {
		t.Fatal(err)
	}
	assetBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(assetBody) == 0 ||
		!strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("asset %s: status=%d type=%q len=%d", asset, resp.StatusCode, resp.Header.Get("Content-Type"), len(assetBody))
	}

	// UI API uses the session cookie and the existing CSRF header.
	req, _ := http.NewRequest(http.MethodGet, base+"/api/state", nil)
	req.Header.Set("X-Querion-UI", "1")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Profiles []struct {
			Profile struct {
				Name string `json:"name"`
			} `json:"profile"`
		} `json:"profiles"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&state)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(state.Profiles) != 1 || state.Profiles[0].Profile.Name != "local" {
		t.Fatalf("state status=%d profiles=%+v", resp.StatusCode, state.Profiles)
	}

	// Unknown API and missing static files do not fall back to index.html.
	req, _ = http.NewRequest(http.MethodGet, base+"/api/unknown", nil)
	req.Header.Set("X-Querion-UI", "1")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	notFound, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
		strings.Contains(string(notFound), `<div id="root"></div>`) {
		t.Fatalf("unknown API: status=%d type=%q body=%s", resp.StatusCode, resp.Header.Get("Content-Type"), notFound)
	}
	resp, err = client.Get(base + "/missing.js")
	if err != nil {
		t.Fatal(err)
	}
	missing, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || strings.Contains(string(missing), `<div id="root"></div>`) {
		t.Fatalf("missing static: status=%d body=%s", resp.StatusCode, missing)
	}

	// SIGINT/SIGTERM style cancellation shuts down the listener, releases the
	// start lock, and removes the descriptor.
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not shut down")
	}
	if _, err := os.Stat(filepath.Join(home, ".querion", "server.json")); !os.IsNotExist(err) {
		t.Fatalf("descriptor still exists after shutdown: %v", err)
	}
	if _, err := cl.Health(context.Background()); err == nil {
		t.Fatal("daemon still answered health after shutdown")
	}
	// The start lock was released, so a new daemon can start on the same home.
	restarted, err := New(Options{Home: home, Store: st, Tokens: &tk, Version: "test", UI: true})
	if err != nil {
		t.Fatalf("restart after graceful shutdown: %v", err)
	}
	if err := restarted.Stop(); err != nil {
		t.Fatalf("stop restarted daemon: %v", err)
	}
}

func TestTokenRotationRefreshesEmbeddedDashboardControlClient(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	t.Setenv("QUERION_TOKEN_FILE", filepath.Join(home, ".querion", "tokens.json"))
	st := uiTestStore(t, home)
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	d, err := New(Options{Home: home, Store: st, Tokens: &tk, Version: "test", UI: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = d.Run(ctx) }()
	cl := waitDaemonHealth(t, d, tk)
	t.Cleanup(func() { _ = d.Stop() })

	base := "http://" + d.ListenerAddr().String()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(base + "/login?token=" + d.UILoginToken())
	if err != nil {
		t.Fatal(err)
	}
	drainClose(resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status = %d", resp.StatusCode)
	}
	uiState := func() map[string]any {
		req, _ := http.NewRequest(http.MethodGet, base+"/api/state", nil)
		req.Header.Set("X-Querion-UI", "1")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("state status = %d: %v", resp.StatusCode, out)
		}
		return out
	}
	if daemon, _ := uiState()["daemon"].(map[string]any); daemon["ok"] != true {
		t.Fatalf("initial daemon state = %v", daemon)
	}
	if _, err := cl.RotateTokens(ctx); err != nil {
		t.Fatalf("rotate tokens: %v", err)
	}
	rotated, err := tokens.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.New(d.URL(), tk.Admin).Status(ctx); err == nil {
		t.Fatal("old admin token still accepted after rotation")
	}
	if _, err := control.New(d.URL(), rotated.Admin).Status(ctx); err != nil {
		t.Fatalf("new admin token rejected: %v", err)
	}
	if daemon, _ := uiState()["daemon"].(map[string]any); daemon["ok"] != true {
		t.Fatalf("daemon state after rotation = %v", daemon)
	}
}

func TestDaemonPortConflictAndLockRelease(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	st := uiTestStore(t, home)
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_, err = New(Options{Home: home, Store: st, Tokens: &tk, Addr: ln.Addr().String(), UI: true})
	if err == nil {
		t.Fatal("expected a port conflict error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "address already in use") {
		t.Fatalf("port conflict error = %v", err)
	}
	_ = ln.Close()

	// The failed startup must release the daemon lock and clean up its state.
	d, err := New(Options{Home: home, Store: st, Tokens: &tk, Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("daemon could not start after conflict on port %d: %v", port, err)
	}
	_ = d.Stop()
}

func TestDaemonBindHostValidation(t *testing.T) {
	t.Setenv("TEST_PG_PASSWORD", "test")
	home := t.TempDir()
	st := uiTestStore(t, home)
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	if _, err := New(Options{Home: home, Store: st, Tokens: &tk, Addr: "192.0.2.10:0"}); err == nil ||
		!strings.Contains(err.Error(), "must bind localhost") {
		t.Fatalf("specific non-local bind error = %v", err)
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:0", "0.0.0.0:0"} {
		d, err := New(Options{Home: home, Store: st, Tokens: &tk, Addr: addr, UI: true})
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		if d.UIEnabled() && d.UILoginToken() == "" {
			t.Fatalf("%s: UI login token missing", addr)
		}
		_ = d.Stop()
	}
}
