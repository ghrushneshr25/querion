package mysql

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestBuildTLSConfigModes(t *testing.T) {
	cfg, err := buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "disable"})
	if err != nil || cfg != nil {
		t.Fatalf("disable TLS = %+v, %v; want nil", cfg, err)
	}
	cfg, err = buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "verify-full"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.ServerName != "my.example" || cfg.InsecureSkipVerify {
		t.Fatalf("verify-full config = %+v", cfg)
	}
	cfg, err = buildTLSConfig(registry.ConnectParams{Host: "127.0.0.1", TLSServerName: "my.example", SSLMode: "verify-ca"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || !cfg.InsecureSkipVerify || cfg.VerifyConnection == nil {
		t.Fatalf("verify-ca config = %+v", cfg)
	}
	cfg, err = buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "require"})
	if err != nil || cfg == nil || !cfg.InsecureSkipVerify {
		t.Fatalf("require config = %+v, %v", cfg, err)
	}
	if _, err := buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "bogus"}); err == nil {
		t.Fatal("expected unsupported sslmode error")
	}
	if _, err := buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "verify-full", SSLRootCertPEM: []byte("not a cert")}); err == nil {
		t.Fatal("expected invalid CA bundle error")
	}
	rootPEM, err := certs.Resolve(certs.AWSRDS)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "verify-full", SSLRootCertPEM: rootPEM})
	if err != nil || cfg == nil || cfg.RootCAs == nil {
		t.Fatalf("verify-full with CA = %+v, %v", cfg, err)
	}
	if _, err := buildTLSConfig(registry.ConnectParams{Host: "my.example", SSLMode: "require", SSLCert: "cert.pem"}); err == nil {
		t.Fatal("expected client cert/key pair error")
	}
}

type fakeRows struct {
	rows [][]any
	idx  int
}

func (r *fakeRows) Next() bool              { r.idx++; return r.idx <= len(r.rows) }
func (r *fakeRows) ColumnNames() []string   { return nil }
func (r *fakeRows) ScanRow() ([]any, error) { return r.rows[r.idx-1], nil }
func (r *fakeRows) Close()                  {}
func (r *fakeRows) Err() error              { return nil }

type fakeDatabase struct {
	query string
	args  []any
	rows  [][]any
}

func (f *fakeDatabase) Query(_ context.Context, query string, args ...any) (registry.Rows, error) {
	f.query = strings.Join(strings.Fields(query), " ")
	f.args = append([]any(nil), args...)
	return &fakeRows{rows: f.rows}, nil
}
func (f *fakeDatabase) Exec(context.Context, string, ...any) (int64, error) { return 0, nil }
func (f *fakeDatabase) Ping(context.Context) error                          { return nil }
func (f *fakeDatabase) Close()                                              {}

func TestMySQLDialect(t *testing.T) {
	d := dialect{}
	if d.DefaultSchema() != "mysql" {
		t.Fatalf("default schema = %q", d.DefaultSchema())
	}
	db := &fakeDatabase{rows: [][]any{{"app"}, {"analytics"}}}
	schemas, err := d.ListSchemas(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(schemas) != 2 || schemas[0] != "app" || !strings.Contains(db.query, "information_schema.schemata") {
		t.Fatalf("schemas = %v query=%q", schemas, db.query)
	}

	db = &fakeDatabase{rows: [][]any{{"orders"}, {"users"}}}
	tables, err := d.ListTables(context.Background(), db, "analytics")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 || tables[0] != "orders" || !strings.Contains(db.query, "information_schema.tables") {
		t.Fatalf("tables = %v query=%q", tables, db.query)
	}
	if len(db.args) != 1 || db.args[0] != "analytics" {
		t.Fatalf("list tables args = %v", db.args)
	}

	db = &fakeDatabase{rows: [][]any{
		{"id", "bigint", "NO", "PRI"},
		{"name", "varchar(255)", "YES", ""},
	}}
	cols, err := d.DescribeTable(context.Background(), db, "analytics", "events")
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 {
		t.Fatalf("columns = %+v", cols)
	}
	if cols[0].Name != "id" || cols[0].DataType != "bigint" || cols[0].IsNullable || !cols[0].IsPrimary {
		t.Fatalf("column[0] = %+v", cols[0])
	}
	if cols[1].Name != "name" || !cols[1].IsNullable || cols[1].IsPrimary {
		t.Fatalf("column[1] = %+v", cols[1])
	}
	if len(db.args) != 2 || db.args[0] != "analytics" || db.args[1] != "events" {
		t.Fatalf("describe args = %v", db.args)
	}
}

func TestConnectUnreachableReturnsError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := connect(ctx, registry.ConnectParams{
		Host: "127.0.0.1", Port: 1, Database: "app", User: "root", Password: "secret", SSLMode: "disable",
	})
	if err == nil {
		t.Fatal("expected connection error for unreachable MySQL")
	}
}

func TestMySQLReadWritePolicyWiring(t *testing.T) {
	d := dialect{}
	if err := d.CheckReadAllowed("my", false, "SELECT 1"); err != nil {
		t.Fatalf("read allowed: %v", err)
	}
	if err := d.CheckReadAllowed("my", false, "INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("read tool allowed insert")
	}
	if err := d.CheckWriteAllowed("my", false, "INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("read-only profile allowed insert")
	}
	if err := d.CheckWriteAllowed("my", true, "INSERT INTO events VALUES (1)"); err != nil {
		t.Fatalf("write allowed: %v", err)
	}
	if err := d.CheckWriteAllowed("my", true, "DROP TABLE events"); err == nil {
		t.Fatal("DDL must stay blocked")
	}
}
