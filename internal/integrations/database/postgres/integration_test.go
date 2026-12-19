package postgres

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestPostgresIntegrationRegistration(t *testing.T) {
	provider, ok := registry.Integration(IntegrationID)
	if !ok {
		t.Fatal("postgres integration not registered")
	}
	meta := provider.Metadata()
	if meta.Category != models.CategoryDatabase || meta.Provider != "postgres" {
		t.Fatalf("metadata = %+v", meta)
	}
	if !meta.SupportsConnections || len(meta.Fields) == 0 || len(meta.Sections) == 0 || meta.DefaultProfile == nil {
		t.Fatalf("dynamic UI schema metadata missing: %+v", meta)
	}
	keys := map[string]bool{}
	for _, field := range meta.Fields {
		keys[field.Key] = true
	}
	for _, key := range []string{"name", "connection.host", "connection.database", "credentials.provider", "allow_writes"} {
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
		Settings: models.Metadata{"database": "app"},
	}); len(issues) != 0 {
		t.Fatalf("valid config issues = %+v", issues)
	}
	if _, err := registry.Engine("postgres"); err != nil {
		t.Fatalf("legacy engine plugin not registered: %v", err)
	}
}

func TestPostgresOperationClassification(t *testing.T) {
	read, err := ClassifyOperation("SELECT 1")
	if err != nil || read.Class != models.OperationRead || read.Mutating {
		t.Fatalf("select classification = %+v err=%v", read, err)
	}
	write, err := ClassifyOperation("INSERT INTO t VALUES (1)")
	if err != nil || write.Class != models.OperationMutation || !write.Mutating {
		t.Fatalf("insert classification = %+v err=%v", write, err)
	}
	unknown, err := ClassifyOperation("CREATE TABLE t (id int)")
	if err != nil || unknown.Class != models.OperationMutation || unknown.ID != "sql.ddl" {
		t.Fatalf("ddl classification = %+v err=%v", unknown, err)
	}
	unclassified, err := ClassifyOperation("not valid sql")
	if err == nil || unclassified.Class != models.OperationUnknown || !unclassified.Mutating {
		t.Fatalf("invalid sql classification = %+v err=%v", unclassified, err)
	}
}
