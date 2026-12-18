package e2e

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

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/webui"
)

func inlineMockProfile(name, database string) config.Profile {
	p := mockProfile(name)
	p.Connection.Database = database
	p.Credentials = config.Credentials{Provider: "inline", Password: "${TEST_PG_PASSWORD}"}
	return p
}

func TestWebUIEndToEndWithMockedDaemon(t *testing.T) {
	env := newMockEnv()
	setMockEnv(env)
	registerMocks()
	t.Setenv("TEST_PG_PASSWORD", "pw-from-env")

	home := t.TempDir()
	st := seedStore(t, filepath.Join(home, ".querion", "connections.db"), inlineMockProfile("local", "app"))
	tk := defaultTestTokens()
	d, _ := startDaemonWith(t, home, st, tk, nil, nil)

	srv, err := webui.New(st, control.New(d.URL(), tk.Admin))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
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
	loginResp, err := client.Get(ts.URL + "/login?token=" + srv.LoginToken())
	if err != nil {
		t.Fatal(err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status = %d", loginResp.StatusCode)
	}

	do := func(method, path string, body any, csrfHeader bool) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, ts.URL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrfHeader {
			req.Header.Set("X-Querion-UI", "1")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, raw
	}
	decode := func(raw []byte, out any) {
		t.Helper()
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}

	type webState struct {
		Store struct {
			State       string `json:"state"`
			Revision    string `json:"revision"`
			ContentHash string `json:"content_hash"`
			Encrypted   bool   `json:"encrypted"`
			Error       string `json:"error"`
		} `json:"store"`
		Daemon struct {
			OK            bool   `json:"ok"`
			Generation    int    `json:"generation"`
			Version       string `json:"version"`
			StoreRevision string `json:"store_revision"`
			StoreState    string `json:"store_state"`
			Error         string `json:"error"`
		} `json:"daemon"`
		Profiles []struct {
			Profile         config.Profile `json:"profile"`
			HasInlineSecret bool           `json:"has_inline_secret"`
		} `json:"profiles"`
	}
	type savedResponse struct {
		Saved      bool   `json:"saved"`
		Applied    bool   `json:"applied"`
		Revision   string `json:"revision"`
		State      string `json:"state"`
		Generation int    `json:"generation"`
		ApplyError string `json:"apply_error"`
	}

	status, raw := do(http.MethodGet, "/api/state", nil, true)
	if status != http.StatusOK {
		t.Fatalf("state status=%d body=%s", status, raw)
	}
	if strings.Contains(string(raw), "pw-from-env") {
		t.Fatalf("state leaked the resolved password: %s", raw)
	}
	var state webState
	decode(raw, &state)
	if state.Store.State != "ready" || state.Store.Revision == "" || state.Store.ContentHash == "" {
		t.Fatalf("state store: %+v", state.Store)
	}
	if !state.Daemon.OK || state.Daemon.Generation != 1 || state.Daemon.Version != "test-version" || state.Daemon.StoreState != "ready" {
		t.Fatalf("state daemon: %+v", state.Daemon)
	}
	if len(state.Profiles) != 1 || state.Profiles[0].Profile.Name != "local" || state.Profiles[0].HasInlineSecret {
		t.Fatalf("state profiles: %+v", state.Profiles)
	}
	localID := state.Profiles[0].Profile.ID
	if localID == "" {
		t.Fatal("local profile has no id")
	}
	firstRevision, firstHash := state.Store.Revision, state.Store.ContentHash

	// Draft and saved profile tests go through the daemon's mocked engine.
	draft := inlineMockProfile("draft", "draftdb")
	status, raw = do(http.MethodPost, "/api/test", map[string]any{"profile": draft}, true)
	if status != http.StatusOK {
		t.Fatalf("draft test status=%d body=%s", status, raw)
	}
	var testRes control.TestResult
	decode(raw, &testRes)
	if !testRes.OK || !testRes.Draft || testRes.Name != "draft" || testRes.Error != "" {
		t.Fatalf("draft test result: %+v", testRes)
	}
	env.mu.Lock()
	lastConnect := env.connects[len(env.connects)-1]
	env.mu.Unlock()
	if lastConnect.Profile != "draft" || lastConnect.Database != "draftdb" || lastConnect.Password != "pw-from-env" {
		t.Fatalf("draft test connect: %+v", lastConnect)
	}
	status, raw = do(http.MethodPost, "/api/test", map[string]any{"profile_id": localID}, true)
	if status != http.StatusOK {
		t.Fatalf("saved test status=%d body=%s", status, raw)
	}
	testRes = control.TestResult{}
	decode(raw, &testRes)
	if !testRes.OK || testRes.Name != "local" || testRes.Error != "" {
		t.Fatalf("saved test result: %+v", testRes)
	}
	status, _ = do(http.MethodPost, "/api/test", map[string]any{"profile_id": "does-not-exist"}, true)
	if status != http.StatusNotFound {
		t.Fatalf("unknown test status = %d", status)
	}

	// Mutating requests without the UI header are rejected (CSRF boundary).
	status, _ = do(http.MethodPost, "/api/connections", map[string]any{}, false)
	if status != http.StatusForbidden {
		t.Fatalf("missing UI header status = %d", status)
	}

	// Add a profile, which saves and immediately applies a new generation.
	added := inlineMockProfile("web-added", "app")
	status, raw = do(http.MethodPost, "/api/connections", map[string]any{
		"expected_revision": state.Store.Revision,
		"profile":           added,
	}, true)
	if status != http.StatusOK {
		t.Fatalf("add status=%d body=%s", status, raw)
	}
	var saved savedResponse
	decode(raw, &saved)
	if !saved.Saved || !saved.Applied || saved.ApplyError != "" || saved.Generation != 2 || saved.State != "ready" {
		t.Fatalf("add response: %+v", saved)
	}
	status, raw = do(http.MethodGet, "/api/state", nil, true)
	if status != http.StatusOK {
		t.Fatalf("state after add status=%d", status)
	}
	decode(raw, &state)
	if len(state.Profiles) != 2 || state.Daemon.Generation != 2 || state.Store.Revision == firstRevision {
		t.Fatalf("state after add: %+v", state)
	}
	var addedProfile config.Profile
	for _, entry := range state.Profiles {
		if entry.Profile.Name == "web-added" {
			addedProfile = entry.Profile
		}
	}
	if addedProfile.ID == "" || addedProfile.ID == localID {
		t.Fatalf("added profile: %+v", addedProfile)
	}

	// Stale apply revision is rejected; current revision applies.
	status, raw = do(http.MethodPost, "/api/apply", map[string]any{
		"revision":     firstRevision,
		"content_hash": firstHash,
	}, true)
	if status != http.StatusConflict {
		t.Fatalf("stale apply status=%d body=%s", status, raw)
	}
	status, raw = do(http.MethodPost, "/api/apply", map[string]any{
		"revision":     state.Store.Revision,
		"content_hash": state.Store.ContentHash,
	}, true)
	if status != http.StatusOK {
		t.Fatalf("apply status=%d body=%s", status, raw)
	}
	var applied control.ReloadApply
	decode(raw, &applied)
	if !applied.Applied || applied.Generation != 3 {
		t.Fatalf("apply response: %+v", applied)
	}

	// Update keeps the profile ID and applies the change.
	updated := addedProfile
	updated.Connection.Database = "changed"
	status, raw = do(http.MethodPost, "/api/connections/update", map[string]any{
		"expected_revision": state.Store.Revision,
		"profile_id":        addedProfile.ID,
		"profile":           updated,
	}, true)
	if status != http.StatusOK {
		t.Fatalf("update status=%d body=%s", status, raw)
	}
	saved = savedResponse{}
	decode(raw, &saved)
	if !saved.Saved || !saved.Applied || saved.Generation != 4 {
		t.Fatalf("update response: %+v", saved)
	}
	status, raw = do(http.MethodGet, "/api/state", nil, true)
	if status != http.StatusOK {
		t.Fatalf("state after update status=%d", status)
	}
	decode(raw, &state)
	if state.Daemon.Generation != 4 || len(state.Profiles) != 2 {
		t.Fatalf("state after update: %+v", state)
	}
	for _, entry := range state.Profiles {
		if entry.Profile.Name == "web-added" {
			if entry.Profile.ID != addedProfile.ID || entry.Profile.Connection.Database != "changed" {
				t.Fatalf("updated profile: %+v", entry.Profile)
			}
		}
	}

	// Delete removes the profile and applies; a stale revision is rejected.
	status, raw = do(http.MethodPost, "/api/connections/delete", map[string]any{
		"expected_revision": state.Store.Revision,
		"profile_id":        localID,
	}, true)
	if status != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", status, raw)
	}
	saved = savedResponse{}
	decode(raw, &saved)
	if !saved.Saved || !saved.Applied || saved.Generation != 5 {
		t.Fatalf("delete response: %+v", saved)
	}
	status, raw = do(http.MethodGet, "/api/state", nil, true)
	if status != http.StatusOK {
		t.Fatalf("state after delete status=%d", status)
	}
	decode(raw, &state)
	if state.Daemon.Generation != 5 || len(state.Profiles) != 1 || state.Profiles[0].Profile.Name != "web-added" {
		t.Fatalf("state after delete: %+v", state)
	}
	status, _ = do(http.MethodPost, "/api/connections/delete", map[string]any{
		"expected_revision": state.Store.Revision,
		"profile_id":        "stale-id",
	}, true)
	if status != http.StatusNotFound {
		t.Fatalf("delete unknown status = %d", status)
	}
}
