package config

import (
	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

// AuthSpec exposes the authentication axis independently of the driver or
// transport. Cloud-specific details stay inside the plugin options.
func (p Profile) AuthSpec() registry.AuthSpec {
	switch p.Credentials.Provider {
	case "aws_iam":
		return registry.AuthSpec{
			Type: "aws_iam",
			Options: map[string]any{
				"user":    p.Connection.User,
				"profile": p.Credentials.Profile,
				"region":  p.Credentials.Region,
			},
		}
	case "aws_secrets_manager":
		opts := map[string]any{
			"secret_id":      p.Credentials.SecretID,
			"profile":        p.Credentials.Profile,
			"region":         p.SecretsManagerRegion(),
			"username_field": p.Credentials.UsernameField,
			"password_field": p.Credentials.PasswordField,
			"version_stage":  p.Credentials.VersionStage,
			"user":           p.Connection.User,
			"has_aws_block":  p.AWS != nil,
			"aws_profile":    "",
			"aws_region":     "",
		}
		if p.AWS != nil {
			opts["aws_profile"] = p.AWS.Profile
			opts["aws_region"] = p.AWS.Region
		}
		return registry.AuthSpec{Type: "aws_secrets_manager", Options: opts}
	case "inline", "":
		return registry.AuthSpec{
			Type: "password",
			Options: map[string]any{
				"password": p.Credentials.Password,
				"user":     p.Connection.User,
			},
		}
	default:
		return registry.AuthSpec{
			Type: p.Credentials.Provider,
			Options: map[string]any{
				"password": p.Credentials.Password,
				"user":     p.Connection.User,
			},
		}
	}
}

// TransportSpec exposes the transport axis independently of the database
// driver and authentication strategy.
func (p Profile) TransportSpec() registry.TransportSpec {
	if p.AWS != nil && p.AWS.SSMTunnel != nil {
		t := p.AWS.SSMTunnel
		opts := map[string]any{
			"target":        t.Target,
			"document_name": t.DocumentName,
			"parameters":    t.Parameters,
			"aws_profile":   p.AWS.Profile,
			"aws_region":    p.AWS.Region,
		}
		return registry.TransportSpec{Type: "aws_ssm", Options: opts}
	}
	return registry.TransportSpec{
		Type: "direct",
		Options: map[string]any{
			"host": p.Connection.Host,
			"port": p.Connection.Port,
		},
	}
}

func (p Profile) TLSConfig() (registry.TLSConfig, error) {
	rootPEM, err := certs.Resolve(p.Connection.SSLRootCert)
	if err != nil {
		return registry.TLSConfig{}, err
	}
	return registry.TLSConfig{
		Mode:        p.Connection.SSLMode,
		RootCertPEM: rootPEM,
		Cert:        p.Connection.SSLCert,
		Key:         p.Connection.SSLKey,
	}, nil
}
