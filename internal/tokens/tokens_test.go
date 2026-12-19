package tokens

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundTripAndMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "tokens.json")
	t.Setenv("QUERION_TOKEN_FILE", path)
	want := Set{Generation: "gen-1", MCP: "mcp-token", Admin: "admin-token"}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestLoadRejectsCorruptAndIncompleteFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	t.Setenv("QUERION_TOKEN_FILE", path)
	for _, body := range []string{"{not json", `{"generation":"g","mcp":"m"}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Fatalf("Load(%q) succeeded, want error", body)
		}
	}
}

func TestEnsureCreatesOnlyWhenMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	t.Setenv("QUERION_TOKEN_FILE", path)

	got, err := Ensure()
	if err != nil {
		t.Fatalf("Ensure missing: %v", err)
	}
	if got.MCP == "" || got.Admin == "" {
		t.Fatalf("Ensure returned empty tokens: %+v", got)
	}

	t.Setenv("QUERION_TOKEN_FILE", filepath.Join(t.TempDir(), "tokens.json"))
	orig := `{"generation":"g","mcp":"m","admin":"a"}`
	if err := os.WriteFile(os.Getenv("QUERION_TOKEN_FILE"), []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("QUERION_TOKEN_FILE"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(); err == nil {
		t.Fatal("Ensure should return corrupt-file error")
	}
	raw, err := os.ReadFile(os.Getenv("QUERION_TOKEN_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{corrupt" {
		t.Fatalf("Ensure overwrote corrupt file: %q", raw)
	}
}
