package config

import "github.com/ghrushneshr25/querion/internal/common/registry"

// CredentialProfile maps a config profile to registry.CredentialProfile.
func CredentialProfile(p *Profile) registry.CredentialProfile {
	return registry.CredentialProfile{
		ProfileName:    p.Name,
		ConnectionUser: p.Connection.User,
		Provider:       p.Credentials.Provider,
		Password:       p.Credentials.Password,
		SecretID:       p.Credentials.SecretID,
		AWSProfile:     p.SecretsAWSProfile(),
		Region:         p.SecretsManagerRegion(),
		UsernameField:  p.Credentials.UsernameField,
		PasswordField:  p.Credentials.PasswordField,
		VersionStage:   p.Credentials.VersionStage,
		HasAWSBlock:    p.AWS != nil,
	}
}
