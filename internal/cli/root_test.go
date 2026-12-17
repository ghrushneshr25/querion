package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := NewRoot(&out, &errOut, bytes.NewReader(nil))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestConnectionsAddListEdit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if _, err := runCLI(t, "connections", "add", "--name", "local", "--database", "one", "--host", "127.0.0.1", "--password-env", "PGPASS", "--skip-test"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".querion", "connections.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0700 {
		t.Fatalf("dir mode %o", dir.Mode().Perm())
	}
	if _, err := runCLI(t, "connections", "edit", "local", "--database", "two"); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "--json", "connections", "list")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Connections []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Database string `json:"database"`
		} `json:"connections"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v: %s", err, out)
	}
	if len(got.Connections) != 1 || got.Connections[0].Name != "local" || got.Connections[0].Database != "two" {
		t.Fatalf("connections: %+v", got.Connections)
	}
	if got.Connections[0].ID == "" {
		t.Fatal("connection id is missing from list output")
	}
}

func TestConnectionsAddValidatesByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_, err := runCLI(t, "connections", "add", "--name", "bad", "--database", "db", "--host", "127.0.0.1", "--port", "1", "--sslmode", "disable", "--password-env", "PGPASS")
	if err == nil {
		t.Fatal("expected the draft validation to fail")
	}
	if _, statErr := os.Stat(filepath.Join(home, ".querion", "connections.json")); statErr == nil {
		t.Fatal("invalid connection was saved despite default validation")
	}
}

func TestConnectionsAddRejectsSuppliedID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "profile.json")
	body := `{"id":"fixed","name":"local","connection":{"host":"127.0.0.1","port":5432,"database":"db","user":"u","sslmode":"disable"},"credentials":{"provider":"inline","password":"${PGPASS}"}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, "connections", "add", "--from-json", path)
	if err == nil || !strings.Contains(err.Error(), "assigned by the store") {
		t.Fatalf("expected supplied id rejection, got %v", err)
	}
}

func TestExitCodeMapping(t *testing.T) {
	if ExitCode(nil) != ExitOK {
		t.Fatal("nil should be success")
	}
	if ExitCode(&cliError{code: ExitConflict, err: os.ErrExist}) != ExitConflict {
		t.Fatal("cliError code not preserved")
	}
}
