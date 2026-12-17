package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st := store.New(filepath.Join(t.TempDir(), "connections.json"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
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
		resp.Body.Close()
		if i == 0 && resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("first login = %d", resp.StatusCode)
		}
		if i == 1 && resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("second login = %d", resp.StatusCode)
		}
	}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}
