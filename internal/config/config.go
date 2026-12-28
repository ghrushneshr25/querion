package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
	osconfig "github.com/ghrushneshr25/querion/internal/integrations/search/opensearch/config"
)

// EngineOpenSearch selects the OpenSearch HTTP/JSON adapter instead of a SQL
// engine plugin.
const EngineOpenSearch = "opensearch"

const (
	DeploymentSelfManaged   = osconfig.DeploymentSelfManaged
	DeploymentAWSService    = osconfig.DeploymentAWSService
	DeploymentAWSServerless = osconfig.DeploymentAWSServerless

	AuthTypeNone   = osconfig.AuthTypeNone
	AuthTypeBasic  = osconfig.AuthTypeBasic
	AuthTypeAPIKey = osconfig.AuthTypeAPIKey
	AuthTypeSigV4  = osconfig.AuthTypeSigV4
)

type Config struct {
	Profiles []Profile `json:"profiles"`
}

type Profile struct {
	// ID is the immutable identity of a connection. It is assigned when the
	// profile is first written and is never derived from the mutable Name.
	ID          string      `json:"id,omitempty"`
	Name        string      `json:"name"`
	Connection  Connection  `json:"connection"`
	Credentials Credentials `json:"credentials"`
	AWS         *AWSConfig  `json:"aws,omitempty"`
	AllowWrites bool        `json:"allow_writes"`
	MaxRows     int         `json:"max_rows"`
}

type Connection struct {
	Engine   string `json:"engine,omitempty"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	// Reject if password set (legacy).
	Password string `json:"password,omitempty"`

	// TLS/SSL options for the database connection.
	// For postgres: disable, allow, prefer, require, verify-ca, verify-full.
	// Default is "verify-full" (certificate and hostname verification). Set
	// "require" or "disable" explicitly to skip verification.
	SSLMode     string `json:"sslmode,omitempty"`
	SSLRootCert string `json:"sslrootcert,omitempty"`
	SSLCert     string `json:"sslcert,omitempty"`
	SSLKey      string `json:"sslkey,omitempty"`

	AllowInsecureTunnelTLS bool `json:"allow_insecure_tunnel_tls,omitempty"`

	// OpenSearch connection settings.
	Endpoint                 string `json:"endpoint,omitempty"`
	DeploymentType           string `json:"deployment_type,omitempty"`
	AuthType                 string `json:"auth_type,omitempty"`
	RequestTimeoutSeconds    int    `json:"request_timeout_seconds,omitempty"`
	ConnectionTimeoutSeconds int    `json:"connection_timeout_seconds,omitempty"`
	TLSInsecureSkipVerify    bool   `json:"tls_insecure_skip_verify,omitempty"`
}

type Credentials struct {
	Provider string `json:"provider"`

	Password string `json:"password,omitempty"`
	APIKey   string `json:"api_key,omitempty"`

	SecretID      string `json:"secret_id,omitempty"`
	Profile       string `json:"profile,omitempty"`
	Region        string `json:"region,omitempty"`
	UsernameField string `json:"username_field,omitempty"`
	PasswordField string `json:"password_field,omitempty"`
	VersionStage  string `json:"version_stage,omitempty"`
}

type AWSConfig struct {
	Profile   string     `json:"profile"`
	Region    string     `json:"region,omitempty"`
	SSMTunnel *SSMTunnel `json:"ssm_tunnel,omitempty"`
}

type SSMTunnel struct {
	Target       string                 `json:"target"`
	DocumentName string                 `json:"document_name"`
	Parameters   map[string]interface{} `json:"parameters"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Normalize applies defaults shared by file loading, the store, and import.
func (c *Config) Normalize() {
	for i := range c.Profiles {
		p := &c.Profiles[i]
		if p.MaxRows <= 0 {
			p.MaxRows = 1000
		}
		if p.Connection.SSLMode == "" {
			p.Connection.SSLMode = "verify-full"
		}
		if p.Credentials.UsernameField == "" {
			p.Credentials.UsernameField = "username"
		}
		if p.Credentials.PasswordField == "" {
			p.Credentials.PasswordField = "password"
		}
		if p.Credentials.VersionStage == "" {
			p.Credentials.VersionStage = "AWSCURRENT"
		}
		if p.AWS != nil && p.AWS.SSMTunnel != nil && p.AWS.SSMTunnel.DocumentName == "" {
			p.AWS.SSMTunnel.DocumentName = ssmparams.DefaultDocument
		}
		if p.IsOpenSearch() {
			settings := p.OpenSearchSettings()
			settings.Normalize()
			p.ApplyOpenSearchSettings(settings)
			if p.Credentials.Provider == "" {
				p.Credentials.Provider = "inline"
			}
		}
	}
}

func (c *Config) Validate() error {
	return c.validate(false)
}

// ValidateAllowEmpty validates a store that may legitimately have no profiles.
func (c *Config) ValidateAllowEmpty() error {
	return c.validate(true)
}

func (c *Config) validate(allowEmpty bool) error {
	if len(c.Profiles) == 0 && !allowEmpty {
		return fmt.Errorf("config: at least one profile is required")
	}
	names := make(map[string]struct{}, len(c.Profiles))
	ids := make(map[string]struct{}, len(c.Profiles))
	for i := range c.Profiles {
		p := &c.Profiles[i]
		if err := validateProfile(p); err != nil {
			return err
		}
		if p.Name == "" {
			return fmt.Errorf("profile[%d]: name is required", i)
		}
		if strings.ContainsAny(p.Name, "\x00\r\n\t") {
			return fmt.Errorf("profile[%d]: name contains control characters", i)
		}
		if _, ok := names[p.Name]; ok {
			return fmt.Errorf("profile %q: duplicate name", p.Name)
		}
		names[p.Name] = struct{}{}
		if p.ID != "" {
			if strings.ContainsAny(p.ID, "\x00\r\n\t:") {
				return fmt.Errorf("profile %q: id contains invalid characters", p.Name)
			}
			if _, ok := ids[p.ID]; ok {
				return fmt.Errorf("profile %q: duplicate id", p.Name)
			}
			ids[p.ID] = struct{}{}
		}
	}
	return nil
}

func (p *Profile) EngineName() string {
	if p.Connection.Engine != "" {
		return p.Connection.Engine
	}
	return "postgres"
}

func (p *Profile) IsOpenSearch() bool {
	return strings.EqualFold(p.EngineName(), EngineOpenSearch)
}

// WritesAllowed reports whether the effective connection policy permits
// mutations. allow_writes is the shared permission for SQL and OpenSearch.
func (p *Profile) WritesAllowed() bool { return p.AllowWrites }

func (p *Profile) OpenSearchSettings() osconfig.Settings {
	s := osconfig.Settings{
		Endpoint:                 p.Connection.Endpoint,
		DeploymentType:           p.Connection.DeploymentType,
		AuthType:                 p.Connection.AuthType,
		User:                     p.Connection.User,
		Password:                 p.Credentials.Password,
		APIKey:                   p.Credentials.APIKey,
		AWSProfile:               p.Credentials.Profile,
		Region:                   p.Credentials.Region,
		RequestTimeoutSeconds:    p.Connection.RequestTimeoutSeconds,
		ConnectionTimeoutSeconds: p.Connection.ConnectionTimeoutSeconds,
		TLSInsecureSkipVerify:    p.Connection.TLSInsecureSkipVerify,
	}
	if p.AWS != nil {
		s.AWSProfile = p.AWS.Profile
		s.AWSRegion = p.AWS.Region
	}
	if s.Region == "" {
		s.Region = s.AWSRegion
	}
	return s
}

func (p *Profile) ApplyOpenSearchSettings(s osconfig.Settings) {
	p.Connection.Endpoint = s.Endpoint
	p.Connection.DeploymentType = s.DeploymentType
	p.Connection.AuthType = s.AuthType
	p.Connection.User = s.User
	p.Credentials.Password = s.Password
	p.Credentials.APIKey = s.APIKey
	p.Connection.RequestTimeoutSeconds = s.RequestTimeoutSeconds
	p.Connection.ConnectionTimeoutSeconds = s.ConnectionTimeoutSeconds
	p.Connection.TLSInsecureSkipVerify = s.TLSInsecureSkipVerify
}

func validateOpenSearchProfile(p *Profile) error {
	s := p.OpenSearchSettings()
	if p.AWS != nil {
		if s.AWSProfile == "" && p.AWS.Profile != "" {
			s.AWSProfile = p.AWS.Profile
		}
		if s.AWSRegion == "" {
			s.AWSRegion = p.AWS.Region
		}
	}
	return s.Validate(p.Name)
}

func validateProfile(p *Profile) error {
	if p.IsOpenSearch() {
		return validateOpenSearchProfile(p)
	}
	if p.Connection.Password != "" {
		return fmt.Errorf("profile %q: connection.password is not allowed; use credentials", p.Name)
	}
	if p.Connection.Database == "" {
		return fmt.Errorf("profile %q: connection.database is required", p.Name)
	}
	if p.Credentials.Provider == "" {
		return fmt.Errorf("profile %q: credentials is required", p.Name)
	}
	if _, err := registry.Engine(p.EngineName()); err != nil {
		return fmt.Errorf("profile %q: %w", p.Name, err)
	}
	plug, err := registry.Credential(p.Credentials.Provider)
	if err != nil {
		return fmt.Errorf("profile %q: %w", p.Name, err)
	}
	if plug.Validate != nil {
		if err := plug.Validate(CredentialProfile(p)); err != nil {
			return err
		}
	}
	if p.AWS != nil {
		if p.AWS.Profile == "" {
			return fmt.Errorf("profile %q: aws.profile is required when aws block is present", p.Name)
		}
		if p.AWS.SSMTunnel != nil {
			if err := validateSSMPorts(p); err != nil {
				return err
			}
			if !VerifiesTLS(p.Connection.SSLMode) && !p.Connection.AllowInsecureTunnelTLS {
				return fmt.Errorf("profile %q: sslmode %q cannot verify the database certificate through a tunnel; set connection.allow_insecure_tunnel_tls to true (TUI: Insecure tunnel TLS) only for trusted local use", p.Name, p.Connection.SSLMode)
			}
		}
	}
	return nil
}

func VerifiesTLS(mode string) bool {
	return mode == "verify-ca" || mode == "verify-full"
}

func validateSSMPorts(p *Profile) error {
	t := p.AWS.SSMTunnel
	if t.Target == "" {
		return fmt.Errorf("profile %q: aws.ssm_tunnel.target is required", p.Name)
	}
	if t.Parameters == nil {
		return fmt.Errorf("profile %q: aws.ssm_tunnel.parameters is required", p.Name)
	}
	localPort := ssmparams.Scalar(t.Parameters, ssmparams.LocalPortParameter)
	if localPort != "" && p.Connection.Port != 0 {
		if fmt.Sprint(p.Connection.Port) != localPort {
			return fmt.Errorf("profile %q: connection.port %d does not match aws.ssm_tunnel.parameters.localPortNumber %s", p.Name, p.Connection.Port, localPort)
		}
	}
	return nil
}

func (c *Config) ProfileByName(name string) (*Profile, bool) {
	for i := range c.Profiles {
		if c.Profiles[i].Name == name {
			return &c.Profiles[i], true
		}
	}
	return nil, false
}

func (c *Config) ProfileByID(id string) (*Profile, bool) {
	if id == "" {
		return nil, false
	}
	for i := range c.Profiles {
		if c.Profiles[i].ID == id {
			return &c.Profiles[i], true
		}
	}
	return nil, false
}

// NewProfileID returns a new opaque connection identity. IDs are generated once
// and persisted; they are never derived from mutable profile fields.
func NewProfileID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate profile id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// ProfileFingerprint returns a stable hash of a normalized profile. The
// immutable ID is excluded because it is not user-editable.
func ProfileFingerprint(p Profile) (string, error) {
	cfg := &Config{Profiles: []Profile{p}}
	cfg.Normalize()
	cfg.Profiles[0].ID = ""
	body, err := json.Marshal(cfg.Profiles[0])
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func (c *Config) ResolveProfileName(name string) (string, error) {
	if name != "" {
		if _, ok := c.ProfileByName(name); !ok {
			return "", fmt.Errorf("unknown profile %q", name)
		}
		return name, nil
	}
	if len(c.Profiles) == 1 {
		return c.Profiles[0].Name, nil
	}
	return "", fmt.Errorf("profile is required when multiple profiles are configured")
}

func (p *Profile) SecretsManagerRegion() string {
	if p.Credentials.Region != "" {
		return p.Credentials.Region
	}
	if arnRegion := regionFromARN(p.Credentials.SecretID); arnRegion != "" {
		return arnRegion
	}
	if p.AWS != nil {
		return p.AWS.Region
	}
	return ""
}

func regionFromARN(arn string) string {
	if !strings.HasPrefix(arn, "arn:") {
		return ""
	}
	parts := strings.Split(arn, ":")
	if len(parts) < 4 {
		return ""
	}
	return parts[3]
}

func (p *Profile) SecretsAWSProfile() string {
	if p.Credentials.Profile != "" {
		return p.Credentials.Profile
	}
	if p.AWS != nil {
		return p.AWS.Profile
	}
	return ""
}

// AWSProfileNames returns the named AWS profiles this connection profile
// depends on. Profiles using the default AWS credential chain map to
// "default".
func (p *Profile) AWSProfileNames() []string {
	if p == nil {
		return nil
	}
	refs := map[string]struct{}{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			name = "default"
		}
		refs[name] = struct{}{}
	}
	usesAWS := false
	if p.AWS != nil {
		usesAWS = true
		add(p.AWS.Profile)
	}
	if strings.TrimSpace(p.Credentials.Profile) != "" {
		usesAWS = true
		add(p.Credentials.Profile)
	}
	switch p.Credentials.Provider {
	case "aws_secrets_manager", "aws_iam":
		usesAWS = true
	}
	if p.IsOpenSearch() && strings.EqualFold(p.Connection.AuthType, AuthTypeSigV4) {
		usesAWS = true
	}
	if !usesAWS {
		return nil
	}
	if len(refs) == 0 {
		add("")
	}
	out := make([]string, 0, len(refs))
	for name := range refs {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
