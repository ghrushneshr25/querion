package platform

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KeyProvider stores platform encryption keys outside PostgreSQL.
type KeyProvider interface {
	Get(keyID string) ([]byte, error)
	Set(keyID string, key []byte) error
	Delete(keyID string) error
}

// FileKeyProvider stores platform encryption keys in 0600 files under a local
// directory (default ~/.querion/platform-keys). No OS keychain is used.
type FileKeyProvider struct {
	Dir string
}

func (p FileKeyProvider) dir() string {
	if p.Dir != "" {
		return p.Dir
	}
	if d := os.Getenv("QUERION_PLATFORM_KEY_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".querion", "platform-keys")
}

func (p FileKeyProvider) path(keyID string) (string, error) {
	if keyID == "" || strings.ContainsAny(keyID, `/\`) || strings.Contains(keyID, "..") {
		return "", fmt.Errorf("invalid key id %q", keyID)
	}
	dir := p.dir()
	if dir == "" {
		return "", errors.New("cannot determine platform key directory")
	}
	return filepath.Join(dir, "platform-"+keyID), nil
}

func (p FileKeyProvider) Get(keyID string) ([]byte, error) {
	path, err := p.path(keyID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(raw)))
}

func (p FileKeyProvider) Set(keyID string, key []byte) error {
	path, err := p.path(keyID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(base64.RawStdEncoding.EncodeToString(key)), 0600); err != nil {
		return err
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

// MemoryKeyProvider is for tests.
type MemoryKeyProvider struct {
	Keys map[string][]byte
}

func (m *MemoryKeyProvider) Get(keyID string) ([]byte, error) {
	if m == nil || m.Keys == nil {
		return nil, errors.New("key not found")
	}
	k, ok := m.Keys[keyID]
	if !ok {
		return nil, errors.New("key not found")
	}
	return k, nil
}

func (m *MemoryKeyProvider) Set(keyID string, key []byte) error {
	if m.Keys == nil {
		m.Keys = map[string][]byte{}
	}
	cp := append([]byte(nil), key...)
	m.Keys[keyID] = cp
	return nil
}

func (m *MemoryKeyProvider) Delete(keyID string) error {
	delete(m.Keys, keyID)
	return nil
}

// Envelope is the JSON envelope stored for encrypted credentials/secrets.
type Envelope struct {
	V          int    `json:"v"`
	Alg        string `json:"alg"`
	KeyID      string `json:"key_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func newKeyID() (string, error) {
	b, err := randomBytes(8)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Seal encrypts plaintext with AES-256-GCM using the given key and AAD.
func Seal(key []byte, aad []byte, plaintext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid encryption key length %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return json.Marshal(Envelope{
		V:          1,
		Alg:        "AES-256-GCM",
		KeyID:      "",
		Nonce:      base64.RawStdEncoding.EncodeToString(nonce),
		Ciphertext: base64.RawStdEncoding.EncodeToString(ct),
	})
}

func sealWithKeyID(keyID string, key, aad, plaintext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid encryption key length %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return json.Marshal(Envelope{
		V:          1,
		Alg:        "AES-256-GCM",
		KeyID:      keyID,
		Nonce:      base64.RawStdEncoding.EncodeToString(nonce),
		Ciphertext: base64.RawStdEncoding.EncodeToString(ct),
	})
}

// Open decrypts an envelope with the supplied key and AAD.
func Open(key []byte, aad []byte, raw []byte) ([]byte, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse encryption envelope: %w", err)
	}
	if env.V != 1 || env.Alg != "AES-256-GCM" {
		return nil, fmt.Errorf("unsupported encryption envelope v=%d alg=%q", env.V, env.Alg)
	}
	nonce, err := base64.RawStdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("decode nonce: %w", err)
	}
	ct, err := base64.RawStdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return pt, nil
}

// EnvelopeKeyID extracts key_id from a raw envelope.
func EnvelopeKeyID(raw []byte) (string, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", err
	}
	if env.V != 1 || env.Alg != "AES-256-GCM" {
		return "", fmt.Errorf("unsupported encryption envelope")
	}
	if env.KeyID == "" {
		return "", errors.New("envelope missing key_id")
	}
	return env.KeyID, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func credentialsAAD(entityType, entityID, keyID string) []byte {
	return []byte("querion:" + entityType + ":v1:" + entityID + ":" + keyID)
}
