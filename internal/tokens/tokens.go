package tokens

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	service = "querion"
	account = "tokens"
)

// Set is the single keychain item holding both bearer tokens.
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

func keychainCall(fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		return fmt.Errorf("keychain operation timed out")
	}
}

// Load reads the keychain token item.
func Load() (Set, error) {
	var raw string
	if err := keychainCall(func() error {
		var err error
		raw, err = keyring.Get(service, account)
		return err
	}); err != nil {
		return Set{}, fmt.Errorf("load tokens: %w", err)
	}
	var s Set
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Set{}, fmt.Errorf("parse tokens: %w", err)
	}
	if s.MCP == "" || s.Admin == "" {
		return Set{}, fmt.Errorf("tokens: incomplete token item")
	}
	return s, nil
}

// Save writes the single keychain token item.
func Save(s Set) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := keychainCall(func() error {
		return keyring.Set(service, account, string(raw))
	}); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	return nil
}

// Ensure loads or creates the token set.
func Ensure() (Set, error) {
	s, err := Load()
	if err == nil {
		return s, nil
	}
	if !errors.Is(err, keyring.ErrNotFound) {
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
