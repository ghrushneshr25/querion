package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/ghrushneshr25/querion/internal/config"
)

const (
	// SchemaVersion is the version of the connections payload stored in the
	// SQLite profiles table.
	SchemaVersion = 2
	// MaxFileBytes is a defensive cap for a legacy JSON store being migrated.
	MaxFileBytes = 16 << 20
)

var (
	ErrLocked   = errors.New("store locked")
	ErrCorrupt  = errors.New("store corrupt")
	ErrConflict = errors.New("store conflict")
)

// Snapshot is a decrypted, validated view of the store.
type Snapshot struct {
	Config      *config.Config
	Revision    string
	ContentHash string
	State       string
	Encrypted   bool
	KeyID       string
}

// Conflict describes a stale or conflicting save.
type Conflict struct {
	Revision    string
	ContentHash string
	Profile     string
	Current     *config.Profile
	Base        *config.Profile
	Fields      map[string]FieldConflict
}

type FieldConflict struct {
	Mine   any `json:"mine,omitempty"`
	Theirs any `json:"theirs,omitempty"`
}

func (c *Conflict) Error() string {
	if c.Profile == "" {
		return fmt.Sprintf("%v: store revision changed", ErrConflict)
	}
	return fmt.Sprintf("%v: profile %q changed since it was loaded", ErrConflict, c.Profile)
}

func (c *Conflict) Unwrap() error { return ErrConflict }

// Update is a compare-and-swap mutation.
type Update struct {
	ExpectedRevision string
	Profile          string
	BaseFingerprint  string
	Base             *config.Profile
	Draft            *config.Profile
	Mutate           func(*config.Config) error
	Force            bool
}

// ConfigStore is the connection-store surface used by the daemon, web UI, and
// TUI. The legacy SQLite *Store and the PostgreSQL platform store both
// implement it.
type ConfigStore interface {
	Load() (*Snapshot, error)
	Save(Update) (*Snapshot, error)
	Import(path string, merge, replace bool) (*Snapshot, error)
	EnableEncryption() (*Snapshot, error)
	DisableEncryption() (*Snapshot, error)
	Rekey() (*Snapshot, error)
	Path() string
}

// Store is the SQLite-backed connections store.
type Store struct {
	path string
	keys KeyProvider
	mu   sync.Mutex
}

func New(path string, keys KeyProvider) *Store {
	return &Store{path: path, keys: keys}
}

// DefaultPath returns ~/.querion/connections.db.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".querion", "connections.db"), nil
}

func (s *Store) Path() string { return s.path }

// Backend identifies this store implementation.
func (s *Store) Backend() string { return "sqlite" }

// Load reads, decrypts, normalizes, and validates the store.
func (s *Store) Load() (*Snapshot, error) {
	ctx := context.Background()
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	_, statErr := os.Lstat(s.path)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := s.migrateLegacyIfNeeded(ctx); err != nil {
			return nil, err
		}
		if _, statErr = os.Lstat(s.path); errors.Is(statErr, os.ErrNotExist) {
			return &Snapshot{Config: &config.Config{}, State: "absent"}, nil
		} else if statErr != nil {
			return nil, statErr
		}
	} else if statErr != nil {
		return nil, statErr
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	snap, err := s.readSnapshot(ctx, db)
	if err != nil {
		return nil, err
	}
	_ = secureSidecars(s.path)
	return snap, nil
}

// Save applies a compare-and-swap mutation inside a SQLite write transaction.
func (s *Store) Save(u Update) (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	if err := s.migrateLegacyIfNeeded(ctx); err != nil {
		return nil, err
	}

	_, statErr := os.Lstat(s.path)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return nil, statErr
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		_ = db.Close()
		if created && !committed {
			removeSQLiteFiles(s.path)
		}
	}()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifyDBErr(err, "begin save")
	}
	defer func() { _ = tx.Rollback() }()

	var current *Snapshot
	if created {
		if err := createSchemaTx(ctx, tx); err != nil {
			return nil, err
		}
		current = &Snapshot{Config: &config.Config{}, State: "absent"}
	} else {
		current, err = s.readSnapshot(ctx, tx)
		if err != nil {
			return nil, err
		}
	}
	if !u.Force && u.ExpectedRevision != "" && current.State != "absent" && u.ExpectedRevision != current.Revision {
		return nil, s.conflict(current, u)
	}
	if !u.Force && u.Profile != "" && u.BaseFingerprint != "" {
		p, ok := findProfile(current.Config, u.Profile)
		if !ok {
			return nil, s.conflict(current, u)
		}
		fp, err := Fingerprint(p)
		if err != nil {
			return nil, err
		}
		if fp != u.BaseFingerprint {
			return nil, s.conflict(current, u)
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
		key, err = s.keys.Get(keyID)
		if err != nil {
			return nil, err
		}
	}
	if err := writeStoreTx(ctx, tx, cfg, current.Encrypted, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyDBErr(err, "commit save")
	}
	committed = true
	_ = secureSidecars(s.path)
	_ = db.Close()
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	return s.Load()
}

// EnableEncryption rewrites the store with AES-256-GCM encrypted profile payloads.
func (s *Store) EnableEncryption() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	if err := s.migrateLegacyIfNeeded(ctx); err != nil {
		return nil, err
	}

	_, statErr := os.Lstat(s.path)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return nil, statErr
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		_ = db.Close()
		if created && !committed {
			removeSQLiteFiles(s.path)
		}
	}()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifyDBErr(err, "begin encrypt")
	}
	defer func() { _ = tx.Rollback() }()

	var current *Snapshot
	if created {
		if err := createSchemaTx(ctx, tx); err != nil {
			return nil, err
		}
		current = &Snapshot{Config: &config.Config{}, State: "absent"}
	} else {
		current, err = s.readSnapshot(ctx, tx)
		if err != nil {
			return nil, err
		}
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
	if err := s.keys.Set(keyID, key); err != nil {
		return nil, err
	}
	if err := writeStoreTx(ctx, tx, current.Config, true, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyDBErr(err, "commit encrypt")
	}
	committed = true
	_ = vacuumDB(ctx, db)
	_ = secureSidecars(s.path)
	_ = db.Close()
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	return s.Load()
}

// DisableEncryption rewrites the store as plaintext (still 0600).
func (s *Store) DisableEncryption() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	if err := s.migrateLegacyIfNeeded(ctx); err != nil {
		return nil, err
	}
	current, err := s.Load()
	if err != nil {
		return nil, err
	}
	if !current.Encrypted {
		return current, nil
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifyDBErr(err, "begin decrypt")
	}
	defer func() { _ = tx.Rollback() }()
	cur, err := s.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !cur.Encrypted {
		return cur, nil
	}
	if err := writeStoreTx(ctx, tx, cur.Config, false, "", nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyDBErr(err, "commit decrypt")
	}
	_ = vacuumDB(ctx, db)
	_ = secureSidecars(s.path)
	_ = db.Close()
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	return s.Load()
}

func (s *Store) conflict(current *Snapshot, u Update) error {
	return buildConflict(current, u)
}

// buildConflict is shared by the SQLite and PostgreSQL stores.
func buildConflict(current *Snapshot, u Update) error {
	c := &Conflict{
		Revision:    current.Revision,
		ContentHash: current.ContentHash,
		Profile:     u.Profile,
		Fields:      map[string]FieldConflict{},
	}
	if u.Profile != "" {
		if p, ok := findProfile(current.Config, u.Profile); ok {
			c.Current = redactProfile(p)
			if u.Draft != nil {
				c.Fields = diffProfiles(p, u.Draft)
			}
		}
	}
	if u.Base != nil {
		c.Base = redactProfile(u.Base)
	}
	return c
}

// Import reads a legacy config with a profiles root and writes the store.
func (s *Store) Import(path string, merge, replace bool) (*Snapshot, error) {
	legacy, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	current, err := s.Load()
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
	for _, p := range legacy.Profiles {
		if _, exists := findProfile(cfg, p.Name); exists {
			return nil, fmt.Errorf("%w: duplicate connection name %q", ErrConflict, p.Name)
		}
		cfg.Profiles = append(cfg.Profiles, p)
	}
	if !merge {
		cfg = cloneConfig(legacy)
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, err
	}
	if replace && current.State == "ready" {
		if err := s.backupStore(); err != nil {
			return nil, err
		}
	}
	return s.Save(Update{Force: true, Mutate: func(dst *config.Config) error {
		*dst = *cfg
		return nil
	}})
}

// Rekey writes a new key and re-encrypts the profiles, then keeps the old key
// for backups.
func (s *Store) Rekey() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	if err := s.migrateLegacyIfNeeded(ctx); err != nil {
		return nil, err
	}
	current, err := s.Load()
	if err != nil {
		return nil, err
	}
	if current.State == "absent" {
		return nil, fmt.Errorf("%w: no store to rekey", ErrCorrupt)
	}
	if !current.Encrypted {
		return nil, fmt.Errorf("store is not encrypted; enable encryption first")
	}
	db, err := openSQLite(s.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifyDBErr(err, "begin rekey")
	}
	defer func() { _ = tx.Rollback() }()
	cur, err := s.readSnapshot(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !cur.Encrypted {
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
	if err := s.keys.Set(keyID, key); err != nil {
		return nil, err
	}
	if err := writeStoreTx(ctx, tx, cur.Config, true, keyID, key); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyDBErr(err, "commit rekey")
	}
	_ = vacuumDB(ctx, db)
	_ = secureSidecars(s.path)
	_ = db.Close()
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	// The old key is intentionally retained in the key provider: encrypted
	// backups remain readable with the key ID they reference.
	return s.Load()
}

func ensureProfileIDs(cfg *config.Config) error {
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID != "" {
			continue
		}
		id, err := config.NewProfileID()
		if err != nil {
			return err
		}
		cfg.Profiles[i].ID = id
	}
	return nil
}

func canonicalConfig(cfg *config.Config) ([]byte, error) {
	p := payload{Version: SchemaVersion}
	for i := range cfg.Profiles {
		raw, err := json.Marshal(cfg.Profiles[i])
		if err != nil {
			return nil, err
		}
		p.Connections = append(p.Connections, raw)
	}
	return json.Marshal(p)
}

// Fingerprint returns a stable hash of a normalized profile.
func Fingerprint(p *config.Profile) (string, error) {
	return config.ProfileFingerprint(*p)
}

func findProfile(cfg *config.Config, name string) (*config.Profile, bool) {
	if cfg == nil {
		return nil, false
	}
	return cfg.ProfileByName(name)
}

func cloneConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return &config.Config{}
	}
	out := &config.Config{Profiles: make([]config.Profile, len(cfg.Profiles))}
	for i := range cfg.Profiles {
		out.Profiles[i] = deepCopyProfile(cfg.Profiles[i])
	}
	return out
}

func deepCopyProfile(p config.Profile) config.Profile {
	// config.Profile contains only value fields and a map; clone the map.
	if p.AWS != nil {
		aws := *p.AWS
		if aws.SSMTunnel != nil {
			t := *aws.SSMTunnel
			t.Parameters = cloneMap(t.Parameters)
			aws.SSMTunnel = &t
		}
		p.AWS = &aws
	}
	return p
}

func cloneMap(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func diffProfiles(theirs, mine *config.Profile) map[string]FieldConflict {
	out := map[string]FieldConflict{}
	tm := flatProfile(theirs)
	mm := flatProfile(mine)
	keys := map[string]struct{}{}
	for k := range tm {
		keys[k] = struct{}{}
	}
	for k := range mm {
		keys[k] = struct{}{}
	}
	for k := range keys {
		if !reflect.DeepEqual(tm[k], mm[k]) {
			out[k] = FieldConflict{Mine: redactField(k, mm[k]), Theirs: redactField(k, tm[k])}
		}
	}
	return out
}

func flatProfile(p *config.Profile) map[string]any {
	out := map[string]any{}
	if p == nil {
		return out
	}
	b, _ := json.Marshal(p)
	var v any
	_ = json.Unmarshal(b, &v)
	flattenValue("", v, out)
	return out
}

func flattenValue(prefix string, v any, out map[string]any) {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flattenValue(key, child, out)
		}
	case []any:
		raw, _ := json.Marshal(t)
		out[prefix] = string(raw)
	default:
		out[prefix] = v
	}
}

func redactField(path string, v any) any {
	lower := strings.ToLower(path)
	if strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "api_key") {
		if v != nil && v != "" {
			return "[redacted]"
		}
	}
	return v
}

func redactProfile(p *config.Profile) *config.Profile {
	if p == nil {
		return nil
	}
	cp := deepCopyProfile(*p)
	if cp.Credentials.Password != "" {
		cp.Credentials.Password = "[redacted]"
	}
	if cp.Credentials.APIKey != "" {
		cp.Credentials.APIKey = "[redacted]"
	}
	if cp.Credentials.SecretID != "" {
		cp.Credentials.SecretID = "[redacted]"
	}
	return &cp
}

// FlatProfile returns leaf-level fields for conflict display and merges.
func FlatProfile(p *config.Profile) map[string]any {
	return flatProfile(p)
}

// MergeProfiles applies one side's non-overlapping changes and records
// conflicting leaf paths. choices maps a path to true for "mine" and false for
// "theirs". It never writes the store; the caller decides whether to save.
func MergeProfiles(base, mine, theirs *config.Profile, choices map[string]bool) (*config.Profile, []string, error) {
	b := flatProfile(base)
	m := flatProfile(mine)
	t := flatProfile(theirs)
	keys := map[string]struct{}{}
	for k := range b {
		keys[k] = struct{}{}
	}
	for k := range m {
		keys[k] = struct{}{}
	}
	for k := range t {
		keys[k] = struct{}{}
	}
	out := map[string]any{}
	for k, v := range t {
		out[k] = v
	}
	var unresolved []string
	for k := range keys {
		bv, bOK := b[k]
		mv, mOK := m[k]
		tv, tOK := t[k]
		mChanged := bOK != mOK || (bOK && mOK && !reflect.DeepEqual(bv, mv))
		tChanged := bOK != tOK || (bOK && tOK && !reflect.DeepEqual(bv, tv))
		switch {
		case mChanged && !tChanged:
			if mOK {
				out[k] = mv
			} else {
				delete(out, k)
			}
		case mChanged && tChanged:
			if mOK == tOK && (!mOK || reflect.DeepEqual(mv, tv)) {
				continue
			}
			choice, ok := choices[k]
			if !ok {
				unresolved = append(unresolved, k)
				continue
			}
			if choice {
				if mOK {
					out[k] = mv
				} else {
					delete(out, k)
				}
			}
		}
	}
	if len(unresolved) > 0 {
		sort.Strings(unresolved)
		return nil, unresolved, nil
	}
	nested := map[string]any{}
	for k, v := range out {
		setFlat(nested, k, v)
	}
	raw, err := json.Marshal(nested)
	if err != nil {
		return nil, nil, err
	}
	var p config.Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, nil, err
	}
	return &p, nil, nil
}

func setFlat(dst map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	cur := dst
	for _, part := range parts[:len(parts)-1] {
		next, ok := cur[part].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[part] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
}

func ensureDir(dir string) error {
	if dir == "" {
		return nil
	}
	if fi, err := os.Lstat(dir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlinked store directory %s", dir)
		}
		if !fi.IsDir() {
			return fmt.Errorf("store parent %s is not a directory", dir)
		}
		return os.Chmod(dir, 0700)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.Chmod(dir, 0700)
}

// securePath refuses symlinks and repairs loose permissions on the store file
// and its parent directory. It is intentionally conservative: an unexpected
// file type is a hard error, not a reason to guess.
func securePath(path string) error {
	dir := filepath.Dir(path)
	if di, err := os.Lstat(dir); err == nil {
		if di.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: store directory is a symlink", ErrCorrupt)
		}
		if !di.IsDir() {
			return fmt.Errorf("%w: store parent is not a directory", ErrCorrupt)
		}
		if runtime.GOOS != "windows" && di.Mode().Perm()&0077 != 0 {
			if err := os.Chmod(dir, 0700); err != nil {
				return fmt.Errorf("%w: repair store directory mode: %v", ErrCorrupt, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: store file is a symlink", ErrCorrupt)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: store is not a regular file", ErrCorrupt)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0 {
		if err := os.Chmod(path, 0600); err != nil {
			return fmt.Errorf("%w: repair store mode: %v", ErrCorrupt, err)
		}
	}
	return nil
}

// secureSidecars refuses symlinked SQLite sidecar files and repairs their
// permissions.
func secureSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		p := path + suffix
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: store sidecar is a symlink", ErrCorrupt)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: store sidecar is not a regular file", ErrCorrupt)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0 {
			if err := os.Chmod(p, 0600); err != nil {
				return fmt.Errorf("%w: repair store sidecar mode: %v", ErrCorrupt, err)
			}
		}
	}
	return nil
}

// RedactSummary is used by control/CLI output; it never returns secret values.
func RedactSummary(s *Snapshot) map[string]any {
	out := map[string]any{"state": s.State, "revision": s.Revision, "content_hash": s.ContentHash}
	var names []string
	for _, p := range s.Config.Profiles {
		names = append(names, p.Name)
	}
	out["profiles"] = names
	return out
}

// HasInlineSecret reports whether a profile would store a plaintext password
// or API key.
func HasInlineSecret(p config.Profile) bool {
	if p.Credentials.Password != "" && p.Credentials.Provider == "inline" && !strings.Contains(p.Credentials.Password, "${") {
		return true
	}
	if p.Credentials.APIKey != "" && !strings.Contains(p.Credentials.APIKey, "${") {
		return true
	}
	return false
}
