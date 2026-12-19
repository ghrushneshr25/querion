package platform

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/version"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

const migrationLockKey int64 = 0x71756572696f6e // "querion"

// Store is the PostgreSQL-backed platform repository.
type Store struct {
	Pool     *pgxpool.Pool
	Keys     KeyProvider
	Instance uuid.UUID
	cfg      Config
}

func OpenPool(ctx context.Context, cfg Config) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse QUERION_DATABASE_URL: %w", err)
	}
	if cfg.MaxConns > 0 {
		pc.MaxConns = cfg.MaxConns
	}
	if cfg.MinConns > 0 {
		pc.MinConns = cfg.MinConns
	}
	if cfg.ConnectTimeout > 0 {
		pc.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect platform PostgreSQL: %w", err)
	}
	return pool, nil
}

type migration struct {
	version int
	name    string
	body    string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(e.Name(), "_", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid migration filename %q", e.Name())
		}
		v, err := strconv.Atoi(parts[0])
		if err != nil {
			return nil, fmt.Errorf("invalid migration version %q: %w", e.Name(), err)
		}
		data, err := migrationFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: e.Name(), body: string(data)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

func migrationChecksum(body string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(body)))
	return hex.EncodeToString(sum[:])
}

// Migrate applies pending schema migrations under a PostgreSQL advisory lock.
func Migrate(ctx context.Context, pool *pgxpool.Pool, auto bool) (int, error) {
	migrations, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		return 0, fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrationLockKey) }()

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY,
		name text NOT NULL,
		checksum text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now(),
		execution_ms integer NOT NULL DEFAULT 0
	)`); err != nil {
		return 0, fmt.Errorf("bootstrap schema_migrations: %w", err)
	}
	rows, err := conn.Query(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return 0, err
	}
	applied := map[int]struct {
		name     string
		checksum string
	}{}
	for rows.Next() {
		var v int
		var name, checksum string
		if err := rows.Scan(&v, &name, &checksum); err != nil {
			rows.Close()
			return 0, err
		}
		applied[v] = struct {
			name     string
			checksum string
		}{name: name, checksum: checksum}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	known := map[int]bool{}
	for _, m := range migrations {
		known[m.version] = true
	}
	for v, a := range applied {
		if !known[v] {
			return 0, fmt.Errorf("schema version %d is newer than this binary supports; upgrade querion", v)
		}
		m := migration{}
		for _, x := range migrations {
			if x.version == v {
				m = x
				break
			}
		}
		if migrationChecksum(m.body) != a.checksum {
			return 0, fmt.Errorf("migration %d (%s) checksum mismatch", v, a.name)
		}
	}
	pending := 0
	for _, m := range migrations {
		if _, ok := applied[m.version]; ok {
			continue
		}
		if !auto {
			return pending, fmt.Errorf("pending schema migration %d (%s); run `querion migrate up`", m.version, m.name)
		}
		start := time.Now()
		tx, err := conn.Begin(ctx)
		if err != nil {
			return pending, err
		}
		if _, err := tx.Exec(ctx, m.body); err != nil {
			_ = tx.Rollback(ctx)
			return pending, fmt.Errorf("apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO schema_migrations(version, name, checksum, execution_ms) VALUES($1,$2,$3,$4)`,
			m.version, m.name, migrationChecksum(m.body), time.Since(start).Milliseconds()); err != nil {
			_ = tx.Rollback(ctx)
			return pending, err
		}
		if err := tx.Commit(ctx); err != nil {
			return pending, err
		}
		pending++
	}
	return pending, nil
}

// MigrationStatus returns applied version numbers and pending migrations.
func MigrationStatus(ctx context.Context, pool *pgxpool.Pool) (applied []int, pending []int, err error) {
	migrations, err := loadMigrations()
	if err != nil {
		return nil, nil, err
	}
	rows, err := pool.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		// schema_migrations may not exist yet
		return []int{}, allVersions(migrations), nil
	}
	defer rows.Close()
	have := map[int]bool{}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, nil, err
		}
		have[v] = true
		applied = append(applied, v)
	}
	for _, m := range migrations {
		if !have[m.version] {
			pending = append(pending, m.version)
		}
	}
	return applied, pending, rows.Err()
}

func allVersions(ms []migration) []int {
	out := make([]int, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.version)
	}
	return out
}

func newUUID() uuid.UUID {
	return uuid.New()
}

// OpenStore creates/migrates the platform schema and registers the instance.
func OpenStore(ctx context.Context, cfg Config, keys KeyProvider) (*Store, error) {
	pool, err := OpenPool(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err := Migrate(ctx, pool, cfg.AutoMigrate); err != nil {
		pool.Close()
		return nil, err
	}
	if keys == nil {
		keys = FileKeyProvider{}
	}
	instID := uuid.New()
	if cfg.InstanceID != "" {
		if parsed, err := uuid.Parse(cfg.InstanceID); err == nil {
			instID = parsed
		}
	}
	s := &Store{Pool: pool, Keys: keys, Instance: instID, cfg: cfg}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO instances(id, name, version, started_at, last_seen_at)
		VALUES($1,$2,$3,$4,$4)
		ON CONFLICT (id) DO UPDATE SET version=excluded.version, started_at=excluded.started_at, last_seen_at=excluded.last_seen_at, stopped_at=NULL`,
		instID, instanceName(), Version, now); err != nil {
		pool.Close()
		return nil, err
	}
	if cfg.DefaultRetentionDays > 0 || cfg.QueryTextMode != "" || cfg.SlowQueryThresholdMS > 0 {
		// Seed defaults only if platform_settings is still at its default seed.
		_, _ = pool.Exec(ctx, `UPDATE platform_settings SET
			default_retention_days = CASE WHEN default_retention_days = 180 AND $1 BETWEEN 1 AND 3650 THEN $1 ELSE default_retention_days END,
			query_text_mode = CASE WHEN query_text_mode = 'full' AND $2 IN ('full','redacted','disabled') THEN $2 ELSE query_text_mode END,
			slow_query_threshold_ms = CASE WHEN slow_query_threshold_ms = 1000 AND $3 > 0 THEN $3 ELSE slow_query_threshold_ms END
			WHERE singleton = true`, cfg.DefaultRetentionDays, cfg.QueryTextMode, cfg.SlowQueryThresholdMS)
	}
	return s, nil
}

// Version is kept for compatibility; internal/version is the single source of truth.
var Version = version.Version

func instanceName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "querion"
}

func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.Pool.Exec(ctx, `UPDATE instances SET stopped_at=now(), last_seen_at=now() WHERE id=$1`, s.Instance)
		s.Pool.Close()
	}
}

func (s *Store) Ping(ctx context.Context) error { return s.Pool.Ping(ctx) }

// currentPlatformKey returns the singleton platform key, creating it when
// absent. Keys live only in the KeyProvider, never in PostgreSQL.
func (s *Store) currentPlatformKey(ctx context.Context) (string, []byte, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_meta WHERE key='platform_key_id'`).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	if err == nil {
		var id string
		if err := json.Unmarshal(raw, &id); err != nil {
			return "", nil, err
		}
		key, err := s.Keys.Get(id)
		if err != nil {
			return "", nil, fmt.Errorf("load platform key %s: %w", id, err)
		}
		return id, key, nil
	}
	id, err := newKeyID()
	if err != nil {
		return "", nil, err
	}
	key, err := randomBytes(32)
	if err != nil {
		return "", nil, err
	}
	if err := s.Keys.Set(id, key); err != nil {
		return "", nil, fmt.Errorf("store platform key in key provider: %w", err)
	}
	val, _ := json.Marshal(id)
	_, err = s.Pool.Exec(ctx, `INSERT INTO platform_meta(key, value) VALUES('platform_key_id', $1)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value, updated_at=now()`, val)
	if err != nil {
		return "", nil, err
	}
	return id, key, nil
}

func (s *Store) seal(ctx context.Context, entityType, entityID string, plaintext []byte) ([]byte, error) {
	keyID, key, err := s.currentPlatformKey(ctx)
	if err != nil {
		return nil, err
	}
	return sealWithKeyID(keyID, key, credentialsAAD(entityType, entityID, keyID), plaintext)
}

func (s *Store) open(ctx context.Context, entityType, entityID string, raw []byte) ([]byte, error) {
	keyID, err := EnvelopeKeyID(raw)
	if err != nil {
		return nil, err
	}
	key, err := s.Keys.Get(keyID)
	if err != nil {
		return nil, fmt.Errorf("load key %s: %w", keyID, err)
	}
	return Open(key, credentialsAAD(entityType, entityID, keyID), raw)
}
