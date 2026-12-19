package db

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
)

var registerFakeOnce sync.Once

type fakeDB struct {
	closed atomic.Int32
	ping   error
}

func (f *fakeDB) Query(context.Context, string, ...any) (registry.Rows, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeDB) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (f *fakeDB) Ping(context.Context) error                          { return f.ping }
func (f *fakeDB) Close()                                              { f.closed.Add(1) }

type fakeDialect struct{}

func (fakeDialect) ListSchemas(context.Context, registry.Database) ([]string, error) {
	return nil, nil
}
func (fakeDialect) ListTables(context.Context, registry.Database, string) ([]string, error) {
	return nil, nil
}
func (fakeDialect) DescribeTable(context.Context, registry.Database, string, string) ([]registry.ColumnDesc, error) {
	return nil, nil
}
func (fakeDialect) DefaultSchema() string                        { return "public" }
func (fakeDialect) CheckReadAllowed(string, bool, string) error  { return nil }
func (fakeDialect) CheckWriteAllowed(string, bool, string) error { return nil }

var fakeOpened atomic.Int32

func registerFake() {
	registerFakeOnce.Do(func() {
		registry.RegisterEngine(&registry.EnginePlugin{
			Name:        "faketest",
			DefaultPort: 5432,
			Dialect:     fakeDialect{},
			Connect: func(context.Context, registry.ConnectParams) (registry.Database, error) {
				fakeOpened.Add(1)
				return &fakeDB{}, nil
			},
		})
		registry.RegisterCredential(&registry.CredentialPlugin{
			Name:     "faketest",
			Validate: func(registry.CredentialProfile) error { return nil },
			Resolve: func(context.Context, registry.CredentialProfile, registry.SecretFetch) (registry.ResolvedCredential, error) {
				return registry.ResolvedCredential{Password: "secret"}, nil
			},
		})
		registry.RegisterAuth(&registry.AuthPlugin{
			Name: "faketest",
			Authenticate: func(context.Context, registry.AuthSpec, registry.SecretFetch) (registry.AuthMaterial, error) {
				return registry.AuthMaterial{User: "u", Password: "secret"}, nil
			},
		})
	})
}

func fakeConfig(dbname string) *config.Config {
	return &config.Config{Profiles: []config.Profile{{
		Name: "fake",
		Connection: config.Connection{
			Engine: "faketest", Host: "127.0.0.1", Port: 5432, Database: dbname, User: "u", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "faketest"},
		MaxRows:     10,
	}}}
}

func TestManagerReusesAndRetiresRuntimes(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	ctx := context.Background()

	sess1, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	db1 := sess1.DB.(*fakeDB)
	release()

	sess2, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	if sess2.DB != db1 {
		t.Fatal("expected the same runtime session for an unchanged profile")
	}
	release()

	gen, err := m.Reload(fakeConfig("one"))
	if err != nil {
		t.Fatal(err)
	}
	if gen != 2 {
		t.Fatalf("generation %d", gen)
	}
	if db1.closed.Load() != 0 {
		t.Fatal("unchanged runtime was closed during reload")
	}

	gen, err = m.Reload(fakeConfig("two"))
	if err != nil {
		t.Fatal(err)
	}
	if gen != 3 {
		t.Fatalf("generation %d", gen)
	}
	if db1.closed.Load() != 1 {
		t.Fatalf("changed runtime close count = %d", db1.closed.Load())
	}
	sess3, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	if sess3.DB == db1 {
		t.Fatal("expected a new session after the profile changed")
	}
	release()
}

func TestManagerKeysRuntimesByProfileID(t *testing.T) {
	registerFake()
	withID := func(name, id, database string) *config.Config {
		cfg := fakeConfig(database)
		cfg.Profiles[0].Name = name
		cfg.Profiles[0].ID = id
		return cfg
	}
	ctx := context.Background()

	t.Run("new identity replaces runtime", func(t *testing.T) {
		m := NewManagerFromConfig(withID("fake", "c1", "one"), nil, nil)
		defer m.Close()
		sess1, release, err := m.Acquire(ctx, "fake")
		if err != nil {
			t.Fatal(err)
		}
		db1 := sess1.DB.(*fakeDB)
		release()

		if _, err := m.Reload(withID("fake", "c2", "one")); err != nil {
			t.Fatal(err)
		}
		sess2, release, err := m.Acquire(ctx, "fake")
		if err != nil {
			t.Fatal(err)
		}
		if sess2.DB == db1 {
			t.Fatal("expected a new runtime after the id changed")
		}
		if db1.closed.Load() != 1 {
			t.Fatalf("old runtime close count = %d", db1.closed.Load())
		}
		release()
	})

	t.Run("rename recreates runtime", func(t *testing.T) {
		m := NewManagerFromConfig(withID("fake", "c1", "one"), nil, nil)
		defer m.Close()
		sess1, release, err := m.Acquire(ctx, "fake")
		if err != nil {
			t.Fatal(err)
		}
		db1 := sess1.DB.(*fakeDB)
		release()

		if _, err := m.Reload(withID("renamed", "c1", "one")); err != nil {
			t.Fatal(err)
		}
		sess2, release, err := m.Acquire(ctx, "renamed")
		if err != nil {
			t.Fatal(err)
		}
		if sess2.DB == db1 {
			t.Fatal("expected a new runtime after a rename")
		}
		if db1.closed.Load() != 1 {
			t.Fatalf("old runtime close count = %d", db1.closed.Load())
		}
		release()
	})
}

func TestSameProfileIgnoresID(t *testing.T) {
	a := fakeConfig("one").Profiles[0]
	a.ID = "one"
	b := a
	b.ID = "two"
	if !sameProfile(a, b) {
		t.Fatal("profile identity must ignore id")
	}
}

func TestReloadWaitsForInFlightReadLock(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	ctx := context.Background()

	sess, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.Reload(fakeConfig("two"))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("reload completed while a call held the read lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not finish after release")
	}
	if sess.DB.(*fakeDB).closed.Load() != 1 {
		t.Fatal("changed session was not closed after drain")
	}
}

func TestUnknownProfileListsNames(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	_, _, err := m.Acquire(context.Background(), "missing")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "fake") {
		t.Fatalf("error does not list available profiles: %v", err)
	}
}

func TestTestProfileDoesNotTouchManager(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	p := fakeConfig("draft").Profiles[0]
	if err := TestProfile(context.Background(), p, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m.Generation() != 1 {
		t.Fatalf("generation changed: %d", m.Generation())
	}
}

func TestAcquireResolvesSingleProfileOmission(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	sess, release, err := m.Acquire(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if sess.ProfileName != "fake" {
		t.Fatalf("profile name = %q, want fake", sess.ProfileName)
	}
}

func TestAcquireHonorsContextWhileConnecting(t *testing.T) {
	registerFake()
	registerSlowEngine()
	cfg := fakeConfig("one")
	cfg.Profiles[0].Connection.Engine = "slowtest"
	m := NewManagerFromConfig(cfg, nil, nil)
	defer m.Close()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, release, err := m.Acquire(ctx, "fake")
		if release != nil {
			release()
		}
		errCh <- err
	}()
	select {
	case <-slowConnectStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("connect did not start")
	}
	cancel()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Acquire returned nil error after context cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Acquire did not return after context cancellation")
	}
	done := make(chan struct{})
	go func() { _ = m.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked after Acquire cancellation")
	}
}

func TestUnknownProfileFilterHidesNames(t *testing.T) {
	registerFake()
	m := NewManagerFromConfig(fakeConfig("one"), nil, nil)
	defer m.Close()
	ctx := WithUnknownProfileFilter(context.Background(), func([]string) []string { return nil })
	_, _, err := m.Acquire(ctx, "missing")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "fake") {
		t.Fatalf("filtered error leaked profile name: %v", err)
	}
}

var slowConnectStarted = make(chan struct{}, 1)

func registerSlowEngine() {
	registerFake()
	registry.RegisterEngine(&registry.EnginePlugin{
		Name:        "slowtest",
		DefaultPort: 5432,
		Dialect:     fakeDialect{},
		Connect: func(ctx context.Context, _ registry.ConnectParams) (registry.Database, error) {
			select {
			case slowConnectStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
}
