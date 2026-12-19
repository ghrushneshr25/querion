package tools

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/store"
)

func platformTestConfig(t *testing.T) platform.Config {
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
	u := url.URL{Scheme: "postgres", User: url.UserPassword(user, pass), Host: host + ":" + port, Path: "/" + dbName, RawQuery: "sslmode=disable"}
	return platform.Config{
		DatabaseURL: u.String(), AutoMigrate: true, ConnectTimeout: 5 * time.Second,
		MaxConns: 4, MinConns: 1, DefaultRetentionDays: 180, QueryTextMode: "full",
		SlowQueryThresholdMS: 1000, RetentionInterval: 6 * time.Hour, RetentionBatchSize: 5000,
	}
}

func TestPlatformMCPAuthorizationAndExecutionLedger(t *testing.T) {
	cfg := platformTestConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, err := platform.NewApp(ctx, cfg, platform.FileKeyProvider{Dir: t.TempDir()})
	if err != nil {
		t.Fatalf("platform app: %v", err)
	}
	defer app.Close()

	username := fmt.Sprintf("tools-%d", time.Now().UnixNano())
	user, err := app.CreateLocalUser(ctx, platform.UserInput{
		Username: username, Email: username + "@example.test", DisplayName: username,
		Password: "correct-horse-battery", Roles: []string{"read_only"},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	scopes, err := app.ScopesForRoles(ctx, user.Roles)
	if err != nil {
		t.Fatal(err)
	}
	actor := platform.Actor{Type: platform.ActorUser, Subject: user.ID.String(), Username: user.Username, Roles: user.Roles, Scopes: scopes}

	profileName := "it-readonly-" + username
	snap, err := app.Connections.Save(store.Update{Mutate: func(c *config.Config) error {
		c.Profiles = append(c.Profiles, config.Profile{
			Name: profileName,
			Connection: config.Connection{
				Host: "127.0.0.1", Port: 1, Database: "unreachable", User: "u", SSLMode: "disable",
			},
			Credentials: config.Credentials{Provider: "inline", Password: "pw"},
			MaxRows:     10,
		})
		return nil
	}})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	var connID string
	for _, p := range snap.Config.Profiles {
		if p.Name == profileName {
			connID = p.ID
			break
		}
	}
	if connID == "" {
		t.Fatal("saved connection has no id")
	}
	manager := db.NewManagerFromConfig(snap.Config, nil, nil)
	defer manager.Close()

	reqID, err := app.StartRequest(ctx, "mcp", "POST /mcp", "/mcp", platform.AuthMeta{Protocol: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	pctx := app.EnrichContext(ctx, actor, reqID)

	q := &QueryService{DB: manager}
	_, err = q.ExecuteRead(pctx, ExecuteReadInput{Profile: profileName, SQL: "SELECT 1"})
	if err == nil {
		t.Fatal("expected authorization error without a grant")
	}
	var appErr *apperrors.Error
	if !errorsAs(err, &appErr) || appErr.Kind != apperrors.KindPolicy {
		t.Fatalf("no-grant error = %v, want policy error before connect", err)
	}
	waitExecutionStatus(t, ctx, app, reqID, "denied")

	if err := app.SetConnectionGrants(ctx, connID, []platform.ConnectionAccessGrant{{
		PrincipalType: "user", PrincipalID: actor.Subject, AccessLevel: "full",
	}}, ""); err != nil {
		t.Fatalf("grant access: %v", err)
	}

	_, err = q.ExecuteWrite(pctx, ExecuteWriteInput{Profile: profileName, SQL: "DELETE FROM x"})
	if err == nil {
		t.Fatal("expected policy error on read-only profile")
	}
	waitExecutionStatus(t, ctx, app, reqID, "denied")

	_, err = q.ExecuteRead(pctx, ExecuteReadInput{Profile: profileName, SQL: "SELECT 1"})
	if err == nil {
		t.Fatal("expected connection error for unreachable profile")
	}
	waitExecutionStatus(t, ctx, app, reqID, "failure")

	schema := &SchemaService{DB: manager}
	if _, err := schema.ListSchemas(pctx, ListSchemasInput{Profile: profileName}); err == nil {
		t.Fatal("expected connection error for schema listing on unreachable profile")
	}
}

func errorsAs(err error, target **apperrors.Error) bool {
	for err != nil {
		if e, ok := err.(*apperrors.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func waitExecutionStatus(t *testing.T, ctx context.Context, app *platform.App, reqID interface{ String() string }, want ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := app.S.Pool.Query(ctx, `SELECT status, completed_at IS NOT NULL FROM query_executions WHERE request_id=$1::uuid ORDER BY started_at DESC`, reqID.String())
		if err == nil {
			for rows.Next() {
				var status string
				var completed bool
				if err := rows.Scan(&status, &completed); err == nil {
					for _, w := range want {
						if status == w && completed {
							rows.Close()
							return
						}
					}
				}
			}
			rows.Close()
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for execution status %v", want)
}
