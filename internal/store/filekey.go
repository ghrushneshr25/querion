package store

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KeyProvider stores per-key-ID store keys outside the connection file.
type KeyProvider interface {
	Get(keyID string) ([]byte, error)
	Set(keyID string, key []byte) error
	Delete(keyID string) error
}

// FileKeyProvider stores 32-byte store encryption keys in 0600 files under a
// local directory (default ~/.querion/keys). No OS keychain is used.
type FileKeyProvider struct {
	Dir string
}

func (p FileKeyProvider) dir() string {
	if p.Dir != "" {
		return p.Dir
	}
	if d := os.Getenv("QUERION_KEY_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".querion", "keys")
}

func (p FileKeyProvider) path(keyID string) (string, error) {
	if keyID == "" || strings.ContainsAny(keyID, `/\`) || strings.Contains(keyID, "..") {
		return "", fmt.Errorf("invalid key id %q", keyID)
	}
	dir := p.dir()
	if dir == "" {
		return "", fmt.Errorf("cannot determine key directory")
	}
	return filepath.Join(dir, "store-"+keyID), nil
}

func (p FileKeyProvider) Get(keyID string) ([]byte, error) {
	path, err := p.path(keyID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLocked, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: key %s not found at %s (v0.1 OS-keychain keys are not migrated automatically; restore the key file or recreate the store)", ErrLocked, keyID, path)
		}
		return nil, fmt.Errorf("%w: key %s: %v", ErrLocked, keyID, err)
	}
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%w: key %s is not a valid 32-byte key", ErrLocked, keyID)
	}
	return key, nil
}

func (p FileKeyProvider) Set(keyID string, key []byte) error {
	path, err := p.path(keyID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLocked, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("%w: key directory: %v", ErrLocked, err)
	}
	encoded := base64.RawStdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(encoded), 0600); err != nil {
		return fmt.Errorf("%w: key write %s: %v", ErrLocked, keyID, err)
	}
	return os.Chmod(path, 0600)
}

func (p FileKeyProvider) Delete(keyID string) error {
	path, err := p.path(keyID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// MemoryKeyProvider is for tests and in-memory stores.
type MemoryKeyProvider struct {
	Keys map[string][]byte
}

func (m *MemoryKeyProvider) Get(keyID string) ([]byte, error) {
	key, ok := m.Keys[keyID]
	if !ok {
		return nil, fmt.Errorf("%w: missing key %s", ErrLocked, keyID)
	}
	return key, nil
}

func (m *MemoryKeyProvider) Set(keyID string, key []byte) error {
	if m.Keys == nil {
		m.Keys = map[string][]byte{}
	}
	m.Keys[keyID] = append([]byte(nil), key...)
	return nil
}

func (m *MemoryKeyProvider) Delete(keyID string) error {
	delete(m.Keys, keyID)
	return nil
}
