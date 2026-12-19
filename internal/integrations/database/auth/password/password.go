package password

import (
	"context"
	"os"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func init() {
	registry.RegisterCredential(&registry.CredentialPlugin{
		Name:     "inline",
		Validate: validate,
		Resolve:  resolve,
	})
	registry.RegisterAuth(&registry.AuthPlugin{
		Name:     "password",
		Validate: validateAuth,
		Authenticate: func(ctx context.Context, spec registry.AuthSpec, _ registry.SecretFetch) (registry.AuthMaterial, error) {
			out, err := resolve(ctx, credential(spec), nil)
			return registry.AuthMaterial{User: out.User, Password: out.Password}, err
		},
	})
}

func credential(spec registry.AuthSpec) registry.CredentialProfile {
	return registry.CredentialProfile{
		Provider:       "inline",
		Password:       registry.StringOption(spec.Options, "password"),
		ConnectionUser: registry.StringOption(spec.Options, "user"),
	}
}

func validateAuth(spec registry.AuthSpec) error {
	return validate(credential(spec))
}

func validate(p registry.CredentialProfile) error {
	if p.Password == "" {
		return apperrors.New(apperrors.KindValidation, p.ProfileName, "credentials.password is required for inline provider")
	}
	return nil
}

func resolve(ctx context.Context, p registry.CredentialProfile, _ registry.SecretFetch) (registry.ResolvedCredential, error) {
	_ = ctx
	pass := os.ExpandEnv(p.Password)
	if pass == "" && p.Password != "" {
		return registry.ResolvedCredential{}, apperrors.New(apperrors.KindCredentials, p.ProfileName, "inline password resolved to empty string after env expansion")
	}
	return registry.ResolvedCredential{User: p.ConnectionUser, Password: pass}, nil
}
