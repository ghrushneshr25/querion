package tokens

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Set is the local bearer-token set used by the daemon/CLI bridge in Personal
// edition. It is stored in a 0600 file under ~/.querion/tokens.json.
type Set struct {
	Generation string `json:"generation"`
	MCP        string `json:"mcp"`
	Admin      string `json:"admin"`
}

func random() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// New creates a fresh token set.
func New() (Set, error) {
	gen, err := random()
	if err != nil {
		return Set{}, err
	}
	mcp, err := random()
	if err != nil {
		return Set{}, err
	}
	admin, err := random()
	if err != nil {
		return Set{}, err
	}
	return Set{Generation: gen, MCP: mcp, Admin: admin}, nil
}

func tokenFilePath() string {
	if p := os.Getenv("QUERION_TOKEN_FILE"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".querion", "tokens.json")
}

func decodeSet(raw []byte) (Set, error) {
	var s Set
	if err := json.Unmarshal(raw, &s); err != nil {
		return Set{}, fmt.Errorf("parse tokens: %w", err)
	}
	if s.MCP == "" || s.Admin == "" {
		return Set{}, fmt.Errorf("tokens: incomplete token item")
	}
	return s, nil
}

// Load reads the local 0600 token file.
func Load() (Set, error) {
	path := tokenFilePath()
	if path == "" {
		return Set{}, fmt.Errorf("load tokens: cannot determine home directory")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Set{}, fmt.Errorf("load tokens: %w", err)
	}
	return decodeSet(raw)
}

// Save writes the local 0600 token file.
func Save(s Set) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	path := tokenFilePath()
	if path == "" {
		return fmt.Errorf("save tokens: cannot determine home directory")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tokens-*.tmp")
	if err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save tokens: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save tokens: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save tokens: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	cleanup = false
	return nil
}

// Ensure loads or creates the token set. Corrupt or unreadable existing files
// are reported rather than overwritten.
func Ensure() (Set, error) {
	s, err := Load()
	if err == nil {
		return s, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Set{}, err
	}
	s, err = New()
	if err != nil {
		return Set{}, err
	}
	if err := Save(s); err != nil {
		return Set{}, err
	}
	return s, nil
}

// Rotate replaces the token set and returns the new values.
func Rotate() (Set, error) {
	s, err := New()
	if err != nil {
		return Set{}, err
	}
	if err := Save(s); err != nil {
		return Set{}, err
	}
	return s, nil
}
