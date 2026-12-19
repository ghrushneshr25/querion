package secrets

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/awssm"
	"github.com/ghrushneshr25/nexus"
)

type SecretsManagerAPI interface {
	GetSecretString(ctx context.Context, profile, region, secretID, versionStage string) (string, error)
}

func SecretsManagerContract() nexus.Contract[SecretsManagerAPI] {
	return nexus.ContractOf[SecretsManagerAPI]()
}

type DefaultSecretsManager struct{}

func (DefaultSecretsManager) GetSecretString(ctx context.Context, profile, region, secretID, versionStage string) (string, error) {
	return awssm.GetSecretString(ctx, profile, region, secretID, versionStage)
}

func init() {
	nexus.MustDeclare(func() SecretsManagerAPI {
		return DefaultSecretsManager{}
	})
}
