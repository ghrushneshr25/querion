// Package personal implements the simple single-user username/password
// credential file used by the Personal edition.
package personal

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const iterations = 210000

type credentials struct {
	Username string `json:"username"`
	Hash     string `json:"password_hash"`
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func verify(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter < 10000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// SetCredentials stores a personal username/password hash at path (0600).
func SetCredentials(path, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return errors.New("username and password are required")
	}
	if len(password) < 8 {
		return errors.New("personal password must be at least 8 characters")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(credentials{Username: username, Hash: hash}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

// Verify checks a username/password against the credential file.
func Verify(path, username, password string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var c credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(username)), []byte(c.Username)) != 1 {
		return false
	}
	return verify(password, c.Hash)
}

// Configured reports whether a personal credential file exists and is readable.
func Configured(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var c credentials
	return json.Unmarshal(raw, &c) == nil && c.Username != "" && c.Hash != ""
}
