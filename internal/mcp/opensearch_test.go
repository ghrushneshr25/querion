package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/ghrushneshr25/querion/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOpenSearchMCPTools(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_, _ = io.WriteString(w, `{"cluster_name":"mcp","cluster_uuid":"u","version":{"number":"2.17.0","distribution":"opensearch"}}`)
		case "/_cat/plugins":
			_, _ = io.WriteString(w, `[]`)
		case "/logs/_search":
			_, _ = io.WriteString(w, `{"took":1,"hits":{"total":{"value":1},"hits":[{"_id":"1"}]}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"type":"index_not_found_exception","reason":"missing"}}`)
		}
	}))
	defer mock.Close()
	st := store.New(filepath.Join(t.TempDir(), "connections.db"), &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	snap, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, config.Profile{
			Name: "os",
			Connection: config.Connection{
				Engine: config.EngineOpenSearch, Endpoint: mock.URL,
				DeploymentType: config.DeploymentSelfManaged, AuthType: config.AuthTypeNone,
			},
			Credentials: config.Credentials{Provider: "inline"},
		})
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	dbManager := db.NewManagerFromConfig(snap.Config, nil, nil)
	defer dbManager.Close()
	osManager := opensearch.NewManager(st)
	defer osManager.Close()
	server := NewServer(dbManager, osManager)
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	ss, err := server.Connect(context.Background(), &sdkmcp.IOTransport{Reader: serverIn, Writer: serverOut}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &sdkmcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, tool := range tools.Tools {
		found[tool.Name] = true
	}
	for _, name := range []string{"opensearch_search", "opensearch_create_index", "opensearch_cluster_info", "opensearch_operation"} {
		if !found[name] {
			t.Fatalf("missing OpenSearch tool %s", name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "opensearch_search", Arguments: map[string]any{
		"connection": "os", "index": "logs", "body": map[string]any{"query": map[string]any{"match_all": map[string]any{}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if res.IsError || !strings.Contains(string(raw), "hits") {
		t.Fatalf("search tool result: error=%v raw=%s", res.IsError, raw)
	}
	res, err = cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "opensearch_create_index", Arguments: map[string]any{
		"connection": "os", "index": "newindex", "body": map[string]any{},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	errText := strings.Join(parts, "\n")
	if res.StructuredContent != nil {
		raw, _ = json.Marshal(res.StructuredContent)
		errText += string(raw)
	}
	if !res.IsError || !strings.Contains(errText, "read-only") {
		t.Fatalf("mutation tool should be blocked: error=%v text=%s", res.IsError, errText)
	}
}
