package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"
)

func TestEncryptedStoreLocksWithoutKeyAndRecovers(t *testing.T) {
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
	if !enc.Encrypted || enc.KeyID == "" {
		t.Fatalf("not encrypted: %+v", enc)
	}
	if _, err := keys.Get(enc.KeyID); err != nil {
		t.Fatalf("key missing from provider: %v", err)
	}

	// Reopening without the key reports locked. A write attempt must not
	// destroy or overwrite the encrypted store.
	locked := New(s.Path(), &MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := locked.Load(); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked load error = %v, want ErrLocked", err)
	}
	if _, err := locked.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("new"))
		return nil
	}}); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked save error = %v, want ErrLocked", err)
	}

	// Restoring key access makes the same file readable again with the
	// original profile and no partial writes from the failed save.
	restored := New(s.Path(), keys)
	snap, err := restored.Load()
	if err != nil {
		t.Fatalf("restored load: %v", err)
	}
	if !snap.Encrypted || len(snap.Config.Profiles) != 1 || snap.Config.Profiles[0].Name != "local" {
		t.Fatalf("restored store: %+v", snap)
	}
}

func TestConcurrentSavesUseCompareAndSwap(t *testing.T) {
	s, _ := testStore(t)
	base, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		name string
		snap *Snapshot
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"one", "two"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			snap, err := s.Save(Update{
				ExpectedRevision: base.Revision,
				Mutate: func(c *config.Config) error {
					c.Profiles = append(c.Profiles, profile(name))
					return nil
				},
			})
			results <- result{name: name, snap: snap, err: err}
		}(name)
	}
	wg.Wait()
	close(results)

	var winner string
	successes, conflicts := 0, 0
	for res := range results {
		switch {
		case res.err == nil:
			successes++
			winner = res.name
		case errors.Is(res.err, ErrConflict):
			conflicts++
		default:
			t.Fatalf("save %s: unexpected error %v", res.name, res.err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	final, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Config.Profiles) != 2 {
		t.Fatalf("final profiles: %+v", final.Config.Profiles)
	}
	if final.Config.Profiles[0].Name != "local" || final.Config.Profiles[1].Name != winner {
		t.Fatalf("final profiles: %+v (winner %q)", final.Config.Profiles, winner)
	}
	// Profile IDs are unique and stable in the final store.
	if final.Config.Profiles[0].ID == "" || final.Config.Profiles[1].ID == "" ||
		final.Config.Profiles[0].ID == final.Config.Profiles[1].ID {
		t.Fatalf("profile ids: %+v", final.Config.Profiles)
	}
}

func TestStoreRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on windows")
	}
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(realDir, "connections.db")
	s := New(realPath, &MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := s.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("local"))
		return nil
	}}); err != nil {
		t.Fatal(err)
	}

	// A symlinked store file is refused for both reads and writes.
	linkPath := filepath.Join(base, "link.db")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	linked := New(linkPath, &MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := linked.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("symlink load error = %v, want ErrCorrupt", err)
	}
	if _, err := linked.Save(Update{Mutate: func(c *config.Config) error { return nil }}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("symlink save error = %v, want ErrCorrupt", err)
	}

	// A symlinked store directory is also refused and no file is created
	// through the symlink.
	dirLink := filepath.Join(base, "dir-link")
	if err := os.Symlink(realDir, dirLink); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	throughDir := New(filepath.Join(dirLink, "new.db"), &MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := throughDir.Save(Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, profile("new"))
		return nil
	}}); err == nil || !strings.Contains(err.Error(), "symlinked store directory") {
		t.Fatalf("symlink dir save error = %v, want symlinked directory refusal", err)
	}
	if _, err := os.Stat(filepath.Join(realDir, "new.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("store was created through symlinked directory: %v", err)
	}
}
