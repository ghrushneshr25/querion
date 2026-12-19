// Package config owns OpenSearch-specific connection configuration defaults and
// validation. The application config package keeps the persisted compatibility
// envelope and delegates provider-specific rules here.
package config

import (
	"fmt"
	"net/url"
	"strings"

	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
)

const (
	DeploymentSelfManaged   = "self_managed"
	DeploymentAWSService    = "aws_service"
	DeploymentAWSServerless = "aws_serverless"

	AuthTypeNone   = "none"
	AuthTypeBasic  = "basic"
	AuthTypeAPIKey = "api_key"
	AuthTypeSigV4  = "aws_sigv4"
)

// Settings is the OpenSearch-specific connection configuration.
type Settings struct {
	Endpoint                 string
	DeploymentType           string
	AuthType                 string
	User                     string
	Password                 string
	APIKey                   string
	AWSProfile               string
	AWSRegion                string
	Region                   string
	RequestTimeoutSeconds    int
	ConnectionTimeoutSeconds int
	TLSInsecureSkipVerify    bool
}

// Normalize applies OpenSearch defaults.
func (s *Settings) Normalize() {
	if s.DeploymentType == "" {
		s.DeploymentType = DeploymentSelfManaged
	}
	if s.AuthType == "" {
		s.AuthType = AuthTypeNone
	}
	if s.RequestTimeoutSeconds <= 0 {
		s.RequestTimeoutSeconds = 30
	}
	if s.ConnectionTimeoutSeconds <= 0 {
		s.ConnectionTimeoutSeconds = 10
	}
}

// Validate checks provider-specific OpenSearch configuration.
func (s Settings) Validate(profileName string) error {
	rawEndpoint := strings.TrimSpace(s.Endpoint)
	if rawEndpoint == "" {
		return fmt.Errorf("profile %q: connection.endpoint is required for OpenSearch", profileName)
	}
	u, err := url.Parse(rawEndpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("profile %q: connection.endpoint must be a valid http(s) URL", profileName)
	}
	if u.User != nil {
		return fmt.Errorf("profile %q: connection.endpoint must not embed credentials", profileName)
	}
	switch s.DeploymentType {
	case DeploymentSelfManaged, DeploymentAWSService, DeploymentAWSServerless:
	default:
		return fmt.Errorf("profile %q: connection.deployment_type must be self_managed, aws_service, or aws_serverless", profileName)
	}
	switch s.AuthType {
	case AuthTypeNone:
	case AuthTypeBasic:
		if strings.TrimSpace(s.User) == "" {
			return fmt.Errorf("profile %q: connection.user is required for basic authentication", profileName)
		}
		if strings.TrimSpace(s.Password) == "" {
			return fmt.Errorf("profile %q: credentials.password is required for basic authentication", profileName)
		}
	case AuthTypeAPIKey:
		if strings.TrimSpace(s.APIKey) == "" {
			return fmt.Errorf("profile %q: credentials.api_key is required for API key authentication", profileName)
		}
	case AuthTypeSigV4:
		region := s.Region
		if region == "" {
			region = s.AWSRegion
		}
		if region == "" {
			return fmt.Errorf("profile %q: aws.region or credentials.region is required for aws_sigv4 authentication", profileName)
		}
	default:
		return fmt.Errorf("profile %q: connection.auth_type must be none, basic, api_key, or aws_sigv4", profileName)
	}
	if s.RequestTimeoutSeconds < 0 || s.ConnectionTimeoutSeconds < 0 {
		return fmt.Errorf("profile %q: connection timeouts must be positive", profileName)
	}
	return nil
}

// ValidationIssues returns standardized validation issues for registry callers.
func (s Settings) ValidationIssues(profileName string) []commonconfig.ValidationIssue {
	if err := s.Validate(profileName); err != nil {
		return []commonconfig.ValidationIssue{{Field: "connection", Code: "invalid_opensearch_config", Message: err.Error()}}
	}
	return nil
}
