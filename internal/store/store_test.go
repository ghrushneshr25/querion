package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
)

func testStore(t *testing.T) (*Store, *MemoryKeyProvider) {
	t.Helper()
	dir := t.TempDir()
	keys := &MemoryKeyProvider{Keys: map[string][]byte{}}
	return New(filepath.Join(dir, ".querion", "connections.json"), keys), keys
}

func profile(name string) config.Profile {
	return config.Profile{
		Name: name,
		Connection: config.Connection{
			Host: "127.0.0.1", Port: 5432, Database: "db", User: "u", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "inline", Password: "${TEST_PG_PASSWORD}"},
		MaxRows:     10,
	}
}

func TestPlaintextAndEncryption(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "ready" || len(snap.Config.Profiles) != 1 || snap.Encrypted {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	fi, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(s.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("dir mode %o", dirInfo.Mode().Perm())
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"local"`) {
		t.Fatalf("expected default plaintext store: %s", raw)
	}
	enc, err := s.EnableEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if !enc.Encrypted {
		t.Fatal("expected encrypted snapshot")
	}
	raw, err = os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"local"`) || strings.Contains(string(raw), "TEST_PG_PASSWORD") || strings.Contains(string(raw), "127.0.0.1") {
		t.Fatalf("store is not ciphertext: %s", raw)
	}
	loaded, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.Profiles[0].Name != "local" || !loaded.Encrypted {
		t.Fatalf("got %+v", loaded)
	}
	plain, err := s.DisableEncryption()
	if err != nil {
		t.Fatal(err)
	}
	if plain.Encrypted {
		t.Fatal("expected plaintext after disabling encryption")
	}
}

func TestSaveConflict(t *testing.T) {
	s, _ := testStore(t)
	first, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Save(Update{ExpectedRevision: "stale", Mutate: func(c *config.Config) error { return nil }})
	var conflict *Conflict
	if !errors.As(err, &conflict) {
		t.Fatalf("got %v, want conflict", err)
	}
	if conflict.Revision != first.Revision {
		t.Fatalf("conflict revision %q != %q", conflict.Revision, first.Revision)
	}
}

func TestFingerprintConflict(t *testing.T) {
	s, _ := testStore(t)
	p := profile("local")
	snap, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, p)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := Fingerprint(&p)
	if err != nil {
		t.Fatal(err)
	}
	// A different base revision is caught first.
	_, err = s.Save(Update{Profile: "local", BaseFingerprint: fp, ExpectedRevision: "stale", Draft: &p})
	var conflict *Conflict
	if !errors.As(err, &conflict) {
		t.Fatalf("got %v, want conflict", err)
	}
	// A matching revision but stale fingerprint is also a conflict.
	_, err = s.Save(Update{Profile: "local", BaseFingerprint: "stale", ExpectedRevision: snap.Revision, Draft: &p})
	if !errors.As(err, &conflict) {
		t.Fatalf("got %v, want conflict", err)
	}
}

func TestSaveAssignsStableProfileIDs(t *testing.T) {
	s, _ := testStore(t)
	snap, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := snap.Config.Profiles[0].ID
	if id == "" {
		t.Fatal("save did not assign a profile id")
	}
	snap2, err := s.Save(Update{ExpectedRevision: snap.Revision, Mutate: func(c *config.Config) error {
		c.Profiles[0].Name = "renamed"
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Config.Profiles[0].ID != id {
		t.Fatalf("rename changed id: %q -> %q", id, snap2.Config.Profiles[0].ID)
	}
	reloaded, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Config.Profiles[0].ID != id {
		t.Fatalf("reload changed id: %q", reloaded.Config.Profiles[0].ID)
	}
}

func TestStoreRejectsV1Payload(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.Save(Update{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path(), []byte(`{"version":1,"connections":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := s.Load()
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "unsupported payload version 1") {
		t.Fatalf("v1 store was not rejected: %v", err)
	}
}

func TestDeleteAndRecreateAssignsNewID(t *testing.T) {
	s, _ := testStore(t)
	snap, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	firstID := snap.Config.Profiles[0].ID
	deleted, err := s.Save(Update{ExpectedRevision: snap.Revision, Mutate: func(c *config.Config) error {
		c.Profiles = nil
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	recreated, err := s.Save(Update{ExpectedRevision: deleted.Revision, Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if recreated.Config.Profiles[0].ID == firstID {
		t.Fatalf("recreated profile kept id %q", firstID)
	}
}

func TestImportAndRekey(t *testing.T) {
	s, _ := testStore(t)
	dir := t.TempDir()
	legacy := filepath.Join(dir, "old.json")
	body := `{"profiles":[{"name":"local","connection":{"host":"127.0.0.1","port":5432,"database":"db","user":"u","sslmode":"disable"},"credentials":{"provider":"inline","password":"${TEST_PG_PASSWORD}"}}]}`
	if err := os.WriteFile(legacy, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Import(legacy, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Config.Profiles) != 1 || snap.Config.Profiles[0].Name != "local" {
		t.Fatalf("got %+v", snap.Config.Profiles)
	}
	if _, err := s.Import(legacy, false, false); err == nil {
		t.Fatal("expected a repeat import to refuse")
	}
	if _, err := s.EnableEncryption(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.Rekey()
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision == snap.Revision {
		t.Fatal("expected a new revision after rekey")
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) == string(before) {
		t.Fatal("expected the envelope to change")
	}
	loaded, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.Profiles[0].Name != "local" {
		t.Fatalf("got %+v", loaded.Config.Profiles)
	}
}

func TestEmptyStore(t *testing.T) {
	s, _ := testStore(t)
	snap, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "absent" {
		t.Fatalf("state %q", snap.State)
	}
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "empty" {
		t.Fatalf("state %q", snap.State)
	}
}

func TestConflictFieldDiffAndRedaction(t *testing.T) {
	s, _ := testStore(t)
	base := profile("local")
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, base)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	fp, err := Fingerprint(&base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		p, _ := c.ProfileByName("local")
		p.Connection.Database = "theirs"
		p.Credentials.Password = "theirs-secret"
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	draft := base
	draft.Connection.Database = "mine"
	draft.Credentials.Password = "mine-secret"
	_, err = s.Save(Update{
		ExpectedRevision: loaded.Revision,
		Profile:          "local",
		BaseFingerprint:  fp,
		Base:             &base,
		Draft:            &draft,
		Mutate: func(c *config.Config) error {
			p, _ := c.ProfileByName("local")
			*p = draft
			return nil
		},
	})
	var conflict *Conflict
	if !errors.As(err, &conflict) {
		t.Fatalf("got %v, want conflict", err)
	}
	if conflict.Fields["connection.database"].Theirs != "theirs" {
		t.Fatalf("database diff: %+v", conflict.Fields["connection.database"])
	}
	if conflict.Fields["credentials.password"].Theirs != "[redacted]" {
		t.Fatalf("password was not redacted: %+v", conflict.Fields["credentials.password"])
	}
	if conflict.Current.Credentials.Password != "[redacted]" {
		t.Fatalf("conflict current leaked a secret: %+v", conflict.Current)
	}
}

func TestMergeProfiles(t *testing.T) {
	base := profile("local")
	mine := base
	mine.Connection.User = "mine"
	mine.MaxRows = 20
	theirs := base
	theirs.Connection.User = "theirs"
	theirs.Connection.Host = "10.0.0.1"

	merged, unresolved, err := MergeProfiles(&base, &mine, &theirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if merged != nil || len(unresolved) != 1 || unresolved[0] != "connection.user" {
		t.Fatalf("unresolved=%v merged=%+v", unresolved, merged)
	}
	merged, unresolved, err = MergeProfiles(&base, &mine, &theirs, map[string]bool{"connection.user": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(unresolved) != 0 || merged == nil {
		t.Fatalf("unresolved=%v", unresolved)
	}
	if merged.Connection.User != "mine" || merged.Connection.Host != "10.0.0.1" || merged.MaxRows != 20 {
		t.Fatalf("merged profile: %+v", merged)
	}
}

func TestRekeyRetiresOldKeyWithoutDeletingIt(t *testing.T) {
	s, keys := testStore(t)
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	enc, err := s.EnableEncryption()
	if err != nil {
		t.Fatal(err)
	}
	oldKeyID := enc.KeyID
	oldRaw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	rekeyed, err := s.Rekey()
	if err != nil {
		t.Fatal(err)
	}
	if rekeyed.KeyID == "" || rekeyed.KeyID == oldKeyID {
		t.Fatalf("old=%q new=%q", oldKeyID, rekeyed.KeyID)
	}
	if _, ok := keys.Keys[oldKeyID]; !ok {
		t.Fatal("old key was deleted; ciphertext backups would be unreadable")
	}
	backupPath := filepath.Join(t.TempDir(), "connections.json")
	if err := os.WriteFile(backupPath, oldRaw, 0600); err != nil {
		t.Fatal(err)
	}
	backup := New(backupPath, keys)
	if _, err := backup.Load(); err != nil {
		t.Fatalf("old backup is no longer readable: %v", err)
	}
}

func TestLooseModeIsRepaired(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.Path(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("mode was not repaired: %o", fi.Mode().Perm())
	}
}

func TestPlaintextRekeyRefuses(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rekey(); err == nil {
		t.Fatal("expected rekey to refuse a plaintext store")
	}
}
