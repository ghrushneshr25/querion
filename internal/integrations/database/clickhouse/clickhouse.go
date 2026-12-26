package clickhouse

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

	chdriver "github.com/ClickHouse/clickhouse-go/v2"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/database/clickhouse/policy"
)

func init() {
	registry.RegisterEngine(&registry.EnginePlugin{
		Name:        "clickhouse",
		DefaultPort: 9000,
		Connect:     connect,
		Dialect:     dialect{},
	})
}

func connect(ctx context.Context, c registry.ConnectParams) (registry.Database, error) {
	port := c.Port
	if port == 0 {
		port = 9000
	}
	host := c.Host
	if host == "" {
		host = "127.0.0.1"
	}
	tlsCfg, err := buildTLSConfig(c)
	if err != nil {
		return nil, fmt.Errorf("clickhouse TLS configuration: %w", err)
	}
	opts := &chdriver.Options{
		Protocol:    chdriver.Native,
		Addr:        []string{net.JoinHostPort(host, strconv.Itoa(port))},
		TLS:         tlsCfg,
		DialTimeout: 10 * time.Second,
		Auth: chdriver.Auth{
			Database: c.Database,
			Username: c.User,
			Password: c.Password,
		},
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: 30 * time.Minute,
	}
	pool := chdriver.OpenDB(opts)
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

func (dialect) DefaultSchema() string { return "default" }

func (dialect) ListSchemas(ctx context.Context, database registry.Database) ([]string, error) {
	return queryStringColumn(ctx, database, `
		SELECT name
		FROM system.databases
		WHERE name NOT IN ('system', 'information_schema', 'INFORMATION_SCHEMA')
		ORDER BY name`)
}

func (dialect) ListTables(ctx context.Context, database registry.Database, schema string) ([]string, error) {
	if strings.TrimSpace(schema) == "" {
		schema = "default"
	}
	return queryStringColumn(ctx, database, `
		SELECT name
		FROM system.tables
		WHERE database = ?
		ORDER BY name`, schema)
}

func (dialect) DescribeTable(ctx context.Context, database registry.Database, schema, table string) ([]registry.ColumnDesc, error) {
	if strings.TrimSpace(schema) == "" {
		schema = "default"
	}
	rows, err := database.Query(ctx, `
		SELECT name, type, toString(is_in_primary_key)
		FROM system.columns
		WHERE database = ? AND table = ?
		ORDER BY position`, schema, table)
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
		if len(vals) < 3 {
			continue
		}
		dataType := fmt.Sprint(vals[1])
		out = append(out, registry.ColumnDesc{
			Name:       fmt.Sprint(vals[0]),
			DataType:   dataType,
			IsNullable: strings.Contains(dataType, "Nullable("),
			IsPrimary:  valueBool(vals[2]),
		})
	}
	return out, rows.Err()
}

func valueBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case uint64:
		return t != 0
	case uint8:
		return t != 0
	case []byte:
		return string(t) == "1" || strings.EqualFold(string(t), "true")
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	default:
		return false
	}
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
