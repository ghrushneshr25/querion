package clickhouse

import (
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/version"
)

func integrationInfo() models.Integration {
	return models.Integration{
		ID:                  IntegrationID,
		Name:                "ClickHouse",
		Category:            models.CategoryDatabase,
		Provider:            "clickhouse",
		Version:             version.Version,
		Description:         "ClickHouse schema, SQL policy, and query execution for analytics workloads",
		Capabilities:        []string{"schema.read", "sql.query.read", "sql.query.write"},
		ConfigSchema:        commonconfig.SchemaVersion,
		SupportsConnections: true,
		DefaultProfile: models.Metadata{
			"name": "",
			"connection": map[string]any{
				"engine":      "clickhouse",
				"host":        "127.0.0.1",
				"port":        float64(9000),
				"database":    "",
				"user":        "",
				"sslmode":     "verify-full",
				"sslrootcert": "system",
			},
			"credentials": map[string]any{
				"provider": "inline",
				"password": "",
			},
			"allow_writes": false,
			"max_rows":     float64(1000),
		},
		Sections: []models.FormSection{
			{ID: "connection", Title: "Connection"},
			{ID: "authentication", Title: "Authentication"},
			{ID: "access", Title: "Access"},
		},
		Fields: []models.FieldSchema{
			{Key: "name", Label: "Name", Type: "text", Section: "connection", Placeholder: "analytics", Required: true},
			{Key: "connection.host", Label: "Host", Type: "text", Section: "connection", Placeholder: "127.0.0.1", Required: true},
			{Key: "connection.port", Label: "Port", Type: "number", Section: "connection", Placeholder: "9000", Required: true, Help: "ClickHouse native protocol port; use 9440 for TLS."},
			{Key: "connection.database", Label: "Database", Type: "text", Section: "connection", Placeholder: "default", Required: true},
			{Key: "connection.user", Label: "User", Type: "text", Section: "connection", Placeholder: "default"},
			{
				Key: "connection.sslmode", Label: "SSL mode", Type: "select", Section: "connection",
				Default: "verify-full",
				Options: []models.FieldOption{
					{Value: "verify-full", Label: "verify-full"},
					{Value: "verify-ca", Label: "verify-ca"},
					{Value: "require", Label: "require"},
					{Value: "prefer", Label: "prefer"},
					{Value: "allow", Label: "allow"},
					{Value: "disable", Label: "disable"},
				},
				Help: "verify-full validates the certificate and hostname; disable for plaintext local ClickHouse.",
			},
			{
				Key: "connection.sslrootcert", Label: "CA source / bundle", Type: "text", Section: "connection",
				Placeholder: "system or /path/to/ca.pem", Default: "system",
				Help: "Use system roots or a PEM file path.",
			},
			{Key: "connection.sslcert", Label: "Client cert", Type: "text", Section: "connection"},
			{Key: "connection.sslkey", Label: "Client key", Type: "text", Section: "connection"},

			{
				Key: "credentials.provider", Label: "Credential provider", Type: "select", Section: "authentication",
				Default: "inline",
				Options: []models.FieldOption{
					{Value: "inline", Label: "Inline / environment"},
				},
			},
			{
				Key: "credentials.password", Label: "Raw password", Type: "secret", Section: "authentication",
				Secret: true, EnvRef: true, EnvPlaceholder: "CLICKHOUSE_PASSWORD or ${CLICKHOUSE_PASSWORD}",
				Help: "Prefer an environment reference over storing a raw password.",
			},

			{
				Key: "allow_writes", Label: "Allow INSERT / UPDATE / DELETE (Read & Write)", Type: "checkbox", Section: "access",
				Help: "DML is rejected unless this is enabled. DDL is always rejected. allow_writes is the shared read-only/read-write policy.",
			},
			{Key: "max_rows", Label: "Max rows", Type: "number", Section: "access", Default: float64(1000), Help: "Row cap applied to read queries."},
		},
	}
}
