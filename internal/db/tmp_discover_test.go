package db

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/config"
)

func TestTmpDiscoverExampleDatabases(t *testing.T) {
	if os.Getenv("TEST_AWS_DISCOVERY") != "1" {
		t.Skip("set TEST_AWS_DISCOVERY=1 to run the live SSM discovery test")
	}
	raw, err := os.ReadFile("../../examples/aws-postgres-ssm-secrets-manager.json")
	if err != nil {
		t.Fatal(err)
	}
	var p config.Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	p.Connection.Database = "postgres"
	p.Connection.SSLMode = "require"
	p.Connection.AllowInsecureTunnelTLS = true
	cfg := &config.Config{Profiles: []config.Profile{p}}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	list, err := ListDatabases(context.Background(), p, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("databases via %s: %v", list.MaintenanceDatabase, list.Databases)
}
