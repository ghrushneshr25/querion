package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func openMCPSession(t *testing.T, url, token string) *sdkmcp.ClientSession {
	t.Helper()
	httpClient := &http.Client{Transport: bearerTransport{base: http.DefaultTransport, token: token}}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "querion-e2e", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:   url + "/mcp",
		HTTPClient: httpClient,
		MaxRetries: -1,
	}, &sdkmcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func callTool(t *testing.T, sess *sdkmcp.ClientSession, name string, args any) (*sdkmcp.CallToolResult, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	params := &sdkmcp.CallToolParams{Name: name, Arguments: args}
	res, err := sess.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res, toolResultText(res)
}

func toolResultText(res *sdkmcp.CallToolResult) string {
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		return string(raw)
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func decodeTool(t *testing.T, res *sdkmcp.CallToolResult, out any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolResultText(res))
	}
	if out == nil {
		return
	}
	raw := toolResultText(res)
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		t.Fatalf("decode tool result: %v: %s", err, raw)
	}
}

func expectToolError(t *testing.T, res *sdkmcp.CallToolResult, substrings ...string) string {
	t.Helper()
	text := toolResultText(res)
	if !res.IsError {
		t.Fatalf("expected tool error, got: %s", text)
	}
	for _, want := range substrings {
		if !strings.Contains(text, want) {
			t.Fatalf("tool error %q does not contain %q", text, want)
		}
	}
	return text
}

func TestMCPToolsEndToEndWithMockedEngine(t *testing.T) {
	env := newMockEnv()
	env.defaultRows = [][]any{{1, "alice"}, {2, "bob"}, {3, "carol"}, {4, "dave"}}
	setMockEnv(env)
	registerMocks()

	home := t.TempDir()
	reader := mockProfile("mock")
	reader.MaxRows = 2
	writer := mockProfile("writer")
	writer.AllowWrites = true
	writer.MaxRows = 100
	st := seedStore(t, filepath.Join(home, ".querion", "connections.db"), reader, writer)
	tk := defaultTestTokens()
	d, cl := startDaemonWith(t, home, st, tk, nil, nil)
	sess := openMCPSession(t, d.URL(), tk.MCP)

	// The advertised tool surface is complete.
	tools, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	wantTools := []string{"describe_table", "execute_read_query", "execute_write_query", "list_profiles", "list_schemas", "list_tables"}
	if strings.Join(names, ",") != strings.Join(wantTools, ",") {
		t.Fatalf("tools = %v, want %v", names, wantTools)
	}

	// list_profiles exposes metadata and never secrets.
	res, _ := callTool(t, sess, "list_profiles", nil)
	var profiles struct {
		Generation int    `json:"generation"`
		StoreState string `json:"store_state"`
		Profiles   []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Engine      string `json:"engine"`
			Database    string `json:"database"`
			AllowWrites bool   `json:"allow_writes"`
			MaxRows     int    `json:"max_rows"`
		} `json:"profiles"`
	}
	decodeTool(t, res, &profiles)
	if profiles.Generation != 1 || profiles.StoreState != "ready" || len(profiles.Profiles) != 2 {
		t.Fatalf("list_profiles: %+v", profiles)
	}
	for _, p := range profiles.Profiles {
		if p.ID == "" || p.Engine != mockEngine || p.Database != "app" {
			t.Fatalf("list_profiles entry: %+v", p)
		}
		if strings.Contains(toolResultText(res), "app-secret") {
			t.Fatalf("list_profiles leaked a credential: %s", toolResultText(res))
		}
	}

	// Schema tools use the mocked catalog.
	res, _ = callTool(t, sess, "list_schemas", map[string]any{"profile": "mock"})
	var schemas struct {
		Schemas []string `json:"schemas"`
	}
	decodeTool(t, res, &schemas)
	if strings.Join(schemas.Schemas, ",") != "public,analytics" {
		t.Fatalf("schemas: %+v", schemas)
	}
	res, _ = callTool(t, sess, "list_tables", map[string]any{"profile": "mock", "schema": ""})
	var tables struct {
		Tables []string `json:"tables"`
	}
	decodeTool(t, res, &tables)
	if strings.Join(tables.Tables, ",") != "users,orders" {
		t.Fatalf("default schema tables: %+v", tables)
	}
	res, _ = callTool(t, sess, "list_tables", map[string]any{"profile": "mock", "schema": "analytics"})
	decodeTool(t, res, &tables)
	if strings.Join(tables.Tables, ",") != "events" {
		t.Fatalf("analytics tables: %+v", tables)
	}
	res, _ = callTool(t, sess, "describe_table", map[string]any{"profile": "mock", "schema": "public", "table": "users"})
	var described struct {
		Schema  string `json:"schema"`
		Table   string `json:"table"`
		Columns []struct {
			Name       string `json:"name"`
			DataType   string `json:"data_type"`
			IsNullable bool   `json:"is_nullable"`
			IsPrimary  bool   `json:"is_primary_key"`
		} `json:"columns"`
	}
	decodeTool(t, res, &described)
	if described.Schema != "public" || described.Table != "users" || len(described.Columns) != 3 {
		t.Fatalf("describe_table: %+v", described)
	}
	if c := described.Columns[0]; c.Name != "id" || c.DataType != "integer" || c.IsNullable || !c.IsPrimary {
		t.Fatalf("id column: %+v", c)
	}
	// Validation and backend failures surface as tool errors.
	res, _ = callTool(t, sess, "describe_table", map[string]any{"profile": "mock", "schema": "public", "table": ""})
	expectToolError(t, res, "table is required")
	res, _ = callTool(t, sess, "describe_table", map[string]any{"profile": "mock", "schema": "public", "table": "missing"})
	expectToolError(t, res, "not found or not visible")
	env.mu.Lock()
	env.describeErr = errors.New("catalog offline")
	env.mu.Unlock()
	res, _ = callTool(t, sess, "describe_table", map[string]any{"profile": "mock", "schema": "public", "table": "users"})
	expectToolError(t, res, "catalog offline", "database")
	env.mu.Lock()
	env.describeErr = nil
	env.mu.Unlock()

	// Read queries honor row caps and report truncation.
	type readOutput struct {
		Columns   []string         `json:"columns"`
		Rows      []map[string]any `json:"rows"`
		RowCount  int              `json:"row_count"`
		Truncated bool             `json:"truncated"`
	}
	var read readOutput
	res, _ = callTool(t, sess, "execute_read_query", map[string]any{
		"profile": "mock",
		"sql":     "SELECT id, name FROM users",
	})
	decodeTool(t, res, &read)
	if strings.Join(read.Columns, ",") != "id,name" || len(read.Rows) != 2 || read.RowCount != 2 || !read.Truncated {
		t.Fatalf("read query result: %+v", read)
	}
	if read.Rows[0]["name"] != "alice" || read.Rows[1]["name"] != "bob" {
		t.Fatalf("read rows: %+v", read.Rows)
	}
	// Reader rows exactly at cap are not truncated.
	readerExact := mockProfile("exact")
	readerExact.MaxRows = 4
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, readerExact)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	preview, err := cl.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Apply(context.Background(), preview.StoreRevision, preview.ContentHash); err != nil {
		t.Fatal(err)
	}
	res, _ = callTool(t, sess, "execute_read_query", map[string]any{
		"profile": "exact",
		"sql":     "SELECT id, name FROM users",
	})
	var exactRead readOutput
	decodeTool(t, res, &exactRead)
	if exactRead.RowCount != 4 || len(exactRead.Rows) != 4 || exactRead.Truncated {
		t.Fatalf("exact-cap result: %+v", exactRead)
	}

	// SQL policy is enforced through the real dialect policy on the mock engine.
	policyCases := []struct {
		name string
		tool string
		args map[string]any
		want []string
	}{
		{
			name: "read tool blocks DML",
			tool: "execute_read_query",
			args: map[string]any{"profile": "mock", "sql": "DELETE FROM users"},
			want: []string{"policy", "blocked write"},
		},
		{
			name: "multi-statement",
			tool: "execute_read_query",
			args: map[string]any{"profile": "mock", "sql": "SELECT 1; SELECT 2"},
			want: []string{"policy", "multi-statement"},
		},
		{
			name: "explain analyze",
			tool: "execute_read_query",
			args: map[string]any{"profile": "mock", "sql": "EXPLAIN ANALYZE SELECT 1"},
			want: []string{"policy", "EXPLAIN ANALYZE is not allowed"},
		},
		{
			name: "select for update",
			tool: "execute_read_query",
			args: map[string]any{"profile": "mock", "sql": "SELECT id FROM users FOR UPDATE"},
			want: []string{"policy", "blocked write"},
		},
		{
			name: "read-only write tool",
			tool: "execute_write_query",
			args: map[string]any{"profile": "mock", "sql": "UPDATE users SET name = 'x'"},
			want: []string{"policy", "blocked write"},
		},
		{
			name: "DDL always blocked",
			tool: "execute_write_query",
			args: map[string]any{"profile": "writer", "sql": "DROP TABLE users"},
			want: []string{"policy", "DDL statements are not allowed"},
		},
		{
			name: "read on write tool",
			tool: "execute_write_query",
			args: map[string]any{"profile": "writer", "sql": "SELECT id FROM users"},
			want: []string{"policy", "read statements are not allowed"},
		},
	}
	for _, tc := range policyCases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := callTool(t, sess, tc.tool, tc.args)
			expectToolError(t, res, tc.want...)
		})
	}

	// Writes on a writable profile reach the mocked database.
	env.mu.Lock()
	env.rowsAffected = 3
	env.mu.Unlock()
	res, _ = callTool(t, sess, "execute_write_query", map[string]any{
		"profile": "writer",
		"sql":     "UPDATE users SET name = 'updated' WHERE id > 1",
	})
	var write struct {
		RowsAffected int64  `json:"rows_affected"`
		RowCount     int    `json:"row_count"`
		Message      string `json:"message"`
	}
	decodeTool(t, res, &write)
	if write.RowsAffected != 3 || write.RowCount != 3 || write.Message != "3 rows affected" {
		t.Fatalf("write result: %+v", write)
	}
	env.mu.Lock()
	execs := append([]string(nil), env.execs...)
	env.mu.Unlock()
	if len(execs) != 1 || execs[0] != "UPDATE users SET name = 'updated' WHERE id > 1" {
		t.Fatalf("execs: %+v", execs)
	}

	// Unknown profiles and backend failures are reported clearly.
	res, _ = callTool(t, sess, "execute_read_query", map[string]any{"profile": "ghost", "sql": "SELECT 1"})
	expectToolError(t, res, "unknown_profile", "available profiles", "mock", "writer")
	env.mu.Lock()
	env.queryErr = errors.New("query backend failed")
	env.mu.Unlock()
	res, _ = callTool(t, sess, "execute_read_query", map[string]any{"profile": "writer", "sql": "SELECT 1"})
	expectToolError(t, res, "query backend failed", "database")
	env.mu.Lock()
	env.queryErr = nil
	env.execErr = errors.New("exec backend failed")
	env.mu.Unlock()
	res, _ = callTool(t, sess, "execute_write_query", map[string]any{"profile": "writer", "sql": "UPDATE users SET name = 'x'"})
	expectToolError(t, res, "exec backend failed", "database")
	env.mu.Lock()
	env.execErr = nil
	env.mu.Unlock()

	stt, err := cl.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stt.Generation != 2 {
		t.Fatalf("tool calls changed generation: %+v", stt)
	}
}

type failingKeyProvider struct{ err error }

func (f failingKeyProvider) Get(string) ([]byte, error) { return nil, f.err }
func (f failingKeyProvider) Set(string, []byte) error   { return f.err }
func (f failingKeyProvider) Delete(string) error        { return f.err }

func TestMCPAndDaemonFailClosedOnCorruptOrLockedStore(t *testing.T) {
	registerMocks()

	t.Run("corrupt", func(t *testing.T) {
		home := t.TempDir()
		qdir := filepath.Join(home, ".querion")
		if err := os.MkdirAll(qdir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(qdir, "connections.db")
		if err := os.WriteFile(path, []byte("{not a sqlite store"), 0600); err != nil {
			t.Fatal(err)
		}
		st := store.New(path, &store.MemoryKeyProvider{Keys: map[string][]byte{}})
		tk := defaultTestTokens()
		d, cl := startDaemonWith(t, home, st, tk, nil, nil)

		stt, err := cl.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if stt.StoreState != "corrupt" || len(stt.Profiles) != 0 || stt.LastReloadError == "" {
			t.Fatalf("corrupt status: %+v", stt)
		}
		sess := openMCPSession(t, d.URL(), tk.MCP)
		res, _ := callTool(t, sess, "list_profiles", nil)
		expectToolError(t, res, "corrupt", "fix access or restore a backup")
		res, _ = callTool(t, sess, "execute_read_query", map[string]any{"profile": "mock", "sql": "SELECT 1"})
		expectToolError(t, res, "unknown_profile")
		if _, err := cl.Preview(context.Background()); err == nil {
			t.Fatal("preview succeeded on corrupt store")
		} else if status, kind := apiStatus(t, err); status != http.StatusConflict || kind != "store" {
			t.Fatalf("corrupt preview status=%d kind=%q", status, kind)
		}
		// The daemon reports saved tests as unknown-profile failures because
		// the fail-closed manager has no profiles.
		testRes, err := cl.Test(context.Background(), control.TestRequest{Name: "mock"})
		if err != nil {
			t.Fatal(err)
		}
		if testRes.OK || testRes.ErrorKind != "unknown_profile" {
			t.Fatalf("corrupt test result: %+v", testRes)
		}
	})

	t.Run("locked", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, ".querion", "connections.db")
		keys := &store.MemoryKeyProvider{Keys: map[string][]byte{}}
		enc := store.New(path, keys)
		if _, err := enc.Save(store.Update{Mutate: func(c *config.Config) error {
			c.Profiles = append(c.Profiles, mockProfile("mock"))
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		snap, err := enc.EnableEncryption()
		if err != nil {
			t.Fatal(err)
		}
		if !snap.Encrypted || snap.KeyID == "" {
			t.Fatalf("store was not encrypted: %+v", snap)
		}
		lockedStore := store.New(path, failingKeyProvider{err: fmt.Errorf("%w: key provider unavailable", store.ErrLocked)})
		tk := defaultTestTokens()
		d, cl := startDaemonWith(t, home, lockedStore, tk, nil, nil)

		stt, err := cl.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if stt.StoreState != "locked" || len(stt.Profiles) != 0 || !strings.Contains(stt.LastReloadError, "locked") {
			t.Fatalf("locked status: %+v", stt)
		}
		sess := openMCPSession(t, d.URL(), tk.MCP)
		res, _ := callTool(t, sess, "list_profiles", nil)
		expectToolError(t, res, "locked", "fix access or restore a backup")
		if _, err := cl.Preview(context.Background()); err == nil {
			t.Fatal("preview succeeded on locked store")
		} else if status, kind := apiStatus(t, err); status != http.StatusConflict || kind != "store" {
			t.Fatalf("locked preview status=%d kind=%q", status, kind)
		}
		// Restoring access to the key provider makes the same file readable.
		env := newMockEnv()
		setMockEnv(env)
		restored := store.New(path, keys)
		check, err := restored.Load()
		if err != nil {
			t.Fatal(err)
		}
		if !check.Encrypted || len(check.Config.Profiles) != 1 || check.Config.Profiles[0].Name != "mock" {
			t.Fatalf("restored store: %+v", check)
		}
	})
}
