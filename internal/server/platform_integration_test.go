package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type basicAuthTransport struct {
	base  http.RoundTripper
	token string
}

func (t basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", t.token)
	return t.base.RoundTrip(clone)
}

func testPlatformConfig(t *testing.T) platform.Config {
	t.Helper()
	if os.Getenv("TEST_PG_INTEGRATION") != "1" {
		t.Skip("set TEST_PG_INTEGRATION=1 to run")
	}
	pass := os.Getenv("TEST_PG_PASSWORD")
	if pass == "" {
		t.Skip("TEST_PG_PASSWORD not set")
	}
	host := os.Getenv("TEST_PG_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("TEST_PG_PORT")
	if port == "" {
		port = "5432"
	}
	user := os.Getenv("TEST_PG_USER")
	if user == "" {
		user = "postgres"
	}
	dbName := os.Getenv("TEST_PG_DATABASE")
	if dbName == "" {
		dbName = "postgres"
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     host + ":" + port,
		Path:     "/" + dbName,
		RawQuery: "sslmode=disable",
	}
	return platform.Config{
		DatabaseURL:          u.String(),
		AutoMigrate:          true,
		CookieSecure:         false,
		ConnectTimeout:       5 * time.Second,
		MaxConns:             4,
		MinConns:             1,
		DefaultRetentionDays: 180,
		QueryTextMode:        "full",
		SlowQueryThresholdMS: 1000,
		RetentionInterval:    6 * time.Hour,
		RetentionBatchSize:   5000,
	}
}

func TestPlatformControlAndMCPAuthBoundaries(t *testing.T) {
	cfg := testPlatformConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, err := platform.NewApp(ctx, cfg, platform.FileKeyProvider{Dir: t.TempDir()})
	if err != nil {
		t.Fatalf("platform app: %v", err)
	}
	defer app.Close()

	username := fmt.Sprintf("readonly-%d", time.Now().UnixNano())
	user, err := app.CreateLocalUser(ctx, platform.UserInput{Username: username, Email: username + "@example.test", DisplayName: username, Password: "correct-horse-battery", Roles: []string{"read_only"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	actor := platform.Actor{Type: platform.ActorUser, Subject: user.ID.String(), Username: user.Username, Roles: user.Roles}
	cred, err := app.CreateMCPCredential(ctx, actor, "integration-test", nil)
	if err != nil {
		t.Fatalf("create mcp credential: %v", err)
	}

	visibleName := "it-visible-" + username
	hiddenName := "it-hidden-" + username
	snap, err := app.Connections.Save(store.Update{Mutate: func(c *config.Config) error {
		for _, name := range []string{visibleName, hiddenName} {
			c.Profiles = append(c.Profiles, config.Profile{
				Name: name,
				Connection: config.Connection{
					Host: "127.0.0.1", Port: 1, Database: "unreachable", User: "u", SSLMode: "disable",
				},
				Credentials: config.Credentials{Provider: "inline", Password: "pw"},
				MaxRows:     10,
			})
		}
		return nil
	}})
	if err != nil {
		t.Fatalf("seed connections: %v", err)
	}
	var visibleID string
	for _, p := range snap.Config.Profiles {
		if p.Name == visibleName {
			visibleID = p.ID
		}
	}
	if visibleID == "" {
		t.Fatal("visible connection has no id")
	}
	if err := app.SetConnectionGrants(ctx, visibleID, []platform.ConnectionAccessGrant{{
		PrincipalType: "user", PrincipalID: actor.Subject, AccessLevel: "read",
	}}, ""); err != nil {
		t.Fatalf("grant read: %v", err)
	}

	tk := tokens.Set{Generation: "integration", Admin: "control-admin-token", MCP: "unused-mcp-token"}
	home := t.TempDir()
	d, err := New(Options{Home: home, Platform: app, Tokens: &tk, Logger: nil, Secrets: nil, Tunnel: nil})
	if err != nil {
		t.Fatalf("new daemon: %v", err)
	}
	runCtx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { _ = d.Run(runCtx) }()
	defer d.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(d.URL() + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}

	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(cred.ClientID+":"+cred.ClientSecret))
	bearerMCP := "Bearer " + cred.ClientID + ":" + cred.ClientSecret
	statusWith := func(auth string) int {
		req, _ := http.NewRequest(http.MethodGet, d.URL()+"/status", nil)
		req.Header.Set("Authorization", auth)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := statusWith(basic); code != http.StatusUnauthorized {
		t.Fatalf("control with basic MCP credential status = %d, want 401", code)
	}
	if code := statusWith(bearerMCP); code != http.StatusUnauthorized {
		t.Fatalf("control with bearer MCP credential status = %d, want 401", code)
	}
	if code := statusWith("Bearer " + tk.Admin); code != http.StatusOK {
		t.Fatalf("control with admin token status = %d, want 200", code)
	}

	mcpInit := func(auth string) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
		req, _ := http.NewRequest(http.MethodPost, d.URL()+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := mcpInit("Bearer " + tk.Admin); code != http.StatusUnauthorized {
		t.Fatalf("admin token on /mcp status = %d, want 401", code)
	}
	if code := mcpInit(basic); code != http.StatusOK {
		t.Fatalf("MCP credential on /mcp status = %d, want 200", code)
	}

	// list_profiles reflects the caller's ACL and effective access level, and
	// unknown-profile errors do not reveal hidden connection names.
	mcpClient := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "integration-client", Version: "test"}, nil)
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint: d.URL() + "/mcp",
		HTTPClient: &http.Client{Transport: basicAuthTransport{
			base:  http.DefaultTransport,
			token: basic,
		}},
	}
	session, err := mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("connect MCP client: %v", err)
	}
	profilesRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "list_profiles", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("list_profiles: %v", err)
	}
	rawProfiles, _ := json.Marshal(profilesRes.StructuredContent)
	if len(rawProfiles) <= 4 {
		rawProfiles, _ = json.Marshal(profilesRes.Content)
	}
	if strings.Contains(string(rawProfiles), hiddenName) {
		t.Fatalf("list_profiles leaked hidden connection: %s", rawProfiles)
	}
	if !strings.Contains(string(rawProfiles), visibleName) || !strings.Contains(string(rawProfiles), `"access_level":"read"`) {
		t.Fatalf("list_profiles missing visible profile/access level: %s", rawProfiles)
	}
	unknownRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "execute_read_query", Arguments: map[string]any{"profile": "does-not-exist", "sql": "SELECT 1"}})
	if err != nil {
		t.Fatalf("unknown profile call: %v", err)
	}
	rawUnknown, _ := json.Marshal(unknownRes.Content)
	if strings.Contains(string(rawUnknown), hiddenName) {
		t.Fatalf("unknown-profile error leaked hidden connection: %s", rawUnknown)
	}
	_ = session.Close()

	waitFor := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}
	var mcpStatus string
	waitFor("MCP request ledger", func() bool {
		err := app.S.Pool.QueryRow(ctx, `SELECT status FROM requests WHERE instance_id=$1 AND protocol='mcp' ORDER BY started_at DESC LIMIT 1`, app.S.Instance).Scan(&mcpStatus)
		return err == nil && (mcpStatus == "success" || mcpStatus == "failure")
	})
	if mcpStatus != "success" {
		t.Fatalf("MCP request status = %q, want success", mcpStatus)
	}

	var beforeFailures int
	if err := app.S.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE instance_id=$1 AND event_type='auth' AND status='failure'`, app.S.Instance).Scan(&beforeFailures); err != nil {
		t.Fatal(err)
	}
	if code := mcpInit("Basic " + base64.StdEncoding.EncodeToString([]byte("bogus:bogus"))); code != http.StatusUnauthorized {
		t.Fatalf("invalid MCP credential status = %d, want 401", code)
	}
	var afterFailures int
	if err := app.S.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE instance_id=$1 AND event_type='auth' AND status='failure'`, app.S.Instance).Scan(&afterFailures); err != nil {
		t.Fatal(err)
	}
	if afterFailures <= beforeFailures {
		t.Fatalf("auth failure audit did not grow: before=%d after=%d", beforeFailures, afterFailures)
	}

	// Control requests are recorded as protocol http, not mcp.
	waitFor("HTTP control request ledger", func() bool {
		var n int
		err := app.S.Pool.QueryRow(ctx, `SELECT count(*) FROM requests WHERE instance_id=$1 AND protocol='http' AND endpoint='/status'`, app.S.Instance).Scan(&n)
		return err == nil && n > 0
	})

	// A closed audit backend must fail closed with 503 audit_unavailable.
	app.Close()
	if code := statusWith("Bearer " + tk.Admin); code != http.StatusServiceUnavailable {
		t.Fatalf("audit-unavailable status = %d, want 503", code)
	}
}
