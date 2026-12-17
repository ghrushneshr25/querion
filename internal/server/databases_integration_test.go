//go:build integration

package server

import (
	"context"
	"os"
	"strconv"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func TestDatabaseDiscoveryEndpoint(t *testing.T) {
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("set TEST_PG_INTEGRATION=1 to run")
	}
	pass := os.Getenv("TEST_PG_PASSWORD")
	if pass == "" {
		t.Skip("TEST_PG_PASSWORD not set")
	}
	port := 5432
	if raw := os.Getenv("TEST_PG_PORT"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatal(err)
		}
		port = v
	}
	host := os.Getenv("TEST_PG_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	user := os.Getenv("TEST_PG_USER")
	if user == "" {
		user = "postgres"
	}
	dir := t.TempDir()
	st := store.New(dir+"/.querion/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = []config.Profile{{
			Name: "local",
			Connection: config.Connection{
				Host: host, Port: port, Database: "postgres", User: user, SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline", Password: pass},
			MaxRows:     100,
		}}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.Set{Generation: "gen", MCP: "mcp-token", Admin: "admin-token"}
	_, cl := startTestDaemon(t, st, tk)
	ctx := context.Background()

	list, err := cl.ListDatabases(ctx, control.TestRequest{Name: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(list.Databases, "postgres") {
		t.Fatalf("postgres missing from %v", list.Databases)
	}

	draft := config.Profile{
		Name: "draft",
		Connection: config.Connection{
			Host: host, Port: port, User: user, SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "inline", Password: pass},
		MaxRows:     100,
	}
	list, err = cl.ListDatabases(ctx, control.TestRequest{Name: "draft", Draft: &draft})
	if err != nil {
		t.Fatal(err)
	}
	if list.MaintenanceDatabase == "" || len(list.Databases) == 0 {
		t.Fatalf("draft discovery: %+v", list)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
