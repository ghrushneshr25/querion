package postgres

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/url"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/database/postgres/policy"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func init() {
	registry.RegisterEngine(&registry.EnginePlugin{
		Name:        "postgres",
		DefaultPort: 5432,
		Connect:     connect,
		Dialect:     dialect{},
	})
}

func connect(ctx context.Context, c registry.ConnectParams) (registry.Database, error) {
	sslMode := effectiveSSLMode(c.SSLMode, len(c.SSLRootCertPEM) > 0)
	q := url.Values{}
	q.Set("sslmode", sslMode)
	if c.SSLRootCert != "" && len(c.SSLRootCertPEM) == 0 {
		q.Set("sslrootcert", c.SSLRootCert)
	}
	if c.SSLCert != "" {
		q.Set("sslcert", c.SSLCert)
	}
	if c.SSLKey != "" {
		q.Set("sslkey", c.SSLKey)
	}
	connStr := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?%s",
		url.QueryEscape(c.User),
		url.QueryEscape(c.Password),
		c.Host,
		c.Port,
		url.PathEscape(c.Database),
		q.Encode(),
	)
	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, fmt.Errorf("parse connection: %w", err)
	}
	if len(c.SSLRootCertPEM) > 0 {
		if cfg.ConnConfig.TLSConfig == nil {
			return nil, fmt.Errorf("CA bundle was provided but TLS is disabled")
		}
		roots, err := rootCertPool(c.SSLRootCertPEM)
		if err != nil {
			return nil, err
		}
		cfg.ConnConfig.TLSConfig.RootCAs = roots
		cfg.ConnConfig.TLSConfig.ClientCAs = roots
	}
	if c.TLSServerName != "" {
		if cfg.ConnConfig.TLSConfig == nil {
			return nil, fmt.Errorf("TLS server name was requested but TLS is not configured")
		}
		cfg.ConnConfig.TLSConfig.ServerName = c.TLSServerName
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &db{pool: pool}, nil
}

func sslModeOrDefault(mode string) string {
	if mode == "" {
		return "verify-full"
	}
	return mode
}

// effectiveSSLMode applies libpq's rule that a root certificate turns
// sslmode=require into CA verification. Hostname verification is still only
// enabled by verify-full.
func effectiveSSLMode(mode string, hasRootPEM bool) string {
	mode = sslModeOrDefault(mode)
	if hasRootPEM && mode == "require" {
		return "verify-ca"
	}
	return mode
}

func rootCertPool(pem []byte) (*x509.CertPool, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("CA bundle does not contain a valid PEM certificate")
	}
	return roots, nil
}

type db struct {
	pool *pgxpool.Pool
}

func (d *db) Query(ctx context.Context, sql string, args ...any) (registry.Rows, error) {
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return &rowsAdapter{rows: rows}, nil
}

func (d *db) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := d.pool.Exec(ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (d *db) Ping(ctx context.Context) error { return d.pool.Ping(ctx) }
func (d *db) Close()                         { d.pool.Close() }

type rowsAdapter struct {
	rows       pgx.Rows
	cols       []string
	colsLoaded bool
}

func (r *rowsAdapter) Next() bool { return r.rows.Next() }

func (r *rowsAdapter) ColumnNames() []string {
	if !r.colsLoaded {
		fds := r.rows.FieldDescriptions()
		r.cols = make([]string, len(fds))
		for i, fd := range fds {
			r.cols[i] = string(fd.Name)
		}
		r.colsLoaded = true
	}
	return r.cols
}

func (r *rowsAdapter) ScanRow() ([]any, error) { return r.rows.Values() }
func (r *rowsAdapter) Close()                  { r.rows.Close() }
func (r *rowsAdapter) Err() error              { return r.rows.Err() }

type dialect struct{}

func (dialect) DefaultSchema() string { return "public" }

func (dialect) ListSchemas(ctx context.Context, db registry.Database) ([]string, error) {
	return queryStringColumn(ctx, db, `
		SELECT DISTINCT schema_name
		FROM information_schema.schemata
		WHERE schema_name NOT LIKE 'pg_%'
		  AND schema_name <> 'information_schema'
		ORDER BY 1`)
}

func (dialect) ListTables(ctx context.Context, db registry.Database, schema string) ([]string, error) {
	return queryStringColumn(ctx, db, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = $1 AND table_type = 'BASE TABLE'
		ORDER BY table_name`, schema)
}

func (dialect) DescribeTable(ctx context.Context, db registry.Database, schema, table string) ([]registry.ColumnDesc, error) {
	pkCols, err := primaryKeyColumns(ctx, db, schema, table)
	if err != nil {
		return nil, err
	}
	pkSet := make(map[string]struct{}, len(pkCols))
	for _, c := range pkCols {
		pkSet[c] = struct{}{}
	}

	rows, err := db.Query(ctx, `
		SELECT column_name, data_type, is_nullable = 'YES'
		FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2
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
		if len(vals) < 3 {
			continue
		}
		col := registry.ColumnDesc{
			Name:       fmt.Sprint(vals[0]),
			DataType:   fmt.Sprint(vals[1]),
			IsNullable: vals[2] == true,
		}
		_, col.IsPrimary = pkSet[col.Name]
		out = append(out, col)
	}
	return out, rows.Err()
}

func primaryKeyColumns(ctx context.Context, db registry.Database, schema, table string) ([]string, error) {
	return queryStringColumn(ctx, db, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY(i.indkey)
		WHERE i.indisprimary AND n.nspname = $1 AND c.relname = $2
		ORDER BY a.attnum`, schema, table)
}

func queryStringColumn(ctx context.Context, db registry.Database, query string, args ...any) ([]string, error) {
	rows, err := db.Query(ctx, query, args...)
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
