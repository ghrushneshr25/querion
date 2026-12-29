package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st := store.New(filepath.Join(t.TempDir(), "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, config.Profile{
			Name: "local",
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 5432, Database: "app", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline", Password: "secret"},
			MaxRows:     1000,
		})
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	return st
}

func login(t *testing.T, srv *Server) (*httptest.Server, *http.Client, *url.URL) {
	t.Helper()
	ts := httptest.NewServer(srv.Handler())
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetPort(u.Port())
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
	resp, err := client.Get(ts.URL + "/login?token=" + srv.LoginToken())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status = %d", resp.StatusCode)
	}
	return ts, client, u
}

func request(t *testing.T, client *http.Client, method, url string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Querion-UI", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestWebUICloneConnectionCopiesStoredSecret(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts, client, _ := login(t, srv)
	defer ts.Close()

	status, state := request(t, client, http.MethodGet, ts.URL+"/api/state", nil)
	if status != http.StatusOK {
		t.Fatalf("state status = %d", status)
	}
	revision := state["store"].(map[string]any)["revision"].(string)
	source := state["profiles"].([]any)[0].(map[string]any)["profile"].(map[string]any)
	sourceID := source["id"].(string)
	if password, ok := source["credentials"].(map[string]any)["password"]; ok && password != "" {
		t.Fatal("state exposed source inline password")
	}

	status, out := request(t, client, http.MethodPost, ts.URL+"/api/connections", map[string]any{
		"expected_revision": revision,
		"clone_from":        sourceID,
		"profile": config.Profile{
			Name: "local-copy",
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 5432, Database: "app", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline"},
			MaxRows:     1000,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("clone create status = %d: %v", status, out)
	}
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	cloned, ok := snap.Config.ProfileByName("local-copy")
	if !ok {
		t.Fatal("cloned profile missing")
	}
	if cloned.Credentials.Password != "secret" {
		t.Fatalf("cloned password = %q, want source secret", cloned.Credentials.Password)
	}
	if cloned.ID == "" || cloned.ID == sourceID {
		t.Fatalf("cloned id = %q (source %q)", cloned.ID, sourceID)
	}

	// A missing clone source is rejected before creating the profile.
	status, _ = request(t, client, http.MethodPost, ts.URL+"/api/connections", map[string]any{
		"expected_revision": snap.Revision,
		"clone_from":        "missing-source",
		"profile": config.Profile{
			Name: "will-not-exist",
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 5432, Database: "app", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline"},
			MaxRows:     1000,
		},
	})
	if status != http.StatusNotFound {
		t.Fatalf("missing clone source status = %d, want 404", status)
	}
}

func TestWebUIStateAndCRUD(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts, client, _ := login(t, srv)
	defer ts.Close()

	status, state := request(t, client, http.MethodGet, ts.URL+"/api/state", nil)
	if status != http.StatusOK {
		t.Fatalf("state status = %d: %v", status, state)
	}
	profiles, _ := state["profiles"].([]any)
	if len(profiles) != 1 {
		t.Fatalf("profiles = %+v", profiles)
	}
	entry := profiles[0].(map[string]any)
	profile := entry["profile"].(map[string]any)
	credentials := profile["credentials"].(map[string]any)
	if password, ok := credentials["password"]; ok && password != "" {
		t.Fatalf("password was not redacted: %+v", credentials)
	}
	if entry["has_inline_secret"] != true {
		t.Fatalf("has_inline_secret = %v", entry["has_inline_secret"])
	}
	if profile["name"] != "local" {
		t.Fatalf("profile = %+v", profile)
	}
	revision := state["store"].(map[string]any)["revision"].(string)

	add := map[string]any{
		"expected_revision": revision,
		"profile": config.Profile{
			Name: "added",
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 5432, Database: "app", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline", Password: "${PGPASSWORD}"},
		},
	}
	status, saved := request(t, client, http.MethodPost, ts.URL+"/api/connections", add)
	if status != http.StatusOK {
		t.Fatalf("add status = %d: %v", status, saved)
	}

	_, state = request(t, client, http.MethodGet, ts.URL+"/api/state", nil)
	revision = state["store"].(map[string]any)["revision"].(string)
	profiles = state["profiles"].([]any)
	if len(profiles) != 2 {
		t.Fatalf("after add profiles = %+v", profiles)
	}
	var added map[string]any
	for _, raw := range profiles {
		e := raw.(map[string]any)
		p := e["profile"].(map[string]any)
		if p["name"] == "added" {
			added = p
		}
	}
	if added == nil {
		t.Fatal("added profile missing")
	}

	added["connection"].(map[string]any)["database"] = "changed"
	update := map[string]any{
		"expected_revision": revision,
		"profile_id":        added["id"],
		"profile":           added,
	}
	status, saved = request(t, client, http.MethodPost, ts.URL+"/api/connections/update", update)
	if status != http.StatusOK {
		t.Fatalf("update status = %d: %v", status, saved)
	}
	if !strings.Contains(string(mustJSON(saved)), "generation") && saved["apply_error"] != nil {
		t.Logf("apply result: %v", saved)
	}

	_, state = request(t, client, http.MethodGet, ts.URL+"/api/state", nil)
	revision = state["store"].(map[string]any)["revision"].(string)
	deleteReq := map[string]any{"expected_revision": revision, "profile_id": added["id"]}
	status, saved = request(t, client, http.MethodPost, ts.URL+"/api/connections/delete", deleteReq)
	if status != http.StatusOK {
		t.Fatalf("delete status = %d: %v", status, saved)
	}
}

func TestWebUILoginTokenIsOneUse(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := srv.LoginToken()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	srv.SetPort(u.Port())
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 2; i++ {
		resp, err := client.Get(ts.URL + "/login?token=" + token)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if i == 0 && resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("first login = %d", resp.StatusCode)
		}
		if i == 1 && resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("second login = %d", resp.StatusCode)
		}
	}
}

func TestWebUISPAFallbackAssetsAndAPIMisses(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts, client, _ := login(t, srv)
	defer ts.Close()

	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("index status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index content type = %q", ct)
	}
	if !strings.Contains(string(body), `<div id="root"></div>`) {
		t.Fatalf("index is not the React shell: %s", body)
	}
	if resp.Header.Get("Content-Security-Policy") == "" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("security headers missing: %v", resp.Header)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("index cache control = %q", resp.Header.Get("Cache-Control"))
	}

	// Client-side routes fall back to the SPA shell.
	for _, route := range []string{"/connections/new", "/connections/abc123/edit", "/status", "/some/deep/route"} {
		resp, err := client.Get(ts.URL + route)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `<div id="root"></div>`) {
			t.Fatalf("route %s: status=%d body=%s", route, resp.StatusCode, data)
		}
	}

	// Built assets are served and immutable.
	match := regexp.MustCompile(`/assets/[^"]+\.js`).FindString(string(body))
	if match == "" {
		t.Fatalf("no script asset referenced in %s", body)
	}
	resp, err = client.Get(ts.URL + match)
	if err != nil {
		t.Fatal(err)
	}
	assetBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(assetBody) == 0 {
		t.Fatalf("asset %s: status=%d len=%d", match, resp.StatusCode, len(assetBody))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("asset content type = %q", ct)
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset cache control = %q", resp.Header.Get("Cache-Control"))
	}

	// Missing static files and unknown APIs must not fall back to index.html.
	for _, path := range []string{"/assets/missing.js", "/assets/missing", "/missing.png", "/missing.js"} {
		resp, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s status = %d", path, resp.StatusCode)
		}
		if strings.Contains(string(data), `<div id="root"></div>`) {
			t.Fatalf("%s fell back to index.html", path)
		}
	}
	resp, err = client.Get(ts.URL + "/api/unknown")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown API status = %d", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("unknown API content type = %q", resp.Header.Get("Content-Type"))
	}
	if strings.Contains(string(data), `<div id="root"></div>`) {
		t.Fatalf("unknown API fell back to index.html: %s", data)
	}
}

func TestWebUIMethodNotAllowed(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts, client, _ := login(t, srv)
	defer ts.Close()

	// Fetch the shell to discover a real built asset.
	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	index, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	asset := regexp.MustCompile(`/assets/[^"]+\.js`).FindString(string(index))
	if asset == "" {
		t.Fatal("index did not reference a JS asset")
	}

	cases := []struct {
		method string
		path   string
		json   bool
	}{
		{http.MethodPost, "/", false},
		{http.MethodPost, asset, false},
		{http.MethodPost, "/api", true},
		{http.MethodPost, "/api/state", true},
		{http.MethodGet, "/api/connections", true},
		{http.MethodGet, "/api/connections/update", true},
		{http.MethodGet, "/api/connections/delete", true},
		{http.MethodGet, "/api/test", true},
		{http.MethodGet, "/api/apply", true},
		{http.MethodGet, "/assets/", false},
		{http.MethodPost, "/api/unknown", true},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(tc.method, ts.URL+tc.path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Querion-UI", "1")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := http.StatusMethodNotAllowed
		if tc.path == "/assets/" || tc.path == "/api/unknown" {
			want = http.StatusNotFound
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s status=%d want=%d body=%s", tc.method, tc.path, resp.StatusCode, want, data)
		}
		if strings.Contains(string(data), `<div id="root"></div>`) {
			t.Fatalf("%s %s fell back to index.html", tc.method, tc.path)
		}
		if tc.json && !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("%s %s content type=%q", tc.method, tc.path, resp.Header.Get("Content-Type"))
		}
	}
}

func TestWebUIAuthHostAndCSRFGuards(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts, client, _ := login(t, srv)
	defer ts.Close()

	// Unauthenticated requests are rejected, API as JSON.
	anon := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := anon.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous index status = %d", resp.StatusCode)
	}
	resp, err = anon.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous API status = %d", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("anonymous API content type = %q", resp.Header.Get("Content-Type"))
	}

	// Host header must match the configured host and port.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/", nil)
	req.Host = "evil.example"
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad host status = %d", resp.StatusCode)
	}

	// Mutating API calls require the CSRF header and same-origin Origin.
	body := strings.NewReader(`{"profile_id":"x"}`)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/test", body)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing CSRF header status = %d", resp.StatusCode)
	}
	body = strings.NewReader(`{"profile_id":"x"}`)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/test", body)
	req.Header.Set("X-Querion-UI", "1")
	req.Header.Set("Origin", "http://evil.example")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", resp.StatusCode)
	}
}

func TestWebUIWildcardHostGuard(t *testing.T) {
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetAddress("0.0.0.0", "8080")
	req := httptest.NewRequest(http.MethodGet, "http://192.0.2.10:8080/", nil)
	req.Host = "192.0.2.10:8080"
	if !srv.hostOK(req) {
		t.Fatal("wildcard bind should accept the requested interface host")
	}
	req.Host = "192.0.2.10:9999"
	if srv.hostOK(req) {
		t.Fatal("host guard accepted the wrong port")
	}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}
