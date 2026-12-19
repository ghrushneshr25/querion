package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const (
	envelopeVersion = 2
	algAESGCM       = "aes-256-gcm"
)

type envelope struct {
	Version    int        `json:"version"`
	Encryption encryption `json:"encryption"`
}

type encryption struct {
	Alg        string `json:"alg"`
	KeyID      string `json:"key_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type payload struct {
	Version     int               `json:"version"`
	Connections []json.RawMessage `json:"connections"`
}

func newKeyID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func newKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

func encrypt(keyID string, key, plaintext []byte) (*envelope, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	header := []byte(algAESGCM + ":" + keyID)
	ciphertext := gcm.Seal(nil, nonce, plaintext, header)
	return &envelope{
		Version: envelopeVersion,
		Encryption: encryption{
			Alg:        algAESGCM,
			KeyID:      keyID,
			Nonce:      base64.RawStdEncoding.EncodeToString(nonce),
			Ciphertext: base64.RawStdEncoding.EncodeToString(ciphertext),
		},
	}, nil
}

func decrypt(key, nonce, ciphertext []byte, keyID string) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	header := []byte(algAESGCM + ":" + keyID)
	return gcm.Open(nil, nonce, ciphertext, header)
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func decodeEnvelope(data []byte) (*envelope, error) {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("%w: parse envelope: %v", ErrCorrupt, err)
	}
	if env.Version != envelopeVersion {
		return nil, fmt.Errorf("%w: unsupported envelope version %d", ErrCorrupt, env.Version)
	}
	if env.Encryption.Alg != algAESGCM {
		return nil, fmt.Errorf("%w: unsupported encryption %q", ErrCorrupt, env.Encryption.Alg)
	}
	if env.Encryption.KeyID == "" || env.Encryption.Nonce == "" || env.Encryption.Ciphertext == "" {
		return nil, fmt.Errorf("%w: incomplete encrypted envelope", ErrCorrupt)
	}
	return &env, nil
}
