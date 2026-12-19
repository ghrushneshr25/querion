package manifest

import (
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/version"
)

func integrationInfo() models.Integration {
	awsVisible := models.WhenAny(
		models.Condition("connection.auth_type", "equals", "aws_sigv4"),
		models.Condition("connection.deployment_type", "in", []string{"aws_service", "aws_serverless"}),
	)
	return models.Integration{
		ID:                  IntegrationID,
		Name:                "OpenSearch",
		Category:            models.CategorySearch,
		Provider:            "opensearch",
		Version:             version.Version,
		Description:         "OpenSearch Query DSL, document, index, cluster, snapshot, and plugin-gated operations",
		Capabilities:        capabilityIDs(descriptors),
		ConfigSchema:        commonconfig.SchemaVersion,
		SupportsConnections: true,
		DefaultProfile: models.Metadata{
			"name": "",
			"connection": map[string]any{
				"engine":                     "opensearch",
				"endpoint":                   "https://localhost:9200",
				"deployment_type":            "self_managed",
				"auth_type":                  "none",
				"request_timeout_seconds":    float64(30),
				"connection_timeout_seconds": float64(10),
				"tls_insecure_skip_verify":   false,
				"sslrootcert":                "system",
			},
			"credentials": map[string]any{
				"provider": "inline",
				"password": "",
				"api_key":  "",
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
			{Key: "name", Label: "Name", Type: "text", Section: "connection", Placeholder: "logs", Required: true},
			{
				Key: "connection.endpoint", Label: "Endpoint URL", Type: "text", Section: "connection",
				Placeholder: "https://localhost:9200", Required: true,
				Help: "Full http(s) OpenSearch endpoint URL.",
			},
			{
				Key: "connection.deployment_type", Label: "Deployment type", Type: "select", Section: "connection",
				Default: "self_managed",
				Options: []models.FieldOption{
					{Value: "self_managed", Label: "Self-managed"},
					{Value: "aws_service", Label: "AWS OpenSearch Service"},
					{Value: "aws_serverless", Label: "AWS OpenSearch Serverless"},
				},
			},
			{
				Key: "connection.request_timeout_seconds", Label: "Request timeout (seconds)", Type: "number",
				Section: "connection", Default: float64(30),
			},
			{
				Key: "connection.connection_timeout_seconds", Label: "Connection timeout (seconds)", Type: "number",
				Section: "connection", Default: float64(10),
			},
			{
				Key: "connection.sslrootcert", Label: "CA source / bundle", Type: "text", Section: "connection",
				Placeholder: "system or /path/to/ca.pem", Default: "system",
				Help: "Use system roots, aws-rds, or a PEM file path.",
			},
			{Key: "connection.sslcert", Label: "Client cert", Type: "text", Section: "connection"},
			{Key: "connection.sslkey", Label: "Client key", Type: "text", Section: "connection"},
			{
				Key: "connection.tls_insecure_skip_verify", Label: "Skip TLS certificate verification", Type: "checkbox",
				Section: "connection", Help: "Only for local development or trusted networks.",
			},

			{
				Key: "connection.auth_type", Label: "Authentication type", Type: "select", Section: "authentication",
				Default: "none",
				Options: []models.FieldOption{
					{Value: "none", Label: "None"},
					{Value: "basic", Label: "Basic auth"},
					{Value: "api_key", Label: "API key"},
					{Value: "aws_sigv4", Label: "AWS SigV4"},
				},
			},
			{
				Key: "connection.user", Label: "Username", Type: "text", Section: "authentication",
				VisibleWhen:  models.When("connection.auth_type", "equals", "basic"),
				RequiredWhen: models.When("connection.auth_type", "equals", "basic"),
			},
			{
				Key: "credentials.password", Label: "Raw password", Type: "secret", Section: "authentication",
				Secret: true, EnvRef: true, EnvPlaceholder: "OPENSEARCH_PASSWORD or ${OPENSEARCH_PASSWORD}",
				Help:            "Prefer an environment reference over storing a raw password.",
				VisibleWhen:     models.When("connection.auth_type", "equals", "basic"),
				RequiredWhen:    models.When("connection.auth_type", "equals", "basic"),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.api_key", Label: "API key", Type: "secret", Section: "authentication",
				Secret: true, EnvRef: true, EnvPlaceholder: "OPENSEARCH_API_KEY or ${OPENSEARCH_API_KEY}",
				Help:            "Stored encrypted in the connection store; never returned by APIs.",
				VisibleWhen:     models.When("connection.auth_type", "equals", "api_key"),
				RequiredWhen:    models.When("connection.auth_type", "equals", "api_key"),
				ClearWhenHidden: true,
			},
			{
				Key: "aws.profile", Label: "AWS profile", Type: "text", Section: "authentication",
				Help:        "Optional shared profile; the default AWS credential chain is used when empty.",
				VisibleWhen: awsVisible, ClearWhenHidden: true,
			},
			{
				Key: "aws.region", Label: "AWS region", Type: "text", Section: "authentication",
				VisibleWhen:     awsVisible,
				RequiredWhen:    models.When("connection.auth_type", "equals", "aws_sigv4"),
				ClearWhenHidden: true,
			},

			{
				Key: "allow_writes", Label: "Connection access", Type: "select", Section: "access",
				ValueType: "boolean", Default: false,
				Options: []models.FieldOption{
					{Value: "false", Label: "Read Only — block mutations"},
					{Value: "true", Label: "Read & Write — allow mutations"},
				},
				Help: "allow_writes is the shared read-only/read-write policy. Mutations are blocked before any OpenSearch request when read-only.",
			},
		},
	}
}
