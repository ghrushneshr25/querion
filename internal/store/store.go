package store

import (
	"bytes"
	"encoding/base64"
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
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
)

const (
	// SchemaVersion is the version of the decrypted connections payload.
	SchemaVersion = 2
	// MaxFileBytes is a defensive cap for the encrypted file.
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

// Store is the encrypted connections store.
type Store struct {
	path string
	keys KeyProvider
	mu   sync.Mutex
}

func New(path string, keys KeyProvider) *Store {
	return &Store{path: path, keys: keys}
}

// DefaultPath returns ~/.querion/connections.json.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".querion", "connections.json"), nil
}

func (s *Store) Path() string { return s.path }

// Load reads, decrypts, normalizes, and validates the store.
func (s *Store) Load() (*Snapshot, error) {
	if err := securePath(s.path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return &Snapshot{Config: &config.Config{}, State: "absent"}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("%w: store exceeds %d bytes", ErrCorrupt, MaxFileBytes)
	}
	var probe struct {
		Encryption json.RawMessage `json:"encryption"`
	}
	if json.Unmarshal(data, &probe) == nil && len(probe.Encryption) > 0 && string(probe.Encryption) != "null" {
		return s.openEncrypted(data)
	}
	return s.openPlain(data)
}

func (s *Store) openPlain(data []byte) (*Snapshot, error) {
	var p payload
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%w: parse store: %v", ErrCorrupt, err)
	}
	return snapshotFromPayload(&p, hashBytes(data), false, "")
}

func (s *Store) openEncrypted(data []byte) (*Snapshot, error) {
	env, err := decodeEnvelope(data)
	if err != nil {
		return nil, err
	}
	key, err := s.keys.Get(env.Encryption.KeyID)
	if err != nil {
		return nil, err
	}
	nonce, err := base64.RawStdEncoding.DecodeString(env.Encryption.Nonce)
	if err != nil {
		return nil, fmt.Errorf("%w: nonce: %v", ErrCorrupt, err)
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(env.Encryption.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: ciphertext: %v", ErrCorrupt, err)
	}
	plaintext, err := decrypt(key, nonce, ciphertext, env.Encryption.KeyID)
	if err != nil {
		return nil, fmt.Errorf("%w: decrypt: %v", ErrCorrupt, err)
	}
	var p payload
	if err := json.Unmarshal(plaintext, &p); err != nil {
		return nil, fmt.Errorf("%w: payload: %v", ErrCorrupt, err)
	}
	return snapshotFromPayload(&p, hashBytes(data), true, env.Encryption.KeyID)
}

func snapshotFromPayload(p *payload, revision string, encrypted bool, keyID string) (*Snapshot, error) {
	if p.Version != SchemaVersion {
		return nil, fmt.Errorf("%w: unsupported payload version %d", ErrCorrupt, p.Version)
	}
	cfg := &config.Config{}
	for _, raw := range p.Connections {
		var profile config.Profile
		if err := json.Unmarshal(raw, &profile); err != nil {
			return nil, fmt.Errorf("%w: connection: %v", ErrCorrupt, err)
		}
		cfg.Profiles = append(cfg.Profiles, profile)
	}
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	canonical, err := canonicalConfig(cfg)
	if err != nil {
		return nil, err
	}
	state := "ready"
	if len(cfg.Profiles) == 0 {
		state = "empty"
	}
	return &Snapshot{
		Config:      cfg,
		Revision:    revision,
		ContentHash: hashBytes(canonical),
		State:       state,
		Encrypted:   encrypted,
		KeyID:       keyID,
	}, nil
}

// Save applies a compare-and-swap mutation under a sidecar lock.
func (s *Store) Save(u Update) (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	lock, err := newFileLock(s.path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer func() { _ = lock.Unlock() }()

	current, err := s.Load()
	if err != nil {
		return nil, err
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
	canonical, err := canonicalConfig(cfg)
	if err != nil {
		return nil, err
	}
	data := canonical
	if current.Encrypted {
		raw, err := os.ReadFile(s.path)
		if err != nil {
			return nil, err
		}
		env, err := decodeEnvelope(raw)
		if err != nil {
			return nil, err
		}
		key, err := s.keys.Get(env.Encryption.KeyID)
		if err != nil {
			return nil, err
		}
		enc, err := encrypt(env.Encryption.KeyID, key, canonical)
		if err != nil {
			return nil, err
		}
		data, err = json.MarshalIndent(enc, "", "  ")
		if err != nil {
			return nil, err
		}
	}
	if err := atomicWrite(s.path, data); err != nil {
		return nil, err
	}
	return s.Load()
}

// EnableEncryption converts a plaintext store into an encrypted one.
func (s *Store) EnableEncryption() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	lock, err := newFileLock(s.path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer func() { _ = lock.Unlock() }()
	current, err := s.Load()
	if err != nil {
		return nil, err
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
	if err := ensureProfileIDs(current.Config); err != nil {
		return nil, err
	}
	canonical, err := canonicalConfig(current.Config)
	if err != nil {
		return nil, err
	}
	env, err := encrypt(keyID, key, canonical)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(s.path, data); err != nil {
		return nil, err
	}
	return s.Load()
}

// DisableEncryption rewrites the store as plaintext (still 0600).
func (s *Store) DisableEncryption() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	lock, err := newFileLock(s.path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer func() { _ = lock.Unlock() }()
	current, err := s.Load()
	if err != nil {
		return nil, err
	}
	if !current.Encrypted {
		return current, nil
	}
	if err := ensureProfileIDs(current.Config); err != nil {
		return nil, err
	}
	canonical, err := canonicalConfig(current.Config)
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(s.path, canonical); err != nil {
		return nil, err
	}
	return s.Load()
}

func (s *Store) conflict(current *Snapshot, u Update) error {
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
		if data, err := os.ReadFile(s.path); err == nil {
			backup := fmt.Sprintf("%s.bak.%s", s.path, time.Now().UTC().Format("20060102T150405"))
			if err := os.WriteFile(backup, data, 0600); err != nil {
				return nil, err
			}
			_ = os.Chmod(backup, 0600)
		}
	}
	return s.Save(Update{Force: true, Mutate: func(dst *config.Config) error {
		*dst = *cfg
		return nil
	}})
}

// Rekey writes a new key and envelope, then keeps the old key for backups.
func (s *Store) Rekey() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ensureDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	lock, err := newFileLock(s.path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer func() { _ = lock.Unlock() }()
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
	if err := ensureProfileIDs(current.Config); err != nil {
		return nil, err
	}
	canonical, err := canonicalConfig(current.Config)
	if err != nil {
		return nil, err
	}
	env, err := encrypt(keyID, key, canonical)
	if err != nil {
		return nil, err
	}
	nonce, err := base64.RawStdEncoding.DecodeString(env.Encryption.Nonce)
	if err != nil {
		return nil, err
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(env.Encryption.Ciphertext)
	if err != nil {
		return nil, err
	}
	verified, err := decrypt(key, nonce, ciphertext, keyID)
	if err != nil || !bytes.Equal(verified, canonical) {
		return nil, fmt.Errorf("%w: new envelope did not verify", ErrCorrupt)
	}
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(s.path, data); err != nil {
		return nil, err
	}
	// The old key is intentionally retained: ciphertext backups remain
	// readable with the key ID they reference.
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
	if strings.Contains(lower, "password") || strings.Contains(lower, "secret") {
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

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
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

// HasInlineSecret reports whether a profile would store a plaintext password.
func HasInlineSecret(p config.Profile) bool {
	return p.Credentials.Provider == "inline" && p.Credentials.Password != "" && !strings.Contains(p.Credentials.Password, "${")
}
