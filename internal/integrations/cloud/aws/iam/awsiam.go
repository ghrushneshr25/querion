package awsiam

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/config"
	rdsauth "github.com/aws/aws-sdk-go-v2/feature/rds/auth"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func init() {
	registry.RegisterCredential(&registry.CredentialPlugin{
		Name:     "aws_iam",
		Validate: validate,
		Resolve: func(context.Context, registry.CredentialProfile, registry.SecretFetch) (registry.ResolvedCredential, error) {
			return registry.ResolvedCredential{}, fmt.Errorf("aws_iam authentication requires a transport endpoint")
		},
	})
	registry.RegisterAuth(&registry.AuthPlugin{
		Name:         "aws_iam",
		Validate:     validateAuth,
		Authenticate: authenticate,
	})
}

func validate(p registry.CredentialProfile) error {
	if p.ConnectionUser == "" {
		return apperrors.New(apperrors.KindValidation, p.ProfileName, "connection.user is required for aws_iam")
	}
	if p.Region == "" {
		return apperrors.New(apperrors.KindValidation, p.ProfileName, "credentials.region is required for aws_iam")
	}
	return nil
}

func validateAuth(spec registry.AuthSpec) error {
	if registry.StringOption(spec.Options, "user") == "" {
		return fmt.Errorf("connection.user is required for aws_iam")
	}
	if registry.StringOption(spec.Options, "region") == "" {
		return fmt.Errorf("credentials.region is required for aws_iam")
	}
	return nil
}

func authenticate(ctx context.Context, spec registry.AuthSpec, _ registry.SecretFetch) (registry.AuthMaterial, error) {
	user := registry.StringOption(spec.Options, "user")
	region := registry.StringOption(spec.Options, "region")
	host := registry.StringOption(spec.Options, "host")
	port := registry.IntOption(spec.Options, "port")
	profile := registry.StringOption(spec.Options, "profile")
	if host == "" {
		return registry.AuthMaterial{}, fmt.Errorf("aws_iam requires the database endpoint host")
	}
	endpoint := host
	if port != 0 && port != 5432 {
		endpoint = fmt.Sprintf("%s:%d", host, port)
	}
	opts := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return registry.AuthMaterial{}, fmt.Errorf("load AWS config: %w", err)
	}
	token, err := rdsauth.BuildAuthToken(ctx, endpoint, region, user, cfg.Credentials)
	if err != nil {
		return registry.AuthMaterial{}, fmt.Errorf("build IAM database token: %w", err)
	}
	return registry.AuthMaterial{User: user, Password: token}, nil
}
