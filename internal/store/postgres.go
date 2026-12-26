package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PersonalStoreURL returns the PostgreSQL connection string configured for
// Personal edition storage. When empty, Personal edition uses the local
// SQLite store at ~/.querion/connections.db.
func PersonalStoreURL() string {
	return strings.TrimSpace(os.Getenv("QUERION_PERSONAL_STORE_URL"))
}

// OpenPersonal opens the configured Personal edition connection store: a
// PostgreSQL store when QUERION_PERSONAL_STORE_URL is set, otherwise the
// local SQLite store. The returned closer releases PostgreSQL pool resources.
func OpenPersonal(keys KeyProvider) (ConfigStore, func(), error) {
	if keys == nil {
		keys = FileKeyProvider{}
	}
	if dsn := PersonalStoreURL(); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := NewPostgres(ctx, dsn, keys)
		if err != nil {
			return nil, nil, err
		}
		return st, st.Close, nil
	}
	path, err := DefaultPath()
	if err != nil {
		return nil, nil, err
	}
	return New(path, keys), func() {}, nil
}

const pgStoreLockKey int64 = 0x71756572696f6e70 // "querionp"

// PostgresStore is the PostgreSQL-backed connections store for the Personal
// edition. It keeps the same payload, encryption, and CAS semantics as the
// SQLite store while persisting profiles in PostgreSQL tables.
type PostgresStore struct {
	pool *pgxpool.Pool
	keys KeyProvider
	mu   sync.Mutex
}

// NewPostgres connects to the PostgreSQL store described by dsn, verifies
// connectivity, and creates the Personal store tables if needed.
func NewPostgres(ctx context.Context, dsn string, keys KeyProvider) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("personal PostgreSQL store URL is empty")
	}
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse QUERION_PERSONAL_STORE_URL: %w", err)
	}
	if pc.ConnConfig.RuntimeParams == nil {
		pc.ConnConfig.RuntimeParams = map[string]string{}
	}
	if pc.ConnConfig.RuntimeParams["application_name"] == "" {
		pc.ConnConfig.RuntimeParams["application_name"] = "querion-personal"
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect personal PostgreSQL store: %w", err)
	}
	if keys == nil {
		keys = FileKeyProvider{}
	}
	st := &PostgresStore{pool: pool, keys: keys}
	if err := st.ensureSchema(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return st, nil
}

var pgSchemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS personal_store_meta (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS personal_store_profiles (
		position INTEGER NOT NULL,
		id TEXT NOT NULL PRIMARY KEY,
		name TEXT,
		fingerprint TEXT,
		payload BYTEA NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS personal_store_profiles_name_unique
		ON personal_store_profiles(name) WHERE name IS NOT NULL`,
}

func (p *PostgresStore) ensureSchema(ctx context.Context) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin personal store schema: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, pgStoreLockKey); err != nil {
		return fmt.Errorf("lock personal store schema: %w", err)
	}
	for _, stmt := range pgSchemaStatements {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create personal store schema: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit personal store schema: %w", err)
	}
	return nil
}

// Close releases the PostgreSQL connection pool.
func (p *PostgresStore) Close() {
	if p != nil && p.pool != nil {
		p.pool.Close()
	}
}

func (p *PostgresStore) Backend() string { return "postgres" }

// Path is empty for the PostgreSQL store; Personal local files still live in
// ~/.querion for tokens, logs, and optional encryption keys.
func (p *PostgresStore) Path() string { return "" }

type pgQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Load reads, decrypts, normalizes, and validates the PostgreSQL store.
func (p *PostgresStore) Load() (*Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin store read: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snap, err := p.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit store read: %w", err)
	}
	if snap == nil {
		return &Snapshot{Config: &config.Config{}, State: "absent"}, nil
	}
	return snap, nil
}

func (p *PostgresStore) beginLocked(ctx context.Context) (pgx.Tx, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, pgStoreLockKey); err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("lock personal store: %w", err)
	}
	return tx, nil
}

func (p *PostgresStore) readSnapshot(ctx context.Context, q pgQuerier) (*Snapshot, error) {
	meta := map[string]string{}
	rows, err := q.Query(ctx, `SELECT key, value FROM personal_store_meta`)
	if err != nil {
		return nil, fmt.Errorf("read store metadata: %w", err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return nil, fmt.Errorf("read store metadata: %w", err)
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("read store metadata: %w", err)
	}
	rows.Close()
	if len(meta) == 0 {
		return nil, nil
	}

	version, ok := meta[metaSchemaVersion]
	if !ok {
		return nil, fmt.Errorf("%w: missing store metadata", ErrCorrupt)
	}
	if version != fmt.Sprint(SchemaVersion) {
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
		key, err = p.keys.Get(keyID)
		if err != nil {
			return nil, err
		}
	}

	profileRows, err := q.Query(ctx,
		`SELECT id, COALESCE(name, ''), COALESCE(fingerprint, ''), payload
		 FROM personal_store_profiles ORDER BY position, id`)
	if err != nil {
		return nil, fmt.Errorf("read profiles: %w", err)
	}
	defer profileRows.Close()

	cfg := &config.Config{}
	var stored []storedRow
	for profileRows.Next() {
		var id, name, fp string
		var payload []byte
		if err := profileRows.Scan(&id, &name, &fp, &payload); err != nil {
			return nil, fmt.Errorf("read profiles: %w", err)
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
		var prof config.Profile
		if err := json.Unmarshal(plaintext, &prof); err != nil {
			return nil, fmt.Errorf("%w: profile: %v", ErrCorrupt, err)
		}
		if prof.ID == "" {
			prof.ID = id
		} else if prof.ID != id {
			return nil, fmt.Errorf("%w: profile id mismatch", ErrCorrupt)
		}
		cfg.Profiles = append(cfg.Profiles, prof)
		stored = append(stored, storedRow{ID: id, Name: name, Fingerprint: fp, Payload: payload})
	}
	if err := profileRows.Err(); err != nil {
		return nil, fmt.Errorf("read profiles: %w", err)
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

func (p *PostgresStore) writeStoreTx(ctx context.Context, tx pgx.Tx, cfg *config.Config, encrypted bool, keyID string, key []byte) error {
	if err := ensureProfileIDs(cfg); err != nil {
		return err
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM personal_store_profiles`); err != nil {
		return fmt.Errorf("clear profiles: %w", err)
	}
	now := time.Now().UTC().Unix()
	for i := range cfg.Profiles {
		prof := &cfg.Profiles[i]
		raw, err := json.Marshal(prof)
		if err != nil {
			return err
		}
		name := prof.Name
		fp, err := Fingerprint(prof)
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
		if _, err := tx.Exec(ctx,
			`INSERT INTO personal_store_profiles(position, id, name, fingerprint, payload, updated_at)
			 VALUES($1, $2, $3, $4, $5, $6)`,
			i, prof.ID, nameArg, fpArg, payload, now); err != nil {
			return fmt.Errorf("write profile: %w", err)
		}
	}
	encryptedValue := "false"
	if encrypted {
		encryptedValue = "true"
	}
	if err := p.setMetaTx(ctx, tx, metaSchemaVersion, fmt.Sprint(SchemaVersion)); err != nil {
		return err
	}
	if err := p.setMetaTx(ctx, tx, metaEncrypted, encryptedValue); err != nil {
		return err
	}
	if err := p.setMetaTx(ctx, tx, metaKeyID, keyID); err != nil {
		return err
	}
	return nil
}

func (p *PostgresStore) setMetaTx(ctx context.Context, tx pgx.Tx, key, value string) error {
	if _, err := tx.Exec(ctx,
		`INSERT INTO personal_store_meta(key, value) VALUES($1, $2)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		key, value); err != nil {
		return fmt.Errorf("write store metadata: %w", err)
	}
	return nil
}

// Save applies a compare-and-swap mutation in a serialized PostgreSQL transaction.
func (p *PostgresStore) Save(u Update) (*Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := p.beginLocked(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := p.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current == nil {
		current = &Snapshot{Config: &config.Config{}, State: "absent"}
	}
	if !u.Force && u.ExpectedRevision != "" && current.State != "absent" && u.ExpectedRevision != current.Revision {
		return nil, buildConflict(current, u)
	}
	if !u.Force && u.Profile != "" && u.BaseFingerprint != "" {
		prof, ok := findProfile(current.Config, u.Profile)
		if !ok {
			return nil, buildConflict(current, u)
		}
		fp, err := Fingerprint(prof)
		if err != nil {
			return nil, err
		}
		if fp != u.BaseFingerprint {
			return nil, buildConflict(current, u)
		}
	}

	cfg := cloneConfig(current.Config)
	if u.Mutate != nil {
		if err := u.Mutate(cfg); err != nil {
			return nil, err
		}
	}
	if err := ensureProfileIDs(cfg); err != nil {
		return nil, err
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, err
	}

	var keyID string
	var key []byte
	if current.Encrypted {
		keyID = current.KeyID
		key, err = p.keys.Get(keyID)
		if err != nil {
			return nil, err
		}
	}
	if err := p.writeStoreTx(ctx, tx, cfg, current.Encrypted, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit save: %w", err)
	}
	return p.Load()
}

// EnableEncryption rewrites the store with AES-256-GCM encrypted profile payloads.
func (p *PostgresStore) EnableEncryption() (*Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := p.beginLocked(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := p.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current == nil {
		current = &Snapshot{Config: &config.Config{}, State: "absent"}
	}
	if current.Encrypted {
		return current, nil
	}
	keyID, err := newKeyID()
	if err != nil {
		return nil, err
	}
	key, err := newKey()
	if err != nil {
		return nil, err
	}
	if err := p.keys.Set(keyID, key); err != nil {
		return nil, err
	}
	if err := p.writeStoreTx(ctx, tx, current.Config, true, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit encrypt: %w", err)
	}
	return p.Load()
}

// DisableEncryption rewrites the store as plaintext.
func (p *PostgresStore) DisableEncryption() (*Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := p.beginLocked(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := p.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return &Snapshot{Config: &config.Config{}, State: "absent"}, nil
	}
	if !current.Encrypted {
		return current, nil
	}
	if err := p.writeStoreTx(ctx, tx, current.Config, false, "", nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit decrypt: %w", err)
	}
	return p.Load()
}

// Rekey writes a new key and re-encrypts the profiles, then keeps the old key
// for backups.
func (p *PostgresStore) Rekey() (*Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tx, err := p.beginLocked(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := p.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("%w: no store to rekey", ErrCorrupt)
	}
	if !current.Encrypted {
		return nil, fmt.Errorf("store is not encrypted; enable encryption first")
	}
	keyID, err := newKeyID()
	if err != nil {
		return nil, err
	}
	key, err := newKey()
	if err != nil {
		return nil, err
	}
	if err := p.keys.Set(keyID, key); err != nil {
		return nil, err
	}
	if err := p.writeStoreTx(ctx, tx, current.Config, true, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit rekey: %w", err)
	}
	return p.Load()
}

// Import reads a legacy config with a profiles root and writes the store.
func (p *PostgresStore) Import(path string, merge, replace bool) (*Snapshot, error) {
	legacy, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	current, err := p.Load()
	if err != nil {
		return nil, err
	}
	if current.State == "ready" && !merge && !replace {
		return nil, fmt.Errorf("%w: store is not empty; use --merge or --replace", ErrConflict)
	}
	cfg := &config.Config{}
	if merge {
		cfg = cloneConfig(current.Config)
	}
	for _, prof := range legacy.Profiles {
		if _, exists := findProfile(cfg, prof.Name); exists {
			return nil, fmt.Errorf("%w: duplicate connection name %q", ErrConflict, prof.Name)
		}
		cfg.Profiles = append(cfg.Profiles, prof)
	}
	if !merge {
		cfg = cloneConfig(legacy)
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, err
	}
	return p.Save(Update{Force: true, Mutate: func(dst *config.Config) error {
		*dst = *cfg
		return nil
	}})
}

var _ ConfigStore = (*PostgresStore)(nil)
