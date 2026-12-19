// Package aws describes the AWS cloud integration. Its subpackages provide
// authentication strategies, Secrets Manager resolution, and SSM transport
// plugins; this package registers their shared integration metadata.
package aws

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/version"
)

// IntegrationID is the stable integration identifier for AWS cloud services.
const IntegrationID = "aws"

var integrationCapabilities = []capabilities.Descriptor{
	{ID: "auth.aws_iam", Name: "RDS IAM authentication", Description: "Generate RDS IAM auth tokens", IntegrationID: IntegrationID, Category: "cloud", DefaultAvailable: true},
	{ID: "auth.aws_secrets_manager", Name: "Secrets Manager credentials", Description: "Resolve database credentials from AWS Secrets Manager", IntegrationID: IntegrationID, Category: "cloud", DefaultAvailable: true},
	{ID: "transport.ssm", Name: "SSM port forwarding", Description: "Reach private endpoints through AWS SSM port forwarding", IntegrationID: IntegrationID, Category: "cloud", DefaultAvailable: true},
}

func init() {
	for _, desc := range integrationCapabilities {
		capabilities.RegisterDefault(desc)
	}
	registry.RegisterIntegration(&contracts.BaseProvider{
		Info: models.Integration{
			ID:                  IntegrationID,
			Name:                "Amazon Web Services",
			Category:            models.CategoryCloud,
			Provider:            "aws",
			Version:             version.Version,
			Description:         "AWS IAM auth, Secrets Manager credentials, and SSM port-forward transport",
			Capabilities:        []string{"auth.aws_iam", "auth.aws_secrets_manager", "transport.ssm"},
			ConfigSchema:        commonconfig.SchemaVersion,
			SupportsConnections: false,
		},
		CapabilityList: integrationCapabilities,
		ValidateFn: func(_ context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
			return nil
		},
	})
}
