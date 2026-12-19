package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/jackc/pgx/v5"
)

// ConnectionsStore implements store.ConfigStore over PostgreSQL.
type ConnectionsStore struct {
	S *Store
}

func (c *ConnectionsStore) Path() string { return "" }

func canonicalHash(cfg *config.Config) string {
	body, _ := json.Marshal(cfg)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func cloneConfigJSON(cfg *config.Config) (*config.Config, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var out config.Config
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func ensureIDs(cfg *config.Config) error {
	seen := map[string]bool{}
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		if p.ID == "" || seen[p.ID] {
			id, err := config.NewProfileID()
			if err != nil {
				return err
			}
			p.ID = id
		}
		seen[p.ID] = true
	}
	return nil
}

func (c *ConnectionsStore) Load() (*store.Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *ConnectionsStore) load(ctx context.Context) (*store.Snapshot, error) {
	cs := c.S
	var rev int64
	var contentHash string
	err := cs.Pool.QueryRow(ctx, `SELECT revision, content_hash FROM config_state WHERE singleton=true`).Scan(&rev, &contentHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return &store.Snapshot{Config: &config.Config{}, State: "absent", Encrypted: true}, nil
		}
		return nil, err
	}
	rows, err := cs.Pool.Query(ctx, `SELECT id, name, profile, credentials_encrypted, enabled FROM connection_profiles ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cfg := &config.Config{}
	var keyID string
	for rows.Next() {
		var id, name string
		var profileRaw, credRaw []byte
		var enabled bool
		if err := rows.Scan(&id, &name, &profileRaw, &credRaw, &enabled); err != nil {
			return nil, err
		}
		var p config.Profile
		if err := json.Unmarshal(profileRaw, &p); err != nil {
			return nil, fmt.Errorf("decode profile %s: %w", id, err)
		}
		credPlain, err := cs.open(ctx, "connection-credentials", id, credRaw)
		if err != nil {
			return nil, fmt.Errorf("decrypt credentials %s: %w", id, err)
		}
		var cred config.Credentials
		if err := json.Unmarshal(credPlain, &cred); err != nil {
			return nil, fmt.Errorf("decode credentials %s: %w", id, err)
		}
		p.ID = id
		p.Name = name
		p.Credentials = cred
		_ = enabled
		cfg.Profiles = append(cfg.Profiles, p)
		if keyID == "" {
			keyID, _ = EnvelopeKeyID(credRaw)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrCorrupt, err)
	}
	if keyID == "" {
		if id, _, err := cs.currentPlatformKey(ctx); err == nil {
			keyID = id
		}
	}
	state := "ready"
	if len(cfg.Profiles) == 0 {
		state = "empty"
	}
	if contentHash == "" {
		contentHash = canonicalHash(cfg)
	}
	return &store.Snapshot{
		Config:      cfg,
		Revision:    "pg:" + strconv.FormatInt(rev, 10),
		ContentHash: contentHash,
		State:       state,
		Encrypted:   true,
		KeyID:       keyID,
	}, nil
}

func (c *ConnectionsStore) Save(u store.Update) (*store.Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snap, err := c.save(ctx, u)
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (c *ConnectionsStore) save(ctx context.Context, u store.Update) (*store.Snapshot, error) {
	cs := c.S
	tx, err := cs.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var rev int64
	var contentHash string
	if err := tx.QueryRow(ctx, `SELECT revision, content_hash FROM config_state WHERE singleton=true FOR UPDATE`).Scan(&rev, &contentHash); err != nil {
		return nil, err
	}
	// Load current profiles in this tx.
	current, err := c.loadTx(ctx, tx, rev, contentHash)
	if err != nil {
		return nil, err
	}
	if !u.Force && u.ExpectedRevision != "" && current.State != "absent" && u.ExpectedRevision != current.Revision {
		return nil, c.conflict(current, u, "store revision changed")
	}
	if !u.Force && u.Profile != "" && u.BaseFingerprint != "" {
		p, ok := current.Config.ProfileByName(u.Profile)
		if !ok {
			return nil, c.conflict(current, u, "profile was removed")
		}
		fp, err := store.Fingerprint(p)
		if err != nil {
			return nil, err
		}
		if fp != u.BaseFingerprint {
			return nil, c.conflict(current, u, "profile changed since it was loaded")
		}
	}
	cfg, err := cloneConfigJSON(current.Config)
	if err != nil {
		return nil, err
	}
	if u.Mutate != nil {
		if err := u.Mutate(cfg); err != nil {
			return nil, err
		}
	}
	if err := ensureIDs(cfg); err != nil {
		return nil, err
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, err
	}
	if err := c.writeProfilesTx(ctx, tx, cfg, current, u.Profile); err != nil {
		return nil, err
	}
	newRev := rev + 1
	newHash := canonicalHash(cfg)
	if _, err := tx.Exec(ctx, `UPDATE config_state SET revision=$1, content_hash=$2, updated_at=now() WHERE singleton=true`, newRev, newHash); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return c.Load()
}

func (c *ConnectionsStore) loadTx(ctx context.Context, tx pgx.Tx, rev int64, contentHash string) (*store.Snapshot, error) {
	cs := c.S
	rows, err := tx.Query(ctx, `SELECT id, name, profile, credentials_encrypted FROM connection_profiles ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cfg := &config.Config{}
	var keyID string
	for rows.Next() {
		var id, name string
		var profileRaw, credRaw []byte
		if err := rows.Scan(&id, &name, &profileRaw, &credRaw); err != nil {
			return nil, err
		}
		var p config.Profile
		if err := json.Unmarshal(profileRaw, &p); err != nil {
			return nil, err
		}
		plain, err := cs.open(ctx, "connection-credentials", id, credRaw)
		if err != nil {
			return nil, err
		}
		var cred config.Credentials
		if err := json.Unmarshal(plain, &cred); err != nil {
			return nil, err
		}
		p.ID = id
		p.Name = name
		p.Credentials = cred
		cfg.Profiles = append(cfg.Profiles, p)
		if keyID == "" {
			keyID, _ = EnvelopeKeyID(credRaw)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	state := "ready"
	if len(cfg.Profiles) == 0 {
		state = "empty"
	}
	return &store.Snapshot{Config: cfg, Revision: "pg:" + strconv.FormatInt(rev, 10), ContentHash: contentHash, State: state, Encrypted: true, KeyID: keyID}, nil
}

func (c *ConnectionsStore) writeProfilesTx(ctx context.Context, tx pgx.Tx, cfg *config.Config, current *store.Snapshot, baseName string) error {
	cs := c.S
	// Preserve enabled state for unchanged IDs (enabled is false only if explicitly set).
	enabled := map[string]bool{}
	rows, err := tx.Query(ctx, `SELECT id, enabled FROM connection_profiles`)
	if err == nil {
		for rows.Next() {
			var id string
			var en bool
			if rows.Scan(&id, &en) == nil {
				enabled[id] = en
			}
		}
		rows.Close()
	}
	ids := make([]string, 0, len(cfg.Profiles))
	for i := range cfg.Profiles {
		ids = append(ids, cfg.Profiles[i].ID)
	}
	if len(ids) == 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM connection_profiles`); err != nil {
			return err
		}
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM connection_profiles WHERE NOT (id = ANY($1))`, ids); err != nil {
		return err
	}
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		credRaw, err := json.Marshal(p.Credentials)
		if err != nil {
			return err
		}
		sealed, err := cs.seal(ctx, "connection-credentials", p.ID, credRaw)
		if err != nil {
			return err
		}
		public := *p
		public.Credentials = config.Credentials{Provider: p.Credentials.Provider}
		profileRaw, err := json.Marshal(public)
		if err != nil {
			return err
		}
		fp, err := store.Fingerprint(p)
		if err != nil {
			return err
		}
		en := true
		if v, ok := enabled[p.ID]; ok {
			en = v
		}
		if _, err := tx.Exec(ctx, `INSERT INTO connection_profiles
			(id, name, position, engine, database_name, allow_writes, max_rows, enabled, fingerprint, profile, credentials_encrypted)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (id) DO UPDATE SET
			  name=excluded.name, position=excluded.position, engine=excluded.engine,
			  database_name=excluded.database_name, allow_writes=excluded.allow_writes,
			  max_rows=excluded.max_rows, enabled=excluded.enabled, fingerprint=excluded.fingerprint,
			  profile=excluded.profile, credentials_encrypted=excluded.credentials_encrypted, updated_at=now()`,
			p.ID, p.Name, i, p.EngineName(), p.Connection.Database, p.AllowWrites, p.MaxRows, en, fp, profileRaw, sealed); err != nil {
			return err
		}
	}
	return nil
}

func (c *ConnectionsStore) conflict(current *store.Snapshot, u store.Update, msg string) error {
	conflict := &store.Conflict{Revision: current.Revision, ContentHash: current.ContentHash, Profile: u.Profile, Fields: map[string]store.FieldConflict{}}
	if u.Profile != "" && current.Config != nil {
		if cur, ok := current.Config.ProfileByName(u.Profile); ok {
			conflict.Current = cur
			if u.Draft != nil {
				conflict.Fields["profile"] = store.FieldConflict{Mine: u.Draft, Theirs: cur}
			}
		}
		if u.Base != nil {
			conflict.Base = u.Base
		}
	}
	_ = msg
	return conflict
}

func (c *ConnectionsStore) Import(path string, merge, replace bool) (*store.Snapshot, error) {
	legacy, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	current, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	if current.State != "empty" && current.State != "absent" && !merge && !replace {
		return nil, fmt.Errorf("%w: store is not empty; use --merge or --replace", store.ErrConflict)
	}
	cfg := &config.Config{}
	if merge {
		cfg, _ = cloneConfigJSON(current.Config)
	}
	if !merge {
		cfg, _ = cloneConfigJSON(legacy)
	} else {
		for _, p := range legacy.Profiles {
			if _, exists := cfg.ProfileByName(p.Name); exists {
				return nil, fmt.Errorf("%w: duplicate connection name %q", store.ErrConflict, p.Name)
			}
			cfg.Profiles = append(cfg.Profiles, p)
		}
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, err
	}
	return c.save(ctx, store.Update{Force: true, Mutate: func(dst *config.Config) error {
		*dst = *cfg
		return nil
	}})
}

func (c *ConnectionsStore) EnableEncryption() (*store.Snapshot, error) {
	return c.Load()
}

func (c *ConnectionsStore) DisableEncryption() (*store.Snapshot, error) {
	return nil, errors.New("credentials are always encrypted in PostgreSQL; plaintext mode is not supported")
}

func (c *ConnectionsStore) Rekey() (*store.Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cs := c.S
	oldID, oldKey, err := cs.currentPlatformKey(ctx)
	if err != nil {
		return nil, err
	}
	newID, err := newKeyID()
	if err != nil {
		return nil, err
	}
	newKey, err := randomBytes(32)
	if err != nil {
		return nil, err
	}
	if err := cs.Keys.Set(newID, newKey); err != nil {
		return nil, err
	}
	rows, err := cs.Pool.Query(ctx, `SELECT id, credentials_encrypted FROM connection_profiles`)
	if err != nil {
		return nil, err
	}
	type row struct {
		id  string
		raw []byte
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.raw); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	rows.Close()
	tx, err := cs.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, r := range all {
		env, err := EnvelopeKeyID(r.raw)
		if err != nil {
			return nil, err
		}
		keyID := env
		key := oldKey
		if env != oldID {
			key, err = cs.Keys.Get(env)
			if err != nil {
				return nil, err
			}
		}
		plain, err := Open(key, credentialsAAD("connection-credentials", r.id, keyID), r.raw)
		if err != nil {
			return nil, err
		}
		sealed, err := sealWithKeyID(newID, newKey, credentialsAAD("connection-credentials", r.id, newID), plain)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE connection_profiles SET credentials_encrypted=$1, updated_at=now() WHERE id=$2`, sealed, r.id); err != nil {
			return nil, err
		}
	}
	val, _ := json.Marshal(newID)
	if _, err := tx.Exec(ctx, `INSERT INTO platform_meta(key, value) VALUES('platform_key_id', $1)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value, updated_at=now()`, val); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return c.Load()
}

// SetConnectionRetention sets or clears a connection's retention override.
func (s *Store) SetConnectionRetention(ctx context.Context, connectionID string, days *int, actorID string) error {
	if days == nil {
		_, err := s.Pool.Exec(ctx, `DELETE FROM connection_retention WHERE connection_id=$1`, connectionID)
		return err
	}
	if *days < 1 || *days > 3650 {
		return errors.New("retention_days must be between 1 and 3650")
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO connection_retention(connection_id, retention_days, updated_by, updated_at)
		VALUES($1,$2,$3,now())
		ON CONFLICT (connection_id) DO UPDATE SET retention_days=excluded.retention_days, updated_by=excluded.updated_by, updated_at=now()`,
		connectionID, *days, actorID)
	return err
}

// ConnectionRetention returns override map keyed by connection id.
func (s *Store) ConnectionRetention(ctx context.Context) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT connection_id, retention_days FROM connection_retention`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var days int
		if err := rows.Scan(&id, &days); err != nil {
			return nil, err
		}
		out[id] = days
	}
	return out, rows.Err()
}

// EnabledConnection reports whether a connection is enabled.
func (s *Store) EnabledConnection(ctx context.Context, id string) bool {
	var enabled bool
	err := s.Pool.QueryRow(ctx, `SELECT enabled FROM connection_profiles WHERE id=$1 OR name=$1`, id).Scan(&enabled)
	return err == nil && enabled
}

// EnabledConnections resolves enabled flags for a batch of connection IDs or
// names in one query. Unknown references map to false.
func (s *Store) EnabledConnections(ctx context.Context, refs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	unique := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		unique = append(unique, ref)
	}
	if len(unique) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, name, enabled FROM connection_profiles
		WHERE id = ANY($1) OR name = ANY($1)`, unique)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var enabled bool
		if err := rows.Scan(&id, &name, &enabled); err != nil {
			return nil, err
		}
		out[id] = enabled
		out[name] = enabled
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

var _ store.ConfigStore = (*ConnectionsStore)(nil)
