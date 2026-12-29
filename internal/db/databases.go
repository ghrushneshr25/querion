package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secrets"
)

// DatabaseList is the result of a maintenance-database discovery query.
type DatabaseList struct {
	Databases           []string `json:"databases"`
	MaintenanceDatabase string   `json:"maintenance_database"`
}

// ListDatabases connects to a maintenance database and lists databases the
// current role may connect to. It never writes the store or changes the
// manager generation.
func ListDatabases(ctx context.Context, p config.Profile, sec *secrets.Resolver, run registry.TunnelRunner) (*DatabaseList, error) {
	candidates := make([]string, 0, 3)
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			candidates = append(candidates, name)
		}
	}
	if p.IsClickHouse() {
		add("default")
	} else if p.IsMySQL() {
		add("mysql")
		add("information_schema")
	} else {
		add("postgres")
		add("template1")
	}
	var errs []string
	for _, maintenance := range candidates {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err.Error())
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		names, err := listDatabasesFrom(probeCtx, p, maintenance, sec, run)
		cancel()
		if err == nil {
			return &DatabaseList{Databases: names, MaintenanceDatabase: maintenance}, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", maintenance, err))
	}
	return nil, apperrors.New(apperrors.KindDatabase, p.Name,
		"could not list databases; tried "+strings.Join(candidates, ", ")+": "+strings.Join(errs, "; "))
}

func listDatabasesFrom(ctx context.Context, p config.Profile, maintenance string, sec *secrets.Resolver, run registry.TunnelRunner) ([]string, error) {
	probe := p
	probe.Connection.Database = maintenance
	cfg := &config.Config{Profiles: []config.Profile{probe}}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := newManager(ctx, cfg, sec, run)
	defer m.Close()
	sess, release, err := m.Acquire(ctx, probe.Name)
	if err != nil {
		return nil, err
	}
	defer release()
	query := "SELECT datname FROM pg_database WHERE datallowconn AND NOT datistemplate ORDER BY datname"
	if sess.Engine != nil {
		switch sess.Engine.Name {
		case "clickhouse":
			query = "SELECT name FROM system.databases WHERE name NOT IN ('system', 'information_schema', 'INFORMATION_SCHEMA') ORDER BY name"
		case "mysql":
			query = "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema', 'performance_schema', 'mysql', 'sys') ORDER BY schema_name"
		}
	}
	rows, err := sess.DB.Query(ctx, query)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, probe.Name, err.Error())
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		values, err := rows.ScanRow()
		if err != nil {
			return nil, apperrors.New(apperrors.KindDatabase, probe.Name, err.Error())
		}
		if len(values) > 0 {
			names = append(names, fmt.Sprint(values[0]))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, probe.Name, err.Error())
	}
	return names, nil
}

// ListDatabases lists databases using the profile currently loaded by the manager.
func (m *Manager) ListDatabases(ctx context.Context, name string) (*DatabaseList, error) {
	p, ok := m.Profile(name)
	if !ok {
		return nil, apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(profileNames(m.snapshotConfig())))
	}
	return ListDatabases(ctx, *p, m.secrets, m.tunnel)
}
