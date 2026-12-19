//go:build integration

package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/db"
)

func testManager(t *testing.T) (*db.Manager, context.Context) {
	t.Helper()
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("set TEST_PG_INTEGRATION=1 to run")
	}
	pass := os.Getenv("TEST_PG_PASSWORD")
	if pass == "" {
		t.Skip("TEST_PG_PASSWORD not set")
	}
	port := 5432
	if p := os.Getenv("TEST_PG_PORT"); p != "" {
		v, err := strconv.Atoi(p)
		if err != nil {
			t.Fatal(err)
		}
		port = v
	}
	host := os.Getenv("TEST_PG_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	dbName := os.Getenv("TEST_PG_DATABASE")
	if dbName == "" {
		dbName = "postgres"
	}
	user := os.Getenv("TEST_PG_USER")
	if user == "" {
		user = "postgres"
	}

	cfg := &config.Config{
		Profiles: []config.Profile{
			{
				Name: "local_app",
				Connection: config.Connection{
					Host: host, Port: port, Database: dbName, User: user, SSLMode: "disable",
				},
				Credentials: config.Credentials{Provider: "inline", Password: pass},
				MaxRows:     5,
			},
			{
				Name: "seed",
				Connection: config.Connection{
					Host: host, Port: port, Database: dbName, User: user, SSLMode: "disable",
				},
				Credentials: config.Credentials{Provider: "inline", Password: pass},
				AllowWrites: true,
				MaxRows:     5,
			},
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m, err := db.NewManager(ctx, path)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	return m, ctx
}

func TestSchemaUsersAE1(t *testing.T) {
	m, ctx := testManager(t)
	sess, err := m.Session(ctx, "local_app")
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	_, err = sess.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS mcp_test_users (
		  id SERIAL PRIMARY KEY,
		  email TEXT NOT NULL
		)`)
	if err != nil {
		t.Fatalf("seed table: %v", err)
	}

	svc := &SchemaService{DB: m}
	out, err := svc.DescribeTable(ctx, DescribeTableInput{Profile: "local_app", Table: "mcp_test_users"})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range out.Columns {
		names[c.Name] = true
	}
	if !names["email"] || !names["id"] {
		t.Fatalf("columns: %+v", out.Columns)
	}
}

func TestPolicyAE2AE4(t *testing.T) {
	m, ctx := testManager(t)
	q := &QueryService{DB: m}

	_, err := q.ExecuteWrite(ctx, ExecuteWriteInput{Profile: "local_app", SQL: "DELETE FROM mcp_test_users WHERE id = 0"})
	if err == nil {
		t.Fatal("expected policy error")
	}
	app, ok := err.(*apperrors.Error)
	if !ok || app.Kind != apperrors.KindPolicy {
		t.Fatalf("got %v", err)
	}

	_, err = q.ExecuteWrite(ctx, ExecuteWriteInput{Profile: "seed", SQL: "DROP TABLE mcp_test_users"})
	if err == nil {
		t.Fatal("expected DDL block")
	}
	app, ok = err.(*apperrors.Error)
	if !ok || app.Kind != apperrors.KindPolicy {
		t.Fatalf("got %v, want policy error", err)
	}
}

func TestReadSelect(t *testing.T) {
	m, ctx := testManager(t)
	q := &QueryService{DB: m}
	out, err := q.ExecuteRead(ctx, ExecuteReadInput{Profile: "local_app", SQL: "SELECT 1 AS n"})
	if err != nil {
		t.Fatal(err)
	}
	if out.RowCount != 1 {
		t.Fatalf("got %+v", out)
	}
}
