package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/auth/password"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/clickhouse"
)

func TestClickHouseProfileLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := `{
	  "profiles": [{
	    "name": "analytics",
	    "connection": {
	      "engine": "clickhouse",
	      "host": "127.0.0.1",
	      "port": 9000,
	      "database": "default",
	      "user": "default",
	      "sslmode": "disable"
	    },
	    "credentials": { "provider": "inline", "password": "${CLICKHOUSE_PASSWORD}" },
	    "allow_writes": false
	  }]
	}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles[0]
	if p.EngineName() != config.EngineClickHouse || !p.IsClickHouse() {
		t.Fatalf("profile engine = %q clickhouse=%v", p.EngineName(), p.IsClickHouse())
	}
	if p.MaxRows != 1000 {
		t.Fatalf("max_rows default = %d", p.MaxRows)
	}
}

func TestClickHouseProfileValidationErrors(t *testing.T) {
	base := config.Profile{
		Name: "analytics",
		Connection: config.Connection{
			Engine: config.EngineClickHouse, Host: "127.0.0.1", Port: 9000, Database: "default", User: "default", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "inline", Password: "secret"},
	}
	if err := (&config.Config{Profiles: []config.Profile{base}}).Validate(); err != nil {
		t.Fatalf("valid clickhouse profile rejected: %v", err)
	}
	missingDB := base
	missingDB.Connection.Database = ""
	if err := (&config.Config{Profiles: []config.Profile{missingDB}}).Validate(); err == nil {
		t.Fatal("missing database should fail validation")
	}
	missingPassword := base
	missingPassword.Credentials.Password = ""
	if err := (&config.Config{Profiles: []config.Profile{missingPassword}}).Validate(); err == nil {
		t.Fatal("missing inline password should fail validation")
	}
}
