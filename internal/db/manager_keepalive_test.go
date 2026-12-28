package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
)

type keepaliveDB struct {
	closed   atomic.Int32
	password string
	mu       sync.Mutex
	pings    int
	pingErr  error
}

func (d *keepaliveDB) Query(context.Context, string, ...any) (registry.Rows, error) {
	return nil, errors.New("not implemented")
}
func (d *keepaliveDB) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (d *keepaliveDB) Ping(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pings++
	return d.pingErr
}
func (d *keepaliveDB) Close() { d.closed.Add(1) }

func (d *keepaliveDB) pingCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pings
}

func (d *keepaliveDB) setPingErr(err error) {
	d.mu.Lock()
	d.pingErr = err
	d.mu.Unlock()
}

var (
	keepaliveOnce    sync.Once
	keepaliveMu      sync.Mutex
	keepaliveCreated []*keepaliveDB
)

func registerKeepaliveEngine() {
	keepaliveOnce.Do(func() {
		registry.RegisterEngine(&registry.EnginePlugin{
			Name:        "keepalivetest",
			DefaultPort: 5432,
			Dialect:     fakeDialect{},
			Connect: func(_ context.Context, params registry.ConnectParams) (registry.Database, error) {
				db := &keepaliveDB{password: params.Password}
				keepaliveMu.Lock()
				keepaliveCreated = append(keepaliveCreated, db)
				keepaliveMu.Unlock()
				return db, nil
			},
		})
		registry.RegisterCredential(&registry.CredentialPlugin{
			Name:     "keepalivetest",
			Validate: func(registry.CredentialProfile) error { return nil },
			Resolve: func(context.Context, registry.CredentialProfile, registry.SecretFetch) (registry.ResolvedCredential, error) {
				return registry.ResolvedCredential{Password: "secret"}, nil
			},
		})
		registry.RegisterAuth(&registry.AuthPlugin{
			Name: "keepalivetest",
			Authenticate: func(_ context.Context, spec registry.AuthSpec, _ registry.SecretFetch) (registry.AuthMaterial, error) {
				password := registry.StringOption(spec.Options, "password")
				if password == "" {
					password = "secret"
				}
				return registry.AuthMaterial{User: "u", Password: password}, nil
			},
		})
	})
}

func resetKeepaliveDBs() {
	keepaliveMu.Lock()
	keepaliveCreated = nil
	keepaliveMu.Unlock()
}

func keepaliveDBs() []*keepaliveDB {
	keepaliveMu.Lock()
	defer keepaliveMu.Unlock()
	return append([]*keepaliveDB(nil), keepaliveCreated...)
}

func keepaliveConfig() *config.Config {
	return &config.Config{Profiles: []config.Profile{{
		Name: "fake",
		Connection: config.Connection{
			Engine: "keepalivetest", Host: "127.0.0.1", Port: 5432, Database: "one", User: "u", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "keepalivetest"},
		MaxRows:     10,
	}}}
}

func testKeepaliveOptions() keepaliveOptions {
	return keepaliveOptions{
		interval:     20 * time.Millisecond,
		pingTimeout:  100 * time.Millisecond,
		reconnectMin: 10 * time.Millisecond,
		reconnectMax: 40 * time.Millisecond,
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestKeepalivePingsActiveSession(t *testing.T) {
	registerKeepaliveEngine()
	resetKeepaliveDBs()
	m := newManagerWithOptions(context.Background(), keepaliveConfig(), nil, nil, testKeepaliveOptions())
	defer m.Close()

	sess, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	db := sess.DB.(*keepaliveDB)
	release()

	waitForCondition(t, 2*time.Second, "keepalive pings", func() bool {
		return db.pingCount() >= 2
	})
	if db.closed.Load() != 0 {
		t.Fatalf("healthy session was closed %d times", db.closed.Load())
	}
	again, releaseAgain, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseAgain()
	if again.DB != db {
		t.Fatal("keepalive replaced a healthy session")
	}
}

func TestKeepaliveAutoReconnectsAfterPingFailure(t *testing.T) {
	registerKeepaliveEngine()
	resetKeepaliveDBs()
	m := newManagerWithOptions(context.Background(), keepaliveConfig(), nil, nil, testKeepaliveOptions())
	defer m.Close()

	sess, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	first := sess.DB.(*keepaliveDB)
	release()

	waitForCondition(t, 2*time.Second, "first keepalive ping", func() bool {
		return first.pingCount() >= 1
	})
	first.setPingErr(errors.New("connection reset by peer"))

	waitForCondition(t, 3*time.Second, "automatic reconnect", func() bool {
		return len(keepaliveDBs()) >= 2
	})
	created := keepaliveDBs()
	second := created[1]
	waitForCondition(t, 3*time.Second, "stale session close", func() bool {
		return first.closed.Load() == 1
	})

	waitForCondition(t, 2*time.Second, "replacement session ping", func() bool {
		return second.pingCount() >= 1
	})

	again, releaseAgain, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseAgain()
	if again.DB != second {
		t.Fatal("reconnected session was not used after ping failure")
	}
}

func TestKeepaliveAutoReconnectsAfterTunnelExit(t *testing.T) {
	registerFake()
	run := &watchRunner{}
	opts := keepaliveOptions{
		interval:     time.Hour,
		pingTimeout:  time.Second,
		reconnectMin: 10 * time.Millisecond,
		reconnectMax: 40 * time.Millisecond,
	}
	m := newManagerWithOptions(context.Background(), ssmFakeConfig("one"), nil, run, opts)
	defer m.Close()

	first, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	release()
	firstDB := first.DB.(*fakeDB)

	run.closeLatestTunnel()
	waitForCondition(t, 3*time.Second, "background tunnel reconnect", func() bool {
		calls, _ := run.snapshot()
		return calls >= 2
	})

	second, releaseSecond, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseSecond()
	if second == first {
		t.Fatal("stale session was reused after tunnel exit")
	}
	if firstDB.closed.Load() != 1 {
		t.Fatalf("stale session close count = %d, want 1", firstDB.closed.Load())
	}
}

func TestReloadCredentialUpdateRefreshesSession(t *testing.T) {
	registerKeepaliveEngine()
	resetKeepaliveDBs()
	opts := keepaliveOptions{
		interval:     time.Hour,
		pingTimeout:  time.Second,
		reconnectMin: 10 * time.Millisecond,
		reconnectMax: 40 * time.Millisecond,
	}
	cfg := keepaliveConfig()
	cfg.Profiles[0].Credentials.Password = "old-password"
	m := newManagerWithOptions(context.Background(), cfg, nil, nil, opts)
	defer m.Close()

	first, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	firstDB := first.DB.(*keepaliveDB)
	release()
	if firstDB.password != "old-password" {
		t.Fatalf("initial password = %q", firstDB.password)
	}

	updated := keepaliveConfig()
	updated.Profiles[0].Credentials.Password = "new-password"
	if _, err := m.Reload(updated); err != nil {
		t.Fatal(err)
	}
	if firstDB.closed.Load() != 1 {
		t.Fatalf("old session close count = %d, want 1", firstDB.closed.Load())
	}

	// Reload must refresh the session immediately without waiting for another
	// query or the keepalive ticker.
	waitForCondition(t, 2*time.Second, "refreshed session", func() bool {
		return len(keepaliveDBs()) >= 2
	})
	created := keepaliveDBs()
	second := created[1]
	if second.password != "new-password" {
		t.Fatalf("refreshed password = %q, want new-password", second.password)
	}
	sess, releaseAgain, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseAgain()
	if sess.DB != second {
		t.Fatal("credential update did not replace the active session")
	}
}

func TestAWSProfileUpdateRefreshesTiedSessions(t *testing.T) {
	registerFake()
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials")
	cfgPath := filepath.Join(dir, "config")
	t.Setenv("HOME", dir)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credPath)
	t.Setenv("AWS_CONFIG_FILE", cfgPath)
	writeAWSFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeAWSFile(credPath, "[aws-profile]\naws_access_key_id = OLD\naws_secret_access_key = old\n")
	writeAWSFile(cfgPath, "[profile aws-profile]\nregion = us-east-1\n")

	run := &watchRunner{}
	opts := keepaliveOptions{
		interval:           time.Hour,
		pingTimeout:        time.Second,
		reconnectMin:       10 * time.Millisecond,
		reconnectMax:       40 * time.Millisecond,
		attemptTimeout:     time.Second,
		awsProfileInterval: 20 * time.Millisecond,
	}
	m := newManagerWithOptions(context.Background(), ssmFakeConfig("one"), nil, run, opts)
	defer m.Close()

	first, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if calls, _ := run.snapshot(); calls != 1 {
		t.Fatalf("initial tunnel starts = %d, want 1", calls)
	}

	writeAWSFile(credPath, "[aws-profile]\naws_access_key_id = NEW\naws_secret_access_key = new\n")
	waitForCondition(t, 3*time.Second, "AWS profile session refresh", func() bool {
		calls, _ := run.snapshot()
		return calls >= 2
	})
	second, releaseSecond, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseSecond()
	if second == first {
		t.Fatal("AWS profile update did not refresh the tied session")
	}
}

func TestKeepaliveConnectsIdleProfile(t *testing.T) {
	registerKeepaliveEngine()
	resetKeepaliveDBs()
	m := newManagerWithOptions(context.Background(), keepaliveConfig(), nil, nil, testKeepaliveOptions())
	defer m.Close()

	waitForCondition(t, 2*time.Second, "idle profile connection", func() bool {
		return len(keepaliveDBs()) >= 1
	})
	created := keepaliveDBs()
	first := created[0]

	sess, release, err := m.Acquire(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if sess.DB != first {
		t.Fatal("keepalive connected a session that was not reused")
	}
}
