package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/integrations/database/postgres/policy"
)

// The e2e tests exercise the real store, daemon, control API, MCP protocol,
// CLI, and web UI with a mocked database engine, secret backend, and tunnel
// runner. Plugin registration is process-global and panics on duplicates, so
// registration happens once behind sync.Once.

const (
	mockEngine     = "e2emock"
	mockCredential = "e2emock"
	mockAuth       = "e2emock"
)

func TestMain(m *testing.M) {
	// Isolate token/key files and HOME state per test binary.
	home, err := os.MkdirTemp("", "querion-e2e-home-")
	if err == nil {
		_ = os.Setenv("HOME", home)
		_ = os.Setenv("QUERION_KEY_DIR", home+"/.querion/keys")
		_ = os.Setenv("QUERION_PLATFORM_KEY_DIR", home+"/.querion/platform-keys")
	}
	code := m.Run()
	if home != "" {
		_ = os.RemoveAll(home)
	}
	os.Exit(code)
}

var (
	mockRegisterOnce sync.Once
	mockCurrentMu    sync.RWMutex
	mockCurrent      *mockEnv
)

type mockResult struct {
	cols []string
	rows [][]any
}

// mockEnv is the shared state configured per test and observed by the mock
// engine, dialect, secret backend, and tunnel runner.
type mockEnv struct {
	mu sync.Mutex

	connectErr  error
	pingErr     error
	queryErr    error
	execErr     error
	schemaErr   error
	tableErr    error
	describeErr error

	rowsAffected int64

	defaultCols []string
	defaultRows [][]any
	queryResult map[string]mockResult
	databases   []string
	schemas     []string
	tables      map[string][]string
	columns     map[string][]registry.ColumnDesc

	connects []registry.ConnectParams
	queries  []string
	execs    []string
	closed   int
}

func newMockEnv() *mockEnv {
	return &mockEnv{
		defaultCols: []string{"id", "name"},
		defaultRows: [][]any{{1, "alice"}, {2, "bob"}, {3, "carol"}},
		queryResult: map[string]mockResult{},
		databases:   []string{"app", "analytics", "reporting"},
		schemas:     []string{"public", "analytics"},
		tables: map[string][]string{
			"public":    {"users", "orders"},
			"analytics": {"events"},
		},
		columns: map[string][]registry.ColumnDesc{
			"public.users": {
				{Name: "id", DataType: "integer", IsNullable: false, IsPrimary: true},
				{Name: "name", DataType: "text", IsNullable: false},
				{Name: "email", DataType: "text", IsNullable: true},
			},
		},
	}
}

func setMockEnv(env *mockEnv) {
	mockCurrentMu.Lock()
	mockCurrent = env
	mockCurrentMu.Unlock()
}

func currentMockEnv() *mockEnv {
	mockCurrentMu.RLock()
	defer mockCurrentMu.RUnlock()
	return mockCurrent
}

func registerMocks() {
	mockRegisterOnce.Do(func() {
		registry.RegisterEngine(&registry.EnginePlugin{
			Name:        mockEngine,
			DefaultPort: 5432,
			Dialect:     mockDialect{},
			Connect: func(_ context.Context, p registry.ConnectParams) (registry.Database, error) {
				return currentMockEnv().open(p)
			},
		})
		registry.RegisterCredential(&registry.CredentialPlugin{
			Name: mockCredential,
			Validate: func(p registry.CredentialProfile) error {
				if p.Password == "" {
					return fmt.Errorf("profile %q: credentials.password is required for %s", p.ProfileName, mockCredential)
				}
				return nil
			},
			Resolve: func(_ context.Context, p registry.CredentialProfile, _ registry.SecretFetch) (registry.ResolvedCredential, error) {
				return registry.ResolvedCredential{User: p.ConnectionUser, Password: p.Password}, nil
			},
		})
		registry.RegisterAuth(&registry.AuthPlugin{
			Name: mockAuth,
			Validate: func(spec registry.AuthSpec) error {
				if registry.StringOption(spec.Options, "password") == "" {
					return errors.New("mock auth: password is required")
				}
				return nil
			},
			Authenticate: func(_ context.Context, spec registry.AuthSpec, _ registry.SecretFetch) (registry.AuthMaterial, error) {
				return registry.AuthMaterial{
					User:     registry.StringOption(spec.Options, "user"),
					Password: registry.StringOption(spec.Options, "password"),
				}, nil
			},
		})
	})
}

type mockDialect struct{}

func (mockDialect) ListSchemas(_ context.Context, _ registry.Database) ([]string, error) {
	env := currentMockEnv()
	env.mu.Lock()
	defer env.mu.Unlock()
	if env.schemaErr != nil {
		return nil, env.schemaErr
	}
	return append([]string(nil), env.schemas...), nil
}

func (mockDialect) ListTables(_ context.Context, _ registry.Database, schema string) ([]string, error) {
	env := currentMockEnv()
	env.mu.Lock()
	defer env.mu.Unlock()
	if env.tableErr != nil {
		return nil, env.tableErr
	}
	return append([]string(nil), env.tables[schema]...), nil
}

func (mockDialect) DescribeTable(_ context.Context, _ registry.Database, schema, table string) ([]registry.ColumnDesc, error) {
	env := currentMockEnv()
	env.mu.Lock()
	defer env.mu.Unlock()
	if env.describeErr != nil {
		return nil, env.describeErr
	}
	return append([]registry.ColumnDesc(nil), env.columns[schema+"."+table]...), nil
}

func (mockDialect) DefaultSchema() string { return "public" }

func (mockDialect) CheckReadAllowed(profile string, allowWrites bool, sql string) error {
	return policy.CheckReadAllowed(profile, allowWrites, sql)
}

func (mockDialect) CheckWriteAllowed(profile string, allowWrites bool, sql string) error {
	return policy.CheckWriteAllowed(profile, allowWrites, sql)
}

func (e *mockEnv) open(p registry.ConnectParams) (registry.Database, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.connects = append(e.connects, p)
	if e.connectErr != nil {
		return nil, e.connectErr
	}
	return &mockDB{env: e, params: p}, nil
}

type mockDB struct {
	env    *mockEnv
	params registry.ConnectParams
}

func (d *mockDB) Query(_ context.Context, sql string, _ ...any) (registry.Rows, error) {
	e := d.env
	e.mu.Lock()
	defer e.mu.Unlock()
	e.queries = append(e.queries, sql)
	if e.queryErr != nil {
		return nil, e.queryErr
	}
	if strings.Contains(strings.ToLower(sql), "from pg_database") {
		rows := make([][]any, 0, len(e.databases))
		for _, name := range e.databases {
			rows = append(rows, []any{name})
		}
		return &mockRows{cols: []string{"datname"}, rows: rows}, nil
	}
	if res, ok := e.queryResult[sql]; ok {
		return &mockRows{cols: append([]string(nil), res.cols...), rows: cloneRows(res.rows)}, nil
	}
	return &mockRows{cols: append([]string(nil), e.defaultCols...), rows: cloneRows(e.defaultRows)}, nil
}

func (d *mockDB) Exec(_ context.Context, sql string, _ ...any) (int64, error) {
	e := d.env
	e.mu.Lock()
	defer e.mu.Unlock()
	e.execs = append(e.execs, sql)
	if e.execErr != nil {
		return 0, e.execErr
	}
	if e.rowsAffected != 0 {
		return e.rowsAffected, nil
	}
	return 1, nil
}

func (d *mockDB) Ping(context.Context) error {
	e := d.env
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pingErr
}

func (d *mockDB) Close() {
	e := d.env
	e.mu.Lock()
	e.closed++
	e.mu.Unlock()
}

func cloneRows(rows [][]any) [][]any {
	out := make([][]any, len(rows))
	for i := range rows {
		out[i] = append([]any(nil), rows[i]...)
	}
	return out
}

type mockRows struct {
	cols []string
	rows [][]any
	idx  int
	cur  []any
	err  error
}

func (r *mockRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.cur = r.rows[r.idx]
	r.idx++
	return true
}

func (r *mockRows) ColumnNames() []string { return r.cols }

func (r *mockRows) ScanRow() ([]any, error) {
	if r.err != nil {
		return nil, r.err
	}
	return append([]any(nil), r.cur...), nil
}

func (r *mockRows) Close() {}

func (r *mockRows) Err() error { return r.err }

// mockSecrets implements secrets.SecretsManagerAPI.
type mockSecrets struct {
	mu      sync.Mutex
	raw     string
	err     error
	calls   []mockSecretCall
	fetched int
}

type mockSecretCall struct {
	profile  string
	region   string
	secretID string
	stage    string
}

func (m *mockSecrets) GetSecretString(_ context.Context, profile, region, secretID, versionStage string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, mockSecretCall{profile: profile, region: region, secretID: secretID, stage: versionStage})
	m.fetched++
	if m.err != nil {
		return "", m.err
	}
	if m.raw != "" {
		return m.raw, nil
	}
	return `{"db_user":"secret-user","db_pass":"secret-pass"}`, nil
}

// mockTunnel implements registry.TunnelRunner.
type mockTunnel struct {
	mu    sync.Mutex
	port  int
	err   error
	calls []registry.TunnelProfile
	stops int
}

func (m *mockTunnel) Start(_ context.Context, p registry.TunnelProfile) (int, func() error, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	params := make(map[string]interface{}, len(p.Parameters))
	for k, v := range p.Parameters {
		params[k] = v
	}
	p.Parameters = params
	m.calls = append(m.calls, p)
	if m.err != nil {
		return 0, nil, m.err
	}
	port := m.port
	if port == 0 {
		port = 15432
	}
	return port, func() error {
		m.mu.Lock()
		m.stops++
		m.mu.Unlock()
		return nil
	}, nil
}

func mockProfile(name string) config.Profile {
	return config.Profile{
		Name: name,
		Connection: config.Connection{
			Engine:   mockEngine,
			Host:     "127.0.0.1",
			Port:     5432,
			Database: "app",
			User:     "appuser",
			SSLMode:  "disable",
		},
		Credentials: config.Credentials{Provider: mockCredential, Password: "app-secret"},
		MaxRows:     100,
	}
}

func secureSSMProfile(name string) config.Profile {
	return config.Profile{
		Name: name,
		Connection: config.Connection{
			Engine:   mockEngine,
			Host:     "db.internal",
			Port:     15432,
			Database: "app",
			User:     "fallback-user",
			SSLMode:  "verify-full",
		},
		Credentials: config.Credentials{
			Provider:      "aws_secrets_manager",
			SecretID:      "arn:aws:secretsmanager:us-east-1:123456789012:secret:querion/test",
			Profile:       "querion-dev",
			Region:        "us-east-1",
			UsernameField: "db_user",
			PasswordField: "db_pass",
			VersionStage:  "AWSCURRENT",
		},
		AWS: &config.AWSConfig{
			Profile: "querion-dev",
			Region:  "us-east-1",
			SSMTunnel: &config.SSMTunnel{
				Target: "i-0123456789abcdef0",
				Parameters: map[string]interface{}{
					"localPortNumber": "15432",
					"host":            "db.internal",
					"portNumber":      "5432",
				},
			},
		},
		MaxRows: 50,
	}
}

// waitFor polls fn until it succeeds, fails the test on timeout.
func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
