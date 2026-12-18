package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	_ "modernc.org/sqlite"
)

const (
	metaSchemaVersion = "schema_version"
	metaEncrypted     = "encrypted"
	metaKeyID         = "key_id"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS meta (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS profiles (
		position INTEGER NOT NULL,
		id TEXT NOT NULL PRIMARY KEY,
		name TEXT,
		fingerprint TEXT,
		payload BLOB NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS profiles_name_unique ON profiles(name) WHERE name IS NOT NULL`,
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type storedRow struct {
	ID          string
	Name        string
	Fingerprint string
	Payload     []byte
}

func openSQLite(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file"}
	p := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u.Path = p
	q := u.Query()
	q.Set("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	q.Add("_pragma", "secure_delete(ON)")
	q.Add("_pragma", "foreign_keys(ON)")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, classifyDBErr(err, "open store")
	}
	return db, nil
}

func classifyDBErr(err error, op string) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") ||
		strings.Contains(msg, "corrupt") || strings.Contains(msg, "no such table") ||
		strings.Contains(msg, "no such column") {
		return fmt.Errorf("%w: %s: %v", ErrCorrupt, op, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func createSchemaTx(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range schemaStatements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return classifyDBErr(err, "create store schema")
		}
	}
	return nil
}

func setMetaTx(ctx context.Context, tx *sql.Tx, key, value string) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value); err != nil {
		return classifyDBErr(err, "write store metadata")
	}
	return nil
}

// writeStoreTx replaces the profiles and metadata with cfg, encrypting the
// per-profile payloads when encrypted is true.
func writeStoreTx(ctx context.Context, tx *sql.Tx, cfg *config.Config, encrypted bool, keyID string, key []byte) error {
	if err := ensureProfileIDs(cfg); err != nil {
		return err
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM profiles`); err != nil {
		return classifyDBErr(err, "clear profiles")
	}
	now := time.Now().UTC().Unix()
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		name := p.Name
		fp, err := Fingerprint(p)
		if err != nil {
			return err
		}
		payload := raw
		if encrypted {
			if len(key) != 32 {
				return fmt.Errorf("store encryption key is missing")
			}
			env, err := encrypt(keyID, key, raw)
			if err != nil {
				return err
			}
			payload, err = json.Marshal(env)
			if err != nil {
				return err
			}
			name = ""
			fp = ""
		}
		var nameArg, fpArg any
		if name != "" {
			nameArg = name
		}
		if fp != "" {
			fpArg = fp
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO profiles(position, id, name, fingerprint, payload, updated_at) VALUES(?, ?, ?, ?, ?, ?)`,
			i, p.ID, nameArg, fpArg, payload, now); err != nil {
			return classifyDBErr(err, "write profile")
		}
	}
	encryptedValue := "false"
	if encrypted {
		encryptedValue = "true"
	}
	if err := setMetaTx(ctx, tx, metaSchemaVersion, strconv.Itoa(SchemaVersion)); err != nil {
		return err
	}
	if err := setMetaTx(ctx, tx, metaEncrypted, encryptedValue); err != nil {
		return err
	}
	if err := setMetaTx(ctx, tx, metaKeyID, keyID); err != nil {
		return err
	}
	return nil
}

func (s *Store) readSnapshot(ctx context.Context, q querier) (*Snapshot, error) {
	meta := map[string]string{}
	rows, err := q.QueryContext(ctx, `SELECT key, value FROM meta`)
	if err != nil {
		return nil, classifyDBErr(err, "read store metadata")
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return nil, classifyDBErr(err, "read store metadata")
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, classifyDBErr(err, "read store metadata")
	}
	_ = rows.Close()

	version, ok := meta[metaSchemaVersion]
	if !ok {
		return nil, fmt.Errorf("%w: missing store metadata", ErrCorrupt)
	}
	if version != strconv.Itoa(SchemaVersion) {
		return nil, fmt.Errorf("%w: unsupported payload version %s", ErrCorrupt, version)
	}
	encrypted := false
	switch meta[metaEncrypted] {
	case "true":
		encrypted = true
	case "false", "":
		encrypted = false
	default:
		return nil, fmt.Errorf("%w: invalid encryption flag %q", ErrCorrupt, meta[metaEncrypted])
	}
	keyID := meta[metaKeyID]
	var key []byte
	if encrypted {
		if keyID == "" {
			return nil, fmt.Errorf("%w: missing store key id", ErrCorrupt)
		}
		key, err = s.keys.Get(keyID)
		if err != nil {
			return nil, err
		}
	}

	profileRows, err := q.QueryContext(ctx,
		`SELECT id, COALESCE(name, ''), COALESCE(fingerprint, ''), payload FROM profiles ORDER BY position, id`)
	if err != nil {
		return nil, classifyDBErr(err, "read profiles")
	}
	defer profileRows.Close()

	cfg := &config.Config{}
	var stored []storedRow
	for profileRows.Next() {
		var id, name, fp string
		var payload []byte
		if err := profileRows.Scan(&id, &name, &fp, &payload); err != nil {
			return nil, classifyDBErr(err, "read profiles")
		}
		plaintext := payload
		if encrypted {
			env, err := decodeEnvelope(payload)
			if err != nil {
				return nil, err
			}
			if env.Encryption.KeyID != keyID {
				return nil, fmt.Errorf("%w: profile key id mismatch", ErrCorrupt)
			}
			nonce, err := base64.RawStdEncoding.DecodeString(env.Encryption.Nonce)
			if err != nil {
				return nil, fmt.Errorf("%w: nonce: %v", ErrCorrupt, err)
			}
			ciphertext, err := base64.RawStdEncoding.DecodeString(env.Encryption.Ciphertext)
			if err != nil {
				return nil, fmt.Errorf("%w: ciphertext: %v", ErrCorrupt, err)
			}
			plaintext, err = decrypt(key, nonce, ciphertext, keyID)
			if err != nil {
				return nil, fmt.Errorf("%w: decrypt: %v", ErrCorrupt, err)
			}
		}
		var p config.Profile
		if err := json.Unmarshal(plaintext, &p); err != nil {
			return nil, fmt.Errorf("%w: profile: %v", ErrCorrupt, err)
		}
		if p.ID == "" {
			p.ID = id
		} else if p.ID != id {
			return nil, fmt.Errorf("%w: profile id mismatch", ErrCorrupt)
		}
		cfg.Profiles = append(cfg.Profiles, p)
		stored = append(stored, storedRow{ID: id, Name: name, Fingerprint: fp, Payload: payload})
	}
	if err := profileRows.Err(); err != nil {
		return nil, classifyDBErr(err, "read profiles")
	}

	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	canonical, err := canonicalConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	state := "ready"
	if len(cfg.Profiles) == 0 {
		state = "empty"
	}
	return &Snapshot{
		Config:      cfg,
		Revision:    revisionHash(encrypted, keyID, stored),
		ContentHash: hashBytes(canonical),
		State:       state,
		Encrypted:   encrypted,
		KeyID:       keyID,
	}, nil
}

func revisionHash(encrypted bool, keyID string, rows []storedRow) string {
	h := sha256.New()
	writeField := func(b []byte) {
		_, _ = fmt.Fprintf(h, "%d:", len(b))
		_, _ = h.Write(b)
	}
	writeField([]byte(fmt.Sprintf("querion-store-v%d:%t:%s", SchemaVersion, encrypted, keyID)))
	for _, r := range rows {
		writeField([]byte(r.ID))
		writeField([]byte(r.Name))
		writeField([]byte(r.Fingerprint))
		writeField(r.Payload)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func legacyJSONPath(path string) string {
	switch filepath.Ext(path) {
	case ".db", ".sqlite", ".sqlite3":
		return strings.TrimSuffix(path, filepath.Ext(path)) + ".json"
	default:
		return ""
	}
}

// parseLegacyPayload reads the pre-SQLite JSON store: either a plaintext
// versioned payload or an AES-256-GCM envelope wrapping one.
func (s *Store) parseLegacyPayload(data []byte) (*config.Config, bool, string, error) {
	var probe struct {
		Encryption json.RawMessage `json:"encryption"`
	}
	encrypted := json.Unmarshal(data, &probe) == nil && len(probe.Encryption) > 0 && string(probe.Encryption) != "null"
	payloadBytes := data
	keyID := ""
	if encrypted {
		env, err := decodeEnvelope(data)
		if err != nil {
			return nil, false, "", err
		}
		key, err := s.keys.Get(env.Encryption.KeyID)
		if err != nil {
			return nil, false, "", err
		}
		nonce, err := base64.RawStdEncoding.DecodeString(env.Encryption.Nonce)
		if err != nil {
			return nil, false, "", fmt.Errorf("%w: nonce: %v", ErrCorrupt, err)
		}
		ciphertext, err := base64.RawStdEncoding.DecodeString(env.Encryption.Ciphertext)
		if err != nil {
			return nil, false, "", fmt.Errorf("%w: ciphertext: %v", ErrCorrupt, err)
		}
		plaintext, err := decrypt(key, nonce, ciphertext, env.Encryption.KeyID)
		if err != nil {
			return nil, false, "", fmt.Errorf("%w: decrypt: %v", ErrCorrupt, err)
		}
		payloadBytes = plaintext
		keyID = env.Encryption.KeyID
	}
	var p payload
	if err := json.Unmarshal(payloadBytes, &p); err != nil {
		if encrypted {
			return nil, false, "", fmt.Errorf("%w: payload: %v", ErrCorrupt, err)
		}
		return nil, false, "", fmt.Errorf("%w: parse store: %v", ErrCorrupt, err)
	}
	if p.Version != SchemaVersion {
		return nil, false, "", fmt.Errorf("%w: unsupported payload version %d", ErrCorrupt, p.Version)
	}
	cfg := &config.Config{}
	for _, raw := range p.Connections {
		var profile config.Profile
		if err := json.Unmarshal(raw, &profile); err != nil {
			return nil, false, "", fmt.Errorf("%w: connection: %v", ErrCorrupt, err)
		}
		cfg.Profiles = append(cfg.Profiles, profile)
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, false, "", fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return cfg, encrypted, keyID, nil
}

// migrateLegacyIfNeeded imports a legacy ~/.querion/connections.json file
// into the SQLite store on first open, then moves the JSON file aside as a
// backup.
func (s *Store) migrateLegacyIfNeeded(ctx context.Context) error {
	legacy := legacyJSONPath(s.path)
	if legacy == "" {
		return nil
	}
	if _, err := os.Lstat(s.path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	lock, err := newFileLock(s.path + ".lock")
	if err != nil {
		return err
	}
	if err := lock.Lock(); err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()

	if _, err := os.Lstat(s.path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	data, err := os.ReadFile(legacy)
	if err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return fmt.Errorf("%w: legacy store exceeds %d bytes", ErrCorrupt, MaxFileBytes)
	}
	cfg, encrypted, keyID, err := s.parseLegacyPayload(data)
	if err != nil {
		return err
	}
	if err := s.createStoreFromConfig(ctx, cfg, encrypted, keyID); err != nil {
		return err
	}
	backup := fmt.Sprintf("%s.bak.%s", legacy, time.Now().UTC().Format("20060102T150405"))
	if err := os.Rename(legacy, backup); err != nil {
		// Leave the JSON in place; the database now exists so it will not be
		// imported again.
		_ = os.Chmod(legacy, 0600)
	} else {
		_ = os.Chmod(backup, 0600)
	}
	return nil
}

// createStoreFromConfig writes cfg to a temporary SQLite file and atomically
// renames it into place.
func (s *Store) createStoreFromConfig(ctx context.Context, cfg *config.Config, encrypted bool, keyID string) error {
	dir := filepath.Dir(s.path)
	if err := ensureDir(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	var db *sql.DB
	cleanup := true
	defer func() {
		if db != nil {
			_ = db.Close()
		}
		if cleanup {
			removeSQLiteFiles(tmp)
		}
	}()

	db, err = openSQLite(tmp)
	if err != nil {
		return err
	}
	var key []byte
	if encrypted {
		key, err = s.keys.Get(keyID)
		if err != nil {
			return err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return classifyDBErr(err, "begin migrate")
	}
	if err := createSchemaTx(ctx, tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := writeStoreTx(ctx, tx, cfg, encrypted, keyID, key); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return classifyDBErr(err, "commit migrate")
	}
	var busy, logFrames, checked int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checked); err != nil {
		return err
	}
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	db = nil
	if err := os.Chmod(tmp, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	cleanup = false
	_ = secureSidecars(s.path)
	return securePath(s.path)
}

func vacuumDB(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "VACUUM")
	if err != nil {
		return classifyDBErr(err, "vacuum store")
	}
	return nil
}

func (s *Store) backupStore() error {
	db, err := openSQLite(s.path)
	if err != nil {
		return err
	}
	defer db.Close()
	backup := fmt.Sprintf("%s.bak.%s", s.path, time.Now().UTC().Format("20060102T150405"))
	if _, err := db.Exec(`VACUUM INTO ?`, backup); err != nil {
		return classifyDBErr(err, "backup store")
	}
	return os.Chmod(backup, 0600)
}

func removeSQLiteFiles(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		_ = os.Remove(p)
	}
}
