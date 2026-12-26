package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"
)

func TestPersonalStoreURL(t *testing.T) {
	t.Setenv("QUERION_PERSONAL_STORE_URL", "  postgres://user:pass@localhost:5432/querion  ")
	if got := PersonalStoreURL(); got != "postgres://user:pass@localhost:5432/querion" {
		t.Fatalf("PersonalStoreURL() = %q", got)
	}
	t.Setenv("QUERION_PERSONAL_STORE_URL", "")
	if got := PersonalStoreURL(); got != "" {
		t.Fatalf("PersonalStoreURL() = %q, want empty", got)
	}
}

func TestOpenPersonalDefaultsToSQLite(t *testing.T) {
	t.Setenv("QUERION_PERSONAL_STORE_URL", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, closeStore, err := OpenPersonal(&MemoryKeyProvider{Keys: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	if _, ok := st.(*Store); !ok {
		t.Fatalf("store type = %T, want *Store", st)
	}
	if got, ok := st.(interface{ Backend() string }); !ok || got.Backend() != "sqlite" {
		t.Fatalf("backend = %v", st)
	}
	want := filepath.Join(home, ".querion", "connections.db")
	if st.Path() != want {
		t.Fatalf("path = %q, want %q", st.Path(), want)
	}
}

func TestOpenPersonalRejectsInvalidPostgresURL(t *testing.T) {
	t.Setenv("QUERION_PERSONAL_STORE_URL", "://not-a-valid-url")
	if _, _, err := OpenPersonal(&MemoryKeyProvider{}); err == nil {
		t.Fatal("expected invalid PostgreSQL URL error")
	}
}

func TestOpenPersonalRejectsUnreachablePostgres(t *testing.T) {
	t.Setenv("QUERION_PERSONAL_STORE_URL", "postgres://user:pass@127.0.0.1:1/querion?connect_timeout=1")
	if _, _, err := OpenPersonal(&MemoryKeyProvider{}); err == nil {
		t.Fatal("expected connection error")
	}
}

// TestPostgresStoreParity exercises the PostgreSQL Personal store against a
// live PostgreSQL server using the same TEST_PG_* variables as the other
// integration tests. It drops and recreates only the personal_store_* tables.
func TestPostgresStoreParity(t *testing.T) {
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("set TEST_PG_INTEGRATION=1 to run")
	}
	pass := os.Getenv("TEST_PG_PASSWORD")
	if pass == "" {
		t.Skip("TEST_PG_PASSWORD not set")
	}
	host := os.Getenv("TEST_PG_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("TEST_PG_PORT")
	if port == "" {
		port = "5432"
	}
	user := os.Getenv("TEST_PG_USER")
	if user == "" {
		user = "postgres"
	}
	database := os.Getenv("TEST_PG_DATABASE")
	if database == "" {
		database = "postgres"
	}
	dsn := "postgres://" + user + ":" + pass + "@" + host + ":" + port + "/" + database + "?sslmode=disable"
	ctx := context.Background()

	keys := &MemoryKeyProvider{Keys: map[string][]byte{}}
	st, err := NewPostgres(ctx, dsn, keys)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() {
		_, _ = st.pool.Exec(ctx, `DROP TABLE IF EXISTS personal_store_profiles`)
		_, _ = st.pool.Exec(ctx, `DROP TABLE IF EXISTS personal_store_meta`)
	}
	drop()
	if _, err := st.pool.Exec(ctx, `SELECT pg_advisory_unlock_all()`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = NewPostgres(ctx, dsn, keys)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		drop()
		st.Close()
	}()

	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "absent" {
		t.Fatalf("initial state = %q, want absent", snap.State)
	}

	p := profile("local")
	p.Credentials.Password = "super-secret-password"
	snap, err = st.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, p)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "ready" || len(snap.Config.Profiles) != 1 || snap.Encrypted {
		t.Fatalf("unexpected saved snapshot: %+v", snap)
	}
	if snap.Config.Profiles[0].ID == "" {
		t.Fatal("save did not assign a profile id")
	}
	if _, err := st.Save(Update{ExpectedRevision: "stale", Mutate: func(c *config.Config) error { return nil }}); err == nil {
		t.Fatal("expected stale revision conflict")
	}

	// A fresh store instance with no local state must see the persisted profile.
	reopened, err := NewPostgres(ctx, dsn, keys)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.Load()
	reopened.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Config.Profiles) != 1 {
		t.Fatalf("reopened profiles = %d", len(loaded.Config.Profiles))
	}
	if loaded.Config.Profiles[0].Credentials.Password != "super-secret-password" {
		t.Fatalf("credentials not persisted: %+v", loaded.Config.Profiles[0].Credentials)
	}
	if loaded.Revision != snap.Revision || loaded.ContentHash != snap.ContentHash {
		t.Fatalf("revision/hash changed across reopen: %q/%q vs %q/%q", loaded.Revision, loaded.ContentHash, snap.Revision, snap.ContentHash)
	}

	enc, err := st.EnableEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if !enc.Encrypted || enc.KeyID == "" {
		t.Fatalf("encryption not enabled: %+v", enc)
	}
	var raw []byte
	if err := st.pool.QueryRow(ctx, `SELECT payload FROM personal_store_profiles`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if string(raw) == "" || strings.Contains(string(raw), "super-secret-password") || strings.Contains(string(raw), `"local"`) {
		t.Fatalf("encrypted payload leaked plaintext: %s", raw)
	}
	loaded, err = st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.Profiles[0].Credentials.Password != "super-secret-password" || !loaded.Encrypted {
		t.Fatalf("encrypted load failed: %+v", loaded)
	}
	rekeyed, err := st.Rekey()
	if err != nil {
		t.Fatal(err)
	}
	if rekeyed.KeyID == enc.KeyID {
		t.Fatal("rekey did not rotate key id")
	}
	plain, err := st.DisableEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if plain.Encrypted {
		t.Fatal("expected plaintext after disabling encryption")
	}
}
