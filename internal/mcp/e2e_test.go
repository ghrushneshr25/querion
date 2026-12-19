//go:build integration

package mcp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/db"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPEndToEnd(t *testing.T) {
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("set TEST_PG_INTEGRATION=1")
	}
	pass := os.Getenv("TEST_PG_PASSWORD")
	if pass == "" {
		pass = "postgres"
	}
	port := 54329
	if p := os.Getenv("TEST_PG_PORT"); p != "" {
		v, err := strconv.Atoi(p)
		if err != nil {
			t.Fatal(err)
		}
		port = v
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfgBody := `{
	  "profiles": [
	    {
	      "name": "local_app",
	      "connection": { "host": "127.0.0.1", "port": ` + strconv.Itoa(port) + `, "database": "postgres", "user": "postgres", "sslmode": "disable" },
	      "credentials": { "provider": "inline", "password": "` + pass + `" },
	      "max_rows": 10
	    },
	    {
	      "name": "seed",
	      "connection": { "host": "127.0.0.1", "port": ` + strconv.Itoa(port) + `, "database": "postgres", "user": "postgres", "sslmode": "disable" },
	      "credentials": { "provider": "inline", "password": "` + pass + `" },
	      "allow_writes": true,
	      "max_rows": 10
	    }
	  ]
	}`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	manager, err := db.NewManager(ctx, cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	defer manager.Close()

	sess, err := manager.Session(ctx, "seed")
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	_, err = sess.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS e2e_widget (
		  id SERIAL PRIMARY KEY,
		  label TEXT NOT NULL
		);
		DELETE FROM e2e_widget;
		INSERT INTO e2e_widget (label) VALUES ('alpha');`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	server := NewServer(manager)
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()

	ss, err := server.Connect(ctx, &sdkmcp.IOTransport{Reader: serverIn, Writer: serverOut}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "e2e-client", Version: "test"}, nil)
	cs, err := client.Connect(ctx, &sdkmcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	wantTools := map[string]bool{
		"list_schemas": true, "list_tables": true, "describe_table": true,
		"execute_read_query": true, "execute_write_query": true,
	}
	for _, tool := range tools.Tools {
		delete(wantTools, tool.Name)
	}
	if len(wantTools) != 0 {
		t.Fatalf("missing tools: %v", wantTools)
	}

	mustCall := func(name string, args map[string]any) *sdkmcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("%s tool error: %s", name, textContent(res))
		}
		return res
	}

	mustCall("list_schemas", map[string]any{"profile": "local_app"})
	tables := mustCall("list_tables", map[string]any{"profile": "local_app", "schema": "public"})
	if !jsonContains(tables, "e2e_widget") {
		t.Fatalf("list_tables missing e2e_widget: %s", textContent(tables))
	}

	desc := mustCall("describe_table", map[string]any{
		"profile": "local_app", "schema": "public", "table": "e2e_widget",
	})
	if !jsonContains(desc, "label") {
		t.Fatalf("describe_table: %s", textContent(desc))
	}

	read := mustCall("execute_read_query", map[string]any{
		"profile": "local_app",
		"sql":     "SELECT label FROM e2e_widget ORDER BY id",
	})
	if !jsonContains(read, "alpha") {
		t.Fatalf("read query: %s", textContent(read))
	}

	policy := mustCallErr(ctx, cs, "execute_write_query", map[string]any{
		"profile": "local_app",
		"sql":     "DELETE FROM e2e_widget WHERE id = 1",
	})
	if policy == nil {
		t.Fatal("expected policy error on read-only profile")
	}
	policyText := textContent(policy)
	if !strings.Contains(policyText, "policy") || !strings.Contains(policyText, "read-only") {
		t.Fatalf("expected policy error, got: %s", policyText)
	}

	mustCall("execute_write_query", map[string]any{
		"profile": "seed",
		"sql":     "INSERT INTO e2e_widget (label) VALUES ('beta')",
	})

	read2 := mustCall("execute_read_query", map[string]any{
		"profile": "local_app",
		"sql":     "SELECT count(*)::int AS c FROM e2e_widget",
	})
	if !jsonContains(read2, "2") {
		t.Fatalf("expected 2 rows after insert: %s", textContent(read2))
	}
}

func mustCallErr(ctx context.Context, cs *sdkmcp.ClientSession, name string, args map[string]any) *sdkmcp.CallToolResult {
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil
	}
	if res.IsError {
		return res
	}
	return nil
}

func textContent(res *sdkmcp.CallToolResult) string {
	var parts []byte
	for _, c := range res.Content {
		if t, ok := c.(*sdkmcp.TextContent); ok {
			parts = append(parts, t.Text...)
		}
	}
	return string(parts)
}

func jsonContains(res *sdkmcp.CallToolResult, substr string) bool {
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		if strings.Contains(string(b), substr) {
			return true
		}
	}
	return strings.Contains(textContent(res), substr)
}
