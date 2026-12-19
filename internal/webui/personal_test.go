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
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/personal"
)

func personalTestServer(t *testing.T, mode string) (*Server, *httptest.Server, string) {
	t.Helper()
	st := testStore(t)
	srv, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	credFile := filepath.Join(t.TempDir(), "personal-auth.json")
	if mode == "password" {
		if err := personal.SetCredentials(credFile, "alice", "correct-horse"); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.ConfigurePersonal(mode, credFile); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetAddress(u.Hostname(), u.Port())
	return srv, ts, credFile
}

func jsonRequest(t *testing.T, client *http.Client, method, target string, body any, headers map[string]string) (int, map[string]any, *http.Response) {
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
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, resp
}

func TestWebUIPersonalPasswordAuth(t *testing.T) {
	_, ts, _ := personalTestServer(t, "password")
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	if status, _, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/state", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated state status = %d", status)
	}
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/auth/local/login", map[string]string{"username": "alice", "password": "wrong"}, nil); status != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", status)
	}

	form := strings.NewReader(url.Values{"username": {"alice"}, "password": {"correct-horse"}}.Encode())
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/auth/local/login", form)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("form login status = %d", resp.StatusCode)
	}

	status, state, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/state", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("authenticated state status = %d", status)
	}
	profiles, _ := state["profiles"].([]any)
	if len(profiles) != 1 {
		t.Fatalf("profiles = %+v", profiles)
	}
	if lvl := profiles[0].(map[string]any)["access_level"]; lvl != "full" {
		t.Fatalf("personal access_level = %v", lvl)
	}

	revision := state["store"].(map[string]any)["revision"].(string)
	payload := map[string]any{
		"expected_revision": revision,
		"profile_id":        profiles[0].(map[string]any)["profile"].(map[string]any)["id"],
	}
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/api/connections/delete", payload, nil); status != http.StatusForbidden {
		t.Fatalf("mutation without UI header status = %d", status)
	}
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/api/connections/delete", payload, map[string]string{"X-Querion-UI": "1", "Origin": "http://evil.example"}); status != http.StatusForbidden {
		t.Fatalf("cross-origin mutation status = %d", status)
	}

	status, out, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/does-not-exist", nil, nil)
	if status != http.StatusNotFound || out["error"] == nil {
		t.Fatalf("unknown API path status=%d body=%v", status, out)
	}
	status, out, _ = jsonRequest(t, client, http.MethodGet, ts.URL+"/auth/providers", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("auth/providers status = %d", status)
	}
	if items, ok := out["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("auth/providers body = %v", out)
	}
}

func TestWebUIPersonalNoneModeCSRF(t *testing.T) {
	_, ts, _ := personalTestServer(t, "none")
	defer ts.Close()
	client := ts.Client()
	if status, _, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/state", nil, nil); status != http.StatusOK {
		t.Fatalf("none-mode state status = %d", status)
	}
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/api/connections/delete", map[string]any{"profile_id": "x"}, nil); status != http.StatusForbidden {
		t.Fatalf("none-mode mutation without CSRF header status = %d", status)
	}
}
