package clickhouse

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestClickHouseIntegrationRegistration(t *testing.T) {
	provider, ok := registry.Integration(IntegrationID)
	if !ok {
		t.Fatal("clickhouse integration not registered")
	}
	meta := provider.Metadata()
	if meta.ID != "clickhouse" || meta.Category != models.CategoryDatabase || meta.Provider != "clickhouse" {
		t.Fatalf("metadata = %+v", meta)
	}
	if !meta.SupportsConnections || len(meta.Fields) == 0 || len(meta.Sections) == 0 || meta.DefaultProfile == nil {
		t.Fatalf("dynamic UI schema metadata missing: %+v", meta)
	}
	keys := map[string]bool{}
	for _, field := range meta.Fields {
		keys[field.Key] = true
	}
	for _, key := range []string{"name", "connection.host", "connection.port", "connection.database", "credentials.password", "allow_writes", "max_rows"} {
		if !keys[key] {
			t.Fatalf("missing dynamic form field %q: %+v", key, meta.Fields)
		}
	}
	caps := registry.IntegrationCapabilities(IntegrationID)
	if len(caps) != 3 {
		t.Fatalf("capabilities = %+v", caps)
	}
	if issues := registry.ValidateIntegrationConfig(context.Background(), IntegrationID, models.IntegrationConfig{}); len(issues) == 0 {
		t.Fatal("missing database should fail validation")
	}
	if issues := registry.ValidateIntegrationConfig(context.Background(), IntegrationID, models.IntegrationConfig{
		Settings: models.Metadata{"database": "analytics"},
	}); len(issues) != 0 {
		t.Fatalf("valid config issues = %+v", issues)
	}
	eng, err := registry.Engine("clickhouse")
	if err != nil {
		t.Fatalf("engine plugin not registered: %v", err)
	}
	if eng.DefaultPort != 9000 {
		t.Fatalf("default port = %d, want 9000", eng.DefaultPort)
	}
}

func TestClickHouseOperationClassification(t *testing.T) {
	read, err := ClassifyOperation("SELECT 1")
	if err != nil || read.Class != models.OperationRead || read.Mutating {
		t.Fatalf("select classification = %+v err=%v", read, err)
	}
	for _, stmt := range []string{"SHOW TABLES", "DESCRIBE TABLE analytics.events", "DESC analytics.events", "EXPLAIN PLAN SELECT 1"} {
		op, err := ClassifyOperation(stmt)
		if err != nil || op.Class != models.OperationRead || op.Mutating {
			t.Fatalf("%q classification = %+v err=%v", stmt, op, err)
		}
	}
	write, err := ClassifyOperation("INSERT INTO events VALUES (1)")
	if err != nil || write.Class != models.OperationMutation || !write.Mutating {
		t.Fatalf("insert classification = %+v err=%v", write, err)
	}
	ddl, err := ClassifyOperation("CREATE TABLE events (id UInt64) ENGINE = MergeTree ORDER BY id")
	if err != nil || ddl.Class != models.OperationMutation || ddl.ID != "sql.ddl" {
		t.Fatalf("ddl classification = %+v err=%v", ddl, err)
	}
	for _, stmt := range []string{"ALTER TABLE events DELETE WHERE id = 1", "OPTIMIZE TABLE events", "SYSTEM RELOAD DICTIONARIES"} {
		op, err := ClassifyOperation(stmt)
		if err != nil || op.ID != "sql.ddl" {
			t.Fatalf("%q classification = %+v err=%v", stmt, op, err)
		}
	}
	unclassified, err := ClassifyOperation("not valid sql")
	if err == nil || unclassified.Class != models.OperationUnknown || !unclassified.Mutating {
		t.Fatalf("invalid sql classification = %+v err=%v", unclassified, err)
	}
}
