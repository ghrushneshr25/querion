package secrets

import (
	"context"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/nexus"
)

type Resolver struct {
	sm SecretsManagerAPI
}

// Fetch exposes the secret backend to authentication plugins without making
// them depend on this package.
func (r *Resolver) Fetch() registry.SecretFetch { return r.sm.GetSecretString }

func NewResolver(sm SecretsManagerAPI) *Resolver {
	if sm == nil {
		if resolved, err := nexus.Get(SecretsManagerContract); err == nil && resolved != nil {
			sm = resolved
		} else {
			sm = DefaultSecretsManager{}
		}
	}
	return &Resolver{sm: sm}
}

func (r *Resolver) Resolve(ctx context.Context, p *config.Profile) (*registry.ResolvedCredential, error) {
	plug, err := registry.Credential(p.Credentials.Provider)
	if err != nil {
		return nil, apperrors.New(apperrors.KindValidation, p.Name, err.Error())
	}
	out, err := plug.Resolve(ctx, config.CredentialProfile(p), r.sm.GetSecretString)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
