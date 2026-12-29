package awssecrets

import (
	"context"
	"fmt"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secretjson"
)

func init() {
	registry.RegisterCredential(&registry.CredentialPlugin{
		Name:     "aws_secrets_manager",
		Validate: validate,
		Resolve:  resolve,
	})
	registry.RegisterAuth(&registry.AuthPlugin{
		Name:         "aws_secrets_manager",
		Validate:     validateAuth,
		Authenticate: authenticate,
	})
}

func credential(spec registry.AuthSpec) registry.CredentialProfile {
	return registry.CredentialProfile{
		Provider:      "aws_secrets_manager",
		SecretID:      registry.StringOption(spec.Options, "secret_id"),
		AWSProfile:    registry.StringOption(spec.Options, "aws_profile"),
		Region:        registry.StringOption(spec.Options, "region"),
		UsernameField: registry.StringOption(spec.Options, "username_field"),
		PasswordField: registry.StringOption(spec.Options, "password_field"),
		VersionStage:  registry.StringOption(spec.Options, "version_stage"),
		HasAWSBlock:   registry.BoolOption(spec.Options, "has_aws_block"),
	}
}

func validateAuth(spec registry.AuthSpec) error {
	return validate(credential(spec))
}

func authenticate(ctx context.Context, spec registry.AuthSpec, fetch registry.SecretFetch) (registry.AuthMaterial, error) {
	out, err := resolve(ctx, credential(spec), fetch)
	return registry.AuthMaterial{User: out.User, Password: out.Password}, err
}

func validate(p registry.CredentialProfile) error {
	if p.SecretID == "" {
		return apperrors.New(apperrors.KindValidation, p.ProfileName, "credentials.secret_id is required for aws_secrets_manager")
	}
	if !p.HasAWSBlock {
		return apperrors.New(apperrors.KindValidation, p.ProfileName, "aws block is required when credentials.provider is aws_secrets_manager")
	}
	return nil
}

func resolve(ctx context.Context, p registry.CredentialProfile, fetch registry.SecretFetch) (registry.ResolvedCredential, error) {
	region := p.Region
	if region == "" {
		return registry.ResolvedCredential{}, apperrors.New(apperrors.KindCredentials, p.ProfileName, "could not determine Secrets Manager region; set credentials.region or aws.region")
	}
	raw, err := fetch(ctx, p.AWSProfile, region, p.SecretID, p.VersionStage)
	if err != nil {
		return registry.ResolvedCredential{}, apperrors.New(apperrors.KindCredentials, p.ProfileName, fmt.Sprintf("secrets manager: %v", err))
	}
	userField := p.UsernameField
	if userField == "" {
		userField = "username"
	}
	passField := p.PasswordField
	if passField == "" {
		passField = "password"
	}
	user, pass, err := secretjson.UsernamePassword(raw, userField, passField)
	if err != nil {
		return registry.ResolvedCredential{}, apperrors.New(apperrors.KindCredentials, p.ProfileName, err.Error())
	}
	if pass == "" {
		return registry.ResolvedCredential{}, apperrors.New(apperrors.KindCredentials, p.ProfileName, "secret password field is empty")
	}
	return registry.ResolvedCredential{User: user, Password: pass}, nil
}
