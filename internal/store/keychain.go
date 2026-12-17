package store

import (
	"encoding/base64"
	"fmt"
	"time"

	"github.com/zalando/go-keyring"
)

const keychainTimeout = 30 * time.Second

func keychainCall(fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(keychainTimeout):
		return fmt.Errorf("keychain operation timed out")
	}
}

const keychainService = "querion"

// KeyProvider stores per-key-ID store keys outside the connection file.
type KeyProvider interface {
	Get(keyID string) ([]byte, error)
	Set(keyID string, key []byte) error
	Delete(keyID string) error
}

// KeychainProvider stores keys in the OS keychain.
type KeychainProvider struct{}

func (KeychainProvider) Get(keyID string) ([]byte, error) {
	var v string
	err := keychainCall(func() error {
		var err error
		v, err = keyring.Get(keychainService, "store-key-"+keyID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("%w: keychain key %s: %v", ErrLocked, keyID, err)
	}
	key, err := base64.RawStdEncoding.DecodeString(v)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%w: keychain key %s is not a valid 32-byte key", ErrLocked, keyID)
	}
	return key, nil
}

func (KeychainProvider) Set(keyID string, key []byte) error {
	encoded := base64.RawStdEncoding.EncodeToString(key)
	if err := keychainCall(func() error {
		return keyring.Set(keychainService, "store-key-"+keyID, encoded)
	}); err != nil {
		return fmt.Errorf("%w: keychain write %s: %v", ErrLocked, keyID, err)
	}
	return nil
}

func (KeychainProvider) Delete(keyID string) error {
	return keychainCall(func() error {
		return keyring.Delete(keychainService, "store-key-"+keyID)
	})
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
