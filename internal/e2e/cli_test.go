package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/cli"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func runCLI(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := cli.NewRoot(&out, &errOut, strings.NewReader(stdin))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

func mustCLI(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, errOut, err := runCLI(t, stdin, args...)
	if err != nil {
		t.Fatalf("querion %s: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errOut)
	}
	return out
}

func startCLIDaemon(t *testing.T, home string) *server.Daemon {
	t.Helper()
	registerMocks()
	st := store.New(filepath.Join(home, ".querion", "connections.db"), store.KeychainProvider{})
	d, err := server.New(server.Options{
		Version: "test-version",
		Home:    home,
		Store:   st,
		Logger:  log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = d.Run(ctx) }()
	t.Cleanup(func() { _ = d.Stop() })
	waitFor(t, "daemon health", func() bool {
		_, err := control.New(d.URL(), "").Health(context.Background())
		return err == nil
	})
	return d
}

func daemonStatus(t *testing.T) *control.Status {
	t.Helper()
	out := mustCLI(t, "", "--json", "status")
	var stt control.Status
	if err := json.Unmarshal([]byte(out), &stt); err != nil {
		t.Fatalf("decode status: %v: %s", err, out)
	}
	return &stt
}

func writeProfileJSON(t *testing.T, p config.Profile) string {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCLIEndToEndWithMockedDaemon(t *testing.T) {
	env := newMockEnv()
	setMockEnv(env)
	registerMocks()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := startCLIDaemon(t, home)

	// status and endpoint talk to the running daemon via descriptor + tokens.
	stt := daemonStatus(t)
	if stt.Version != "test-version" || stt.Generation != 1 || stt.StoreState != "empty" || len(stt.Profiles) != 0 {
		t.Fatalf("initial status: %+v", stt)
	}
	var endpoint struct {
		URL       string `json:"url"`
		Transport string `json:"transport"`
		Auth      string `json:"auth"`
	}
	if err := json.Unmarshal([]byte(mustCLI(t, "", "--json", "endpoint")), &endpoint); err != nil {
		t.Fatal(err)
	}
	if endpoint.URL != d.URL()+"/mcp" || endpoint.Transport != "streamable-http" || endpoint.Auth != "bearer" {
		t.Fatalf("endpoint: %+v", endpoint)
	}

	// Add validates the draft through the daemon's mocked engine, saves, and
	// applies the new generation.
	local := mockProfile("local")
	local.MaxRows = 50
	out := mustCLI(t, "", "--json", "connections", "add", "--from-json", writeProfileJSON(t, local))
	var saved struct {
		State     string `json:"state"`
		Revision  string `json:"revision"`
		Encrypted bool   `json:"encrypted"`
	}
	if err := json.Unmarshal([]byte(out), &saved); err != nil {
		t.Fatalf("add output: %v: %s", err, out)
	}
	if saved.State != "ready" || saved.Revision == "" || saved.Encrypted {
		t.Fatalf("add saved: %+v", saved)
	}
	stt = daemonStatus(t)
	if stt.Generation != 2 || len(stt.Profiles) != 1 || stt.Profiles[0].Name != "local" || stt.Profiles[0].ID == "" {
		t.Fatalf("status after add: %+v", stt)
	}
	localID := stt.Profiles[0].ID

	replica := mockProfile("replica")
	replica.Connection.Database = "replica"
	mustCLI(t, "", "--json", "connections", "add", "--from-json", writeProfileJSON(t, replica))
	if stt = daemonStatus(t); stt.Generation != 3 || len(stt.Profiles) != 2 {
		t.Fatalf("status after second add: %+v", stt)
	}

	// Duplicate add is rejected before touching the store.
	_, _, err := runCLI(t, "", "--json", "connections", "add", "--from-json", writeProfileJSON(t, local))
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate add error = %v", err)
	}
	// A profile that fails validation through the daemon is not saved.
	env.mu.Lock()
	env.connectErr = errors.New("mock database unreachable")
	env.mu.Unlock()
	bad := mockProfile("bad")
	_, _, err = runCLI(t, "", "--json", "connections", "add", "--from-json", writeProfileJSON(t, bad))
	if err == nil || !strings.Contains(err.Error(), "mock database unreachable") {
		t.Fatalf("invalid add error = %v", err)
	}
	env.mu.Lock()
	env.connectErr = nil
	env.mu.Unlock()
	if stt = daemonStatus(t); stt.Generation != 3 || len(stt.Profiles) != 2 {
		t.Fatalf("failed adds changed daemon: %+v", stt)
	}

	// list/show expose metadata and never secret values.
	out = mustCLI(t, "", "--json", "connections", "list")
	if strings.Contains(out, "app-secret") {
		t.Fatalf("connections list leaked a password: %s", out)
	}
	var listed struct {
		Connections []struct {
			ID                 string `json:"id"`
			Name               string `json:"name"`
			Engine             string `json:"engine"`
			Database           string `json:"database"`
			MaxRows            int    `json:"max_rows"`
			CredentialProvider string `json:"credential_provider"`
			HasInlinePassword  bool   `json:"has_inline_password"`
		} `json:"connections"`
		State    string `json:"state"`
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Connections) != 2 || listed.State != "ready" || listed.Revision == "" {
		t.Fatalf("connections list: %+v", listed)
	}
	if c := listed.Connections[0]; c.Name != "local" || c.Engine != mockEngine || c.Database != "app" || c.MaxRows != 50 || c.HasInlinePassword || c.CredentialProvider != mockCredential || c.ID != localID {
		t.Fatalf("listed local: %+v", c)
	}
	out = mustCLI(t, "", "connections", "show", "local")
	if strings.Contains(out, "app-secret") {
		t.Fatalf("connections show leaked a password: %s", out)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	if shown["id"] != localID || shown["name"] != "local" || shown["engine"] != mockEngine || shown["database"] != "app" {
		t.Fatalf("connections show: %+v", shown)
	}

	// test uses the daemon; failures map to stable exit codes.
	out = mustCLI(t, "", "--json", "connections", "test", "local")
	var testRes control.TestResult
	if err := json.Unmarshal([]byte(out), &testRes); err != nil {
		t.Fatal(err)
	}
	if !testRes.OK || testRes.Name != "local" || testRes.Error != "" {
		t.Fatalf("connections test local: %+v", testRes)
	}
	out, _, err = runCLI(t, "", "connections", "test", "ghost")
	if err == nil || cli.ExitCode(err) != cli.ExitInvalid || !strings.Contains(out, "ok=false") {
		t.Fatalf("connections test ghost: out=%q err=%v code=%d", out, err, cli.ExitCode(err))
	}

	// Edit preserves the immutable profile ID, updates fields, and applies.
	savedOut := mustCLI(t, "", "--json", "connections", "edit", "local", "--database", "app2", "--allow-writes", "--max-rows", "25")
	if !strings.Contains(savedOut, `"state": "ready"`) {
		t.Fatalf("edit output: %s", savedOut)
	}
	stt = daemonStatus(t)
	if stt.Generation != 4 {
		t.Fatalf("generation after edit: %+v", stt)
	}
	var localInfo control.ProfileInfo
	for _, p := range stt.Profiles {
		if p.Name == "local" {
			localInfo = p
		}
	}
	if localInfo.ID != localID || localInfo.Database != "app2" || !localInfo.AllowWrites || localInfo.MaxRows != 25 {
		t.Fatalf("edited profile: %+v", localInfo)
	}
	// The edited profile still tests/connects through the daemon; inspect the
	// connect params observed by the mock.
	mustCLI(t, "", "--json", "connections", "test", "local")
	env.mu.Lock()
	lastConnect := env.connects[len(env.connects)-1]
	env.mu.Unlock()
	if lastConnect.Profile != "local" || lastConnect.Database != "app2" || lastConnect.User != "appuser" || lastConnect.Password != "app-secret" {
		t.Fatalf("edited test connect params: %+v", lastConnect)
	}

	// Remove requires confirmation unless --yes, then applies the generation.
	if _, _, err := runCLI(t, "", "connections", "remove", "replica"); err == nil {
		t.Fatal("remove without --yes should fail in a non-interactive session")
	}
	mustCLI(t, "", "--json", "connections", "remove", "replica", "--yes")
	if stt = daemonStatus(t); stt.Generation != 5 || len(stt.Profiles) != 1 || stt.Profiles[0].Name != "local" {
		t.Fatalf("status after remove: %+v", stt)
	}
	if _, _, err := runCLI(t, "", "connections", "remove", "ghost", "--yes"); err == nil || !strings.Contains(err.Error(), "unknown profile") {
		t.Fatalf("remove unknown error = %v", err)
	}

	// import --merge adds only new profiles and rejects duplicates.
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "legacy.json")
	imported := mockProfile("imported")
	imported.Connection.Database = "legacy"
	legacyRaw, _ := json.Marshal(config.Config{Profiles: []config.Profile{imported}})
	if err := os.WriteFile(legacyPath, legacyRaw, 0600); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, "", "--json", "import", legacyPath, "--merge")
	if stt = daemonStatus(t); stt.Generation != 6 || len(stt.Profiles) != 2 {
		t.Fatalf("status after merge import: %+v", stt)
	}
	_, _, err = runCLI(t, "", "--json", "import", legacyPath, "--merge")
	if err == nil || cli.ExitCode(err) != cli.ExitConflict {
		t.Fatalf("duplicate merge: err=%v code=%d", err, cli.ExitCode(err))
	}
	if stt = daemonStatus(t); stt.Generation != 6 || len(stt.Profiles) != 2 {
		t.Fatalf("duplicate import changed status: %+v", stt)
	}

	// import --replace backs up the previous store and applies the replacement.
	replacePath := filepath.Join(legacyDir, "replace.json")
	replacement := mockProfile("replacement")
	replacement.Connection.Database = "newdb"
	replaceRaw, _ := json.Marshal(config.Config{Profiles: []config.Profile{replacement}})
	if err := os.WriteFile(replacePath, replaceRaw, 0600); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, "", "--json", "import", replacePath, "--replace")
	if stt = daemonStatus(t); stt.Generation != 7 || len(stt.Profiles) != 1 || stt.Profiles[0].Name != "replacement" {
		t.Fatalf("status after replace import: %+v", stt)
	}
	backups, err := filepath.Glob(filepath.Join(home, ".querion", "connections.db.bak.*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v (%v)", backups, err)
	}
	if fi, err := os.Stat(backups[0]); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("backup stat: %v %v", fi, err)
	}
	backupSnap, err := store.New(backups[0], store.KeychainProvider{}).Load()
	if err != nil {
		t.Fatalf("load backup: %v", err)
	}
	if len(backupSnap.Config.Profiles) != 2 || backupSnap.Config.Profiles[0].Name != "local" {
		t.Fatalf("backup profiles: %+v", backupSnap.Config.Profiles)
	}

	// Store encryption commands update the on-disk store, keychain mock, and
	// daemon encryption status.
	out = mustCLI(t, "", "--json", "store", "encrypt")
	if !strings.Contains(out, `"encrypted": true`) {
		t.Fatalf("encrypt output: %s", out)
	}
	stt = daemonStatus(t)
	if stt.Generation != 8 || stt.Encryption != "aes-256-gcm" {
		t.Fatalf("status after encrypt: %+v", stt)
	}
	if fi, err := os.Stat(filepath.Join(home, ".querion", "connections.db")); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("store mode after encrypt: %v %v", fi, err)
	}
	beforeKey, err := store.New(filepath.Join(home, ".querion", "connections.db"), store.KeychainProvider{}).Load()
	if err != nil || !beforeKey.Encrypted || beforeKey.KeyID == "" {
		t.Fatalf("encrypted store load: %+v %v", beforeKey, err)
	}
	out = mustCLI(t, "", "--json", "store", "rekey")
	var rekeyed struct {
		KeyID    string `json:"key_id"`
		Revision string `json:"revision"`
		State    string `json:"state"`
	}
	if err := json.Unmarshal([]byte(out), &rekeyed); err != nil {
		t.Fatal(err)
	}
	if rekeyed.KeyID == "" || rekeyed.KeyID == beforeKey.KeyID || rekeyed.State != "ready" {
		t.Fatalf("rekey output: %+v (old key %s)", rekeyed, beforeKey.KeyID)
	}
	if stt = daemonStatus(t); stt.Generation != 9 || stt.Encryption != "aes-256-gcm" {
		t.Fatalf("status after rekey: %+v", stt)
	}
	afterKey, err := store.New(filepath.Join(home, ".querion", "connections.db"), store.KeychainProvider{}).Load()
	if err != nil || afterKey.KeyID != rekeyed.KeyID || !afterKey.Encrypted || len(afterKey.Config.Profiles) != 1 {
		t.Fatalf("rekeyed store load: %+v %v", afterKey, err)
	}
	out = mustCLI(t, "", "--json", "store", "decrypt")
	if !strings.Contains(out, `"encrypted": false`) {
		t.Fatalf("decrypt output: %s", out)
	}
	if stt = daemonStatus(t); stt.Generation != 10 || stt.Encryption != "none" {
		t.Fatalf("status after decrypt: %+v", stt)
	}
	_, _, err = runCLI(t, "", "--json", "store", "rekey")
	if err == nil || !strings.Contains(err.Error(), "not encrypted") {
		t.Fatalf("plaintext rekey error = %v", err)
	}

	// An out-of-band store write is previewed and applied by `refresh`.
	path := filepath.Join(home, ".querion", "connections.db")
	if _, err := store.New(path, store.KeychainProvider{}).Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, mockProfile("external"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	out = mustCLI(t, "", "--json", "refresh")
	var preview control.ReloadPreview
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Generation != 10 || len(preview.Diff.Added) != 1 || preview.Diff.Added[0] != "external" || !preview.Diff.SecurityRelevant {
		t.Fatalf("refresh preview: %+v", preview)
	}
	out = mustCLI(t, "apply\n", "--json", "refresh", "--confirm")
	// JSON refresh prints the preview followed by the applied result.
	dec := json.NewDecoder(strings.NewReader(out))
	var confirmedPreview control.ReloadPreview
	if err := dec.Decode(&confirmedPreview); err != nil {
		t.Fatalf("decode confirmed preview: %v: %s", err, out)
	}
	var applied control.ReloadApply
	if err := dec.Decode(&applied); err != nil {
		t.Fatalf("decode confirmed apply: %v: %s", err, out)
	}
	if confirmedPreview.Generation != 10 || !applied.Applied || applied.Generation != 11 {
		t.Fatalf("refresh apply: preview=%+v applied=%+v", confirmedPreview, applied)
	}
	if stt = daemonStatus(t); stt.Generation != 11 || len(stt.Profiles) != 2 {
		t.Fatalf("status after refresh: %+v", stt)
	}

	// Token rotation updates the keychain token item; old tokens are rejected
	// and later CLI commands pick up the new token.
	oldTokens, err := tokens.Load()
	if err != nil {
		t.Fatal(err)
	}
	out = mustCLI(t, "", "--json", "token", "rotate")
	var rotated control.TokenRotateResult
	if err := json.Unmarshal([]byte(out), &rotated); err != nil {
		t.Fatal(err)
	}
	if rotated.TokenGeneration == "" || rotated.TokenGeneration == oldTokens.Generation {
		t.Fatalf("rotate result: %+v", rotated)
	}
	newTokens, err := tokens.Load()
	if err != nil {
		t.Fatal(err)
	}
	if newTokens.Generation != rotated.TokenGeneration || newTokens.Admin == oldTokens.Admin || newTokens.MCP == oldTokens.MCP {
		t.Fatalf("rotated tokens: %+v", newTokens)
	}
	if stt = daemonStatus(t); stt.Generation != 11 {
		t.Fatalf("status after token rotate: %+v", stt)
	}
	if _, err := control.New(d.URL(), oldTokens.Admin).Status(context.Background()); err == nil {
		t.Fatal("old admin token still accepted after CLI rotation")
	}

	// stop shuts the daemon down and removes its descriptor; later commands
	// detect that the daemon is gone.
	mustCLI(t, "", "stop")
	waitFor(t, "daemon stop", func() bool {
		_, err := control.New(d.URL(), newTokens.Admin).Health(context.Background())
		return err != nil
	})
	waitFor(t, "descriptor removal", func() bool {
		_, err := os.Stat(filepath.Join(home, ".querion", "server.json"))
		return os.IsNotExist(err)
	})
	_, _, err = runCLI(t, "", "status")
	if err == nil || !strings.Contains(err.Error(), "daemon is not running") {
		t.Fatalf("status after stop error = %v", err)
	}
}
