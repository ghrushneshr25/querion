package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/auth/password"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/mysql"
)

func TestMySQLProfileLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := `{
	  "profiles": [{
	    "name": "orders",
	    "connection": {
	      "engine": "mysql",
	      "host": "127.0.0.1",
	      "port": 3306,
	      "database": "app",
	      "user": "app_ro",
	      "sslmode": "disable"
	    },
	    "credentials": { "provider": "inline", "password": "${MYSQL_PASSWORD}" },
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
	if p.EngineName() != config.EngineMySQL || !p.IsMySQL() {
		t.Fatalf("profile engine = %q mysql=%v", p.EngineName(), p.IsMySQL())
	}
	if p.MaxRows != 1000 {
		t.Fatalf("max_rows default = %d", p.MaxRows)
	}
}

func TestMySQLProfileValidationErrors(t *testing.T) {
	base := config.Profile{
		Name: "orders",
		Connection: config.Connection{
			Engine: config.EngineMySQL, Host: "127.0.0.1", Port: 3306, Database: "app", User: "app_ro", SSLMode: "disable",
		},
		Credentials: config.Credentials{Provider: "inline", Password: "secret"},
	}
	if err := (&config.Config{Profiles: []config.Profile{base}}).Validate(); err != nil {
		t.Fatalf("valid mysql profile rejected: %v", err)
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
