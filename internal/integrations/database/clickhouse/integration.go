package clickhouse

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

// IntegrationID is the stable integration identifier for ClickHouse.
const IntegrationID = "clickhouse"

var integrationCapabilities = []capabilities.Descriptor{
	{ID: "schema.read", Name: "Schema introspection", Description: "List databases, tables, and columns", IntegrationID: IntegrationID, Category: "database", DefaultAvailable: true},
	{ID: "sql.query.read", Name: "Read-only SQL", Description: "Execute SELECT, SHOW, DESCRIBE, and safe EXPLAIN statements", IntegrationID: IntegrationID, Category: "database", DefaultAvailable: true},
	{ID: "sql.query.write", Name: "Mutating SQL", Description: "Execute INSERT, UPDATE, and DELETE when allow_writes is enabled", IntegrationID: IntegrationID, Category: "database", DefaultAvailable: true, Mutating: true},
}

func init() {
	for _, desc := range integrationCapabilities {
		capabilities.RegisterDefault(desc)
	}
	registry.RegisterIntegration(&contracts.BaseProvider{
		Info:           integrationInfo(),
		CapabilityList: integrationCapabilities,
		ValidateFn: func(_ context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
			if issue := commonconfig.RequiredString("connection.database", cfg.Settings.String("database")); issue != nil {
				return []commonconfig.ValidationIssue{*issue}
			}
			return nil
		},
	})
}
