package mysql

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/database/mysql/policy"
)

func init() {
	registry.RegisterEngine(&registry.EnginePlugin{
		Name:        "mysql",
		DefaultPort: 3306,
		Connect:     connect,
		Dialect:     dialect{},
	})
}

func connect(ctx context.Context, c registry.ConnectParams) (registry.Database, error) {
	port := c.Port
	if port == 0 {
		port = 3306
	}
	host := c.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := buildTLSConfig(c)
	if err != nil {
		return nil, fmt.Errorf("mysql TLS configuration: %w", err)
	}
	cfg := mysqldriver.NewConfig()
	cfg.User = c.User
	cfg.Passwd = c.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(host, strconv.Itoa(port))
	cfg.DBName = c.Database
	cfg.TLS = tlsCfg
	cfg.Timeout = 10 * time.Second
	cfg.MultiStatements = false
	cfg.InterpolateParams = false
	connector, err := mysqldriver.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(10)
	pool.SetMaxIdleConns(2)
	pool.SetConnMaxLifetime(30 * time.Minute)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return &db{pool: pool}, nil
}

func buildTLSConfig(c registry.ConnectParams) (*tls.Config, error) {
	mode := strings.ToLower(strings.TrimSpace(c.SSLMode))
	if mode == "" {
		mode = "verify-full"
	}
	if mode == "disable" {
		return nil, nil
	}
	if mode != "verify-full" && mode != "verify-ca" && mode != "require" && mode != "allow" && mode != "prefer" {
		return nil, fmt.Errorf("unsupported sslmode %q", c.SSLMode)
	}

	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.TLSServerName != "" {
		cfg.ServerName = c.TLSServerName
	} else if mode == "verify-full" {
		cfg.ServerName = c.Host
	}
	var roots *x509.CertPool
	if len(c.SSLRootCertPEM) > 0 {
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(c.SSLRootCertPEM) {
			return nil, fmt.Errorf("CA bundle does not contain a valid PEM certificate")
		}
	}
	if c.SSLCert != "" || c.SSLKey != "" {
		if c.SSLCert == "" || c.SSLKey == "" {
			return nil, fmt.Errorf("both client certificate and key are required for mutual TLS")
		}
		cert, err := tls.LoadX509KeyPair(c.SSLCert, c.SSLKey)
		if err != nil {
			return nil, fmt.Errorf("load client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}

	switch mode {
	case "verify-full":
		if roots != nil {
			cfg.RootCAs = roots
		}
	case "verify-ca":
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("server presented no certificate")
			}
			opts := x509.VerifyOptions{Roots: roots, Intermediates: x509.NewCertPool()}
			for _, cert := range cs.PeerCertificates[1:] {
				opts.Intermediates.AddCert(cert)
			}
			_, err := cs.PeerCertificates[0].Verify(opts)
			return err
		}
	case "require", "allow", "prefer":
		cfg.InsecureSkipVerify = true
	}
	return cfg, nil
}

type db struct {
	pool *sql.DB
}

func (d *db) Query(ctx context.Context, query string, args ...any) (registry.Rows, error) {
	rows, err := d.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return &rowsAdapter{rows: rows}, nil
}

func (d *db) Exec(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := d.pool.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	if res == nil {
		return 0, nil
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return affected, nil
}

func (d *db) Ping(ctx context.Context) error { return d.pool.PingContext(ctx) }
func (d *db) Close()                         { _ = d.pool.Close() }

type rowsAdapter struct {
	rows       *sql.Rows
	cols       []string
	colsLoaded bool
}

func (r *rowsAdapter) Next() bool { return r.rows.Next() }

func (r *rowsAdapter) ColumnNames() []string {
	if !r.colsLoaded {
		if cols, err := r.rows.Columns(); err == nil {
			r.cols = cols
		}
		r.colsLoaded = true
	}
	return r.cols
}

func (r *rowsAdapter) ScanRow() ([]any, error) {
	cols := r.ColumnNames()
	values := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := r.rows.Scan(dest...); err != nil {
		return nil, err
	}
	for i, v := range values {
		if raw, ok := v.([]byte); ok {
			values[i] = string(raw)
		}
	}
	return values, nil
}

func (r *rowsAdapter) Close()     { _ = r.rows.Close() }
func (r *rowsAdapter) Err() error { return r.rows.Err() }

type dialect struct{}

func (dialect) DefaultSchema() string { return "mysql" }

func (dialect) ListSchemas(ctx context.Context, database registry.Database) ([]string, error) {
	return queryStringColumn(ctx, database, `
		SELECT schema_name
		FROM information_schema.schemata
		WHERE schema_name NOT IN ('information_schema', 'performance_schema', 'mysql', 'sys')
		ORDER BY schema_name`)
}

func (dialect) ListTables(ctx context.Context, database registry.Database, schema string) ([]string, error) {
	if strings.TrimSpace(schema) == "" {
		schema = "mysql"
	}
	return queryStringColumn(ctx, database, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = ? AND table_type = 'BASE TABLE'
		ORDER BY table_name`, schema)
}

func (dialect) DescribeTable(ctx context.Context, database registry.Database, schema, table string) ([]registry.ColumnDesc, error) {
	if strings.TrimSpace(schema) == "" {
		schema = "mysql"
	}
	rows, err := database.Query(ctx, `
		SELECT column_name, column_type, is_nullable, column_key
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
		ORDER BY ordinal_position`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []registry.ColumnDesc
	for rows.Next() {
		vals, err := rows.ScanRow()
		if err != nil {
			return nil, err
		}
		if len(vals) < 4 {
			continue
		}
		out = append(out, registry.ColumnDesc{
			Name:       fmt.Sprint(vals[0]),
			DataType:   fmt.Sprint(vals[1]),
			IsNullable: strings.EqualFold(fmt.Sprint(vals[2]), "YES"),
			IsPrimary:  strings.EqualFold(fmt.Sprint(vals[3]), "PRI"),
		})
	}
	return out, rows.Err()
}

func queryStringColumn(ctx context.Context, database registry.Database, query string, args ...any) ([]string, error) {
	rows, err := database.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.ScanRow()
		if err != nil {
			return nil, err
		}
		if len(vals) > 0 {
			out = append(out, fmt.Sprint(vals[0]))
		}
	}
	return out, rows.Err()
}

func (dialect) CheckReadAllowed(profile string, allowWrites bool, sql string) error {
	return policy.CheckReadAllowed(profile, allowWrites, sql)
}

func (dialect) CheckWriteAllowed(profile string, allowWrites bool, sql string) error {
	return policy.CheckWriteAllowed(profile, allowWrites, sql)
}
