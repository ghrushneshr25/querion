package postgres

import (
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/version"
)

const tunnelDocumentDefault = "AWS-StartPortForwardingSessionToRemoteHost"

func integrationInfo() models.Integration {
	return models.Integration{
		ID:                  IntegrationID,
		Name:                "PostgreSQL",
		Category:            models.CategoryDatabase,
		Provider:            "postgres",
		Version:             version.Version,
		Description:         "PostgreSQL and Aurora PostgreSQL schema, SQL policy, and query execution",
		Capabilities:        []string{"schema.read", "sql.query.read", "sql.query.write"},
		ConfigSchema:        commonconfig.SchemaVersion,
		SupportsConnections: true,
		DefaultProfile: models.Metadata{
			"name": "",
			"connection": map[string]any{
				"engine":      "postgres",
				"host":        "127.0.0.1",
				"port":        float64(5432),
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
			{
				ID:            "transport",
				Title:         "SSM tunnel",
				OptionalGroup: "aws",
				OptionalCheck: "aws.ssm_tunnel",
				ToggleLabel:   "Use AWS SSM port forwarding",
				ToggleHelp:    "Requires the AWS CLI and Session Manager plugin on this machine.",
			},
		},
		Fields: []models.FieldSchema{
			{Key: "name", Label: "Name", Type: "text", Section: "connection", Placeholder: "production", Required: true},
			{Key: "connection.host", Label: "Host", Type: "text", Section: "connection", Placeholder: "127.0.0.1", Required: true},
			{Key: "connection.port", Label: "Port", Type: "number", Section: "connection", Placeholder: "5432", Required: true},
			{Key: "connection.database", Label: "Database", Type: "text", Section: "connection", Required: true},
			{
				Key: "connection.user", Label: "User", Type: "text", Section: "connection",
				Help:            "Database user; omitted for Secrets Manager profiles.",
				VisibleWhen:     models.When("credentials.provider", "not_equals", "aws_secrets_manager"),
				ClearWhenHidden: true,
			},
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
			},
			{
				Key: "connection.sslrootcert", Label: "CA source / bundle", Type: "text", Section: "connection",
				Placeholder: "system, aws-rds, or /path/to/ca.pem", Default: "system",
				Help: "Use system roots, aws-rds for the embedded AWS RDS bundle, or a PEM file path.",
			},
			{Key: "connection.sslcert", Label: "Client cert", Type: "text", Section: "connection"},
			{Key: "connection.sslkey", Label: "Client key", Type: "text", Section: "connection"},

			{
				Key: "credentials.provider", Label: "Credential provider", Type: "select", Section: "authentication",
				Default: "inline",
				Options: []models.FieldOption{
					{Value: "inline", Label: "Inline / environment"},
					{Value: "aws_secrets_manager", Label: "AWS Secrets Manager"},
					{Value: "aws_iam", Label: "AWS IAM"},
				},
			},
			{
				Key: "credentials.password", Label: "Raw password", Type: "secret", Section: "authentication",
				Secret: true, EnvRef: true, EnvPlaceholder: "PGPASSWORD or ${PGPASSWORD}",
				Help:            "Prefer an environment reference over storing a raw password.",
				VisibleWhen:     models.When("credentials.provider", "in", []string{"inline"}),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.secret_id", Label: "Secret ID or ARN", Type: "text", Section: "authentication",
				VisibleWhen:     models.When("credentials.provider", "equals", "aws_secrets_manager"),
				RequiredWhen:    models.When("credentials.provider", "equals", "aws_secrets_manager"),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.username_field", Label: "Username field", Type: "text", Section: "authentication",
				Default: "username", VisibleWhen: models.When("credentials.provider", "equals", "aws_secrets_manager"),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.password_field", Label: "Password field", Type: "text", Section: "authentication",
				Default: "password", VisibleWhen: models.When("credentials.provider", "equals", "aws_secrets_manager"),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.version_stage", Label: "Version stage", Type: "text", Section: "authentication",
				Default: "AWSCURRENT", VisibleWhen: models.When("credentials.provider", "equals", "aws_secrets_manager"),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.profile", Label: "AWS profile", Type: "text", Section: "authentication",
				VisibleWhen:     models.When("credentials.provider", "in", []string{"aws_secrets_manager", "aws_iam"}),
				ClearWhenHidden: true,
			},
			{
				Key: "credentials.region", Label: "AWS region", Type: "text", Section: "authentication",
				VisibleWhen:     models.When("credentials.provider", "in", []string{"aws_secrets_manager", "aws_iam"}),
				ClearWhenHidden: true,
			},

			{
				Key: "allow_writes", Label: "Allow INSERT / UPDATE / DELETE (Read & Write)", Type: "checkbox", Section: "access",
				Help: "DML is rejected unless this is enabled. DDL is always rejected. allow_writes is the shared read-only/read-write policy.",
			},
			{Key: "max_rows", Label: "Max rows", Type: "number", Section: "access", Default: float64(1000), Help: "Row cap applied to read queries."},

			{Key: "aws.profile", Label: "AWS profile", Type: "text", Section: "transport", Required: true},
			{Key: "aws.region", Label: "AWS region", Type: "text", Section: "transport"},
			{Key: "aws.ssm_tunnel.target", Label: "Target", Type: "text", Section: "transport", Placeholder: "i-0123456789abcdef0", Required: true},
			{Key: "aws.ssm_tunnel.document_name", Label: "SSM document", Type: "text", Section: "transport", Default: tunnelDocumentDefault},
			{Key: "aws.ssm_tunnel.parameters.host", Label: "Remote host", Type: "text", Section: "transport", Transform: "ssm_param", Required: true},
			{Key: "aws.ssm_tunnel.parameters.portNumber", Label: "Remote port", Type: "text", Section: "transport", Transform: "ssm_param", Default: "5432"},
			{Key: "aws.ssm_tunnel.parameters.localPortNumber", Label: "Local port", Type: "text", Section: "transport", Transform: "ssm_param", Placeholder: "ephemeral", Help: "Must match the connection port when both are set."},
			{
				Key: "connection.allow_insecure_tunnel_tls", Label: "Allow insecure tunnel TLS", Type: "checkbox", Section: "transport",
				Help: "Only for trusted local use when sslmode cannot verify through the tunnel.",
			},
		},
	}
}
