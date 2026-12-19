package registry

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

var (
	mu          sync.RWMutex
	engines     = map[string]*EnginePlugin{}
	credentials = map[string]*CredentialPlugin{}
	tunnels     = map[string]*TunnelPlugin{}
)

// EnginePlugin connects to a database engine and provides schema + SQL policy behavior.
type EnginePlugin struct {
	Name        string
	DefaultPort int
	Connect     func(ctx context.Context, c ConnectParams) (Database, error)
	Dialect     Dialect
}

type ConnectParams struct {
	Profile        string
	Host           string
	Port           int
	Database       string
	User           string
	Password       string
	SSLMode        string
	SSLRootCert    string
	SSLRootCertPEM []byte
	SSLCert        string
	SSLKey         string
	TLSServerName  string
}

// Database is the minimal surface MCP tools need (engine-specific wrappers implement this).
type Database interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
	Ping(ctx context.Context) error
	Close()
}

// Rows is a row cursor for read queries.
type Rows interface {
	Next() bool
	ColumnNames() []string
	ScanRow() ([]any, error)
	Close()
	Err() error
}

// Dialect implements catalog introspection for an engine.
type Dialect interface {
	ListSchemas(ctx context.Context, db Database) ([]string, error)
	ListTables(ctx context.Context, db Database, schema string) ([]string, error)
	DescribeTable(ctx context.Context, db Database, schema, table string) ([]ColumnDesc, error)
	DefaultSchema() string
	CheckReadAllowed(profile string, allowWrites bool, sql string) error
	CheckWriteAllowed(profile string, allowWrites bool, sql string) error
}

// ColumnDesc matches tools.ColumnDesc for schema responses.
type ColumnDesc struct {
	Name       string
	DataType   string
	IsNullable bool
	IsPrimary  bool
}

// CredentialPlugin resolves credentials from a profile fragment.
type CredentialPlugin struct {
	Name     string
	Validate func(p CredentialProfile) error
	Resolve  func(ctx context.Context, p CredentialProfile, fetch SecretFetch) (ResolvedCredential, error)
}

// SecretFetch fetches a secret string (AWS SM today; injectable in tests).
type SecretFetch func(ctx context.Context, profile, region, secretID, versionStage string) (string, error)

// CredentialProfile is the credential slice of a profile (avoids import cycles).
type CredentialProfile struct {
	ProfileName    string
	ConnectionUser string
	Provider       string
	Password       string
	SecretID       string
	AWSProfile     string
	Region         string
	UsernameField  string
	PasswordField  string
	VersionStage   string
	HasAWSBlock    bool
}

type ResolvedCredential struct {
	User     string
	Password string
}

// TunnelPlugin establishes reachability (e.g. SSM port forward) before connect.
type TunnelPlugin struct {
	Name   string
	Active func(p TunnelProfile) bool
	Ensure func(ctx context.Context, p TunnelProfile, fixedConnPort int, run TunnelRunner) (localPort int, stop func() error, err error)
}

// AuthSpec is the database-agnostic authentication input. Options are owned
// by the named authentication plugin, not by a cloud provider.
type AuthSpec struct {
	Type    string
	Options map[string]any
}

type AuthMaterial struct {
	User       string
	Password   string
	Token      string
	ClientCert string
	ClientKey  string
	RootCA     string
}

type AuthPlugin struct {
	Name         string
	Validate     func(AuthSpec) error
	Authenticate func(ctx context.Context, spec AuthSpec, fetch SecretFetch) (AuthMaterial, error)
}

// TransportSpec is the database-agnostic transport input. A transport turns
// this into a reachable TCP or Unix endpoint.
type TransportSpec struct {
	Type    string
	Options map[string]any
}

type Endpoint struct {
	Network    string
	Host       string
	Port       int
	ServerName string
	RemoteHost string
	RemotePort int
	Stop       func() error
	// Done, when non-nil, is closed when the transport's forwarding process
	// exits or otherwise becomes unavailable.
	Done <-chan struct{}
}

type TransportPlugin struct {
	Name     string
	Validate func(TransportSpec) error
	Open     func(ctx context.Context, spec TransportSpec, run TunnelRunner) (Endpoint, error)
}

// TLSConfig is the transport security material passed to a driver.
type TLSConfig struct {
	Mode        string
	RootCert    string
	RootCertPEM []byte
	Cert        string
	Key         string
}

// TunnelRunner starts port-forward sessions used by transport plugins.
type TunnelRunner interface {
	Start(ctx context.Context, p TunnelProfile) (localPort int, stop func() error, err error)
}

// WatchedTunnelRunner is an optional extension for tunnel runners that can
// report when a started tunnel ends. TunnelRunner remains the minimal contract.
type WatchedTunnelRunner interface {
	StartWatch(ctx context.Context, p TunnelProfile) (localPort int, stop func() error, done <-chan struct{}, err error)
}

type TunnelProfile struct {
	ProfileName  string
	AWSProfile   string
	AWSRegion    string
	Target       string
	DocumentName string
	Parameters   map[string]interface{}
}

func RegisterEngine(p *EnginePlugin) {
	if p == nil || p.Name == "" || p.Connect == nil || p.Dialect == nil {
		panic("registry: invalid engine plugin")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, exists := engines[p.Name]; exists {
		panic("registry: duplicate engine " + p.Name)
	}
	engines[p.Name] = p
}

func RegisterCredential(p *CredentialPlugin) {
	if p == nil || p.Name == "" || p.Resolve == nil {
		panic("registry: invalid credential plugin")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, exists := credentials[p.Name]; exists {
		panic("registry: duplicate credential provider " + p.Name)
	}
	credentials[p.Name] = p
}

func RegisterTunnel(p *TunnelPlugin) {
	if p == nil || p.Name == "" || p.Active == nil || p.Ensure == nil {
		panic("registry: invalid tunnel plugin")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, exists := tunnels[p.Name]; exists {
		panic("registry: duplicate tunnel plugin " + p.Name)
	}
	tunnels[p.Name] = p
}

func Engine(name string) (*EnginePlugin, error) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := engines[name]
	if !ok {
		return nil, fmt.Errorf("unknown engine %q", name)
	}
	return p, nil
}

func Credential(name string) (*CredentialPlugin, error) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := credentials[name]
	if !ok {
		return nil, fmt.Errorf("unknown credentials.provider %q", name)
	}
	return p, nil
}

func ActiveTunnel(p TunnelProfile) *TunnelPlugin {
	mu.RLock()
	defer mu.RUnlock()
	for _, t := range tunnels {
		if t.Active(p) {
			return t
		}
	}
	return nil
}

var (
	authMu      sync.RWMutex
	authPlugins = map[string]*AuthPlugin{}
	transportMu sync.RWMutex
	transports  = map[string]*TransportPlugin{}
)

func RegisterAuth(p *AuthPlugin) {
	if p == nil || p.Name == "" || p.Authenticate == nil {
		panic("registry: invalid authentication plugin")
	}
	authMu.Lock()
	defer authMu.Unlock()
	if _, exists := authPlugins[p.Name]; exists {
		panic("registry: duplicate authentication plugin " + p.Name)
	}
	authPlugins[p.Name] = p
}

func Authenticate(ctx context.Context, spec AuthSpec, fetch SecretFetch) (AuthMaterial, error) {
	authMu.RLock()
	plug, ok := authPlugins[spec.Type]
	authMu.RUnlock()
	if !ok {
		return AuthMaterial{}, fmt.Errorf("unknown authentication strategy %q", spec.Type)
	}
	if plug.Validate != nil {
		if err := plug.Validate(spec); err != nil {
			return AuthMaterial{}, err
		}
	}
	return plug.Authenticate(ctx, spec, fetch)
}

func RegisterTransport(p *TransportPlugin) {
	if p == nil || p.Name == "" || p.Open == nil {
		panic("registry: invalid transport plugin")
	}
	transportMu.Lock()
	defer transportMu.Unlock()
	if _, exists := transports[p.Name]; exists {
		panic("registry: duplicate transport plugin " + p.Name)
	}
	transports[p.Name] = p
}

func OpenTransport(ctx context.Context, spec TransportSpec, run TunnelRunner) (Endpoint, error) {
	transportMu.RLock()
	plug, ok := transports[spec.Type]
	transportMu.RUnlock()
	if !ok {
		return Endpoint{}, fmt.Errorf("unknown transport %q", spec.Type)
	}
	if plug.Validate != nil {
		if err := plug.Validate(spec); err != nil {
			return Endpoint{}, err
		}
	}
	return plug.Open(ctx, spec, run)
}

// Option helpers keep plugin option maps explicit and defensive.
func StringOption(options map[string]any, key string) string {
	if options == nil {
		return ""
	}
	if v, ok := options[key].(string); ok {
		return v
	}
	return ""
}

func IntOption(options map[string]any, key string) int {
	if options == nil {
		return 0
	}
	switch v := options[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func BoolOption(options map[string]any, key string) bool {
	if options == nil {
		return false
	}
	v, _ := options[key].(bool)
	return v
}

func MapOption(options map[string]any, key string) map[string]any {
	if options == nil {
		return nil
	}
	v, _ := options[key].(map[string]any)
	return v
}

// ---------------------------------------------------------------------------
// Integration registry
// ---------------------------------------------------------------------------

// IntegrationRegistry is the centralized, provider-agnostic integration
// registry. Registration is deterministic (sorted metadata discovery) and
// duplicate IDs are rejected explicitly.
type IntegrationRegistry struct {
	integrationMu sync.RWMutex
	integrations  map[string]contracts.Provider
}

// NewIntegrationRegistry creates an isolated integration registry.
func NewIntegrationRegistry() *IntegrationRegistry {
	return &IntegrationRegistry{integrations: map[string]contracts.Provider{}}
}

// DefaultIntegrationRegistry is the process-wide registry used by Querion.
var DefaultIntegrationRegistry = NewIntegrationRegistry()

// Register adds a provider to the registry. A duplicate ID or invalid metadata
// panics explicitly so duplicate wiring cannot go unnoticed.
func (r *IntegrationRegistry) Register(p contracts.Provider) []error {
	if p == nil {
		panic("registry: nil integration provider")
	}
	info := p.Metadata()
	if !info.Valid() {
		panic("registry: invalid integration metadata for " + info.ID)
	}
	r.integrationMu.Lock()
	defer r.integrationMu.Unlock()
	if r.integrations == nil {
		r.integrations = map[string]contracts.Provider{}
	}
	if existing, ok := r.integrations[info.ID]; ok {
		if sameProviderMetadata(existing.Metadata(), info) {
			return nil
		}
		panic("registry: duplicate integration " + info.ID)
	}
	r.integrations[info.ID] = p
	// Keep the capability catalog synchronized with the provider metadata.
	for _, desc := range p.Capabilities() {
		if desc.IntegrationID == "" {
			desc.IntegrationID = info.ID
		}
		capabilities.Default.Register(desc)
	}
	// Provider metadata lists supported capability IDs as a quick overview.
	_ = p
	return nil
}

func sameProviderMetadata(a, b models.Integration) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Category == b.Category && a.Provider == b.Provider && a.Version == b.Version
}

// Integration resolves one provider by ID.
func (r *IntegrationRegistry) Integration(id string) (contracts.Provider, bool) {
	r.integrationMu.RLock()
	defer r.integrationMu.RUnlock()
	p, ok := r.integrations[id]
	return p, ok
}

// Integrations returns deterministic metadata for every registered provider.
func (r *IntegrationRegistry) Integrations() []models.Integration {
	r.integrationMu.RLock()
	defer r.integrationMu.RUnlock()
	out := make([]models.Integration, 0, len(r.integrations))
	for _, p := range r.integrations {
		out = append(out, p.Metadata())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// IntegrationsByCategory returns providers in a functional category sorted by ID.
func (r *IntegrationRegistry) IntegrationsByCategory(category models.Category) []models.Integration {
	all := r.Integrations()
	out := make([]models.Integration, 0)
	for _, info := range all {
		if info.Category == category {
			out = append(out, info)
		}
	}
	return out
}

// IntegrationsByProvider returns providers for a named provider sorted by ID.
func (r *IntegrationRegistry) IntegrationsByProvider(provider string) []models.Integration {
	all := r.Integrations()
	out := make([]models.Integration, 0)
	for _, info := range all {
		if info.Provider == provider {
			out = append(out, info)
		}
	}
	return out
}

// IntegrationCapabilities returns the static capability descriptors registered
// for an integration.
func (r *IntegrationRegistry) IntegrationCapabilities(integrationID string) []capabilities.Descriptor {
	return capabilities.Default.ByIntegration(integrationID)
}

// ValidateConfig resolves the provider and delegates configuration validation.
func (r *IntegrationRegistry) ValidateConfig(ctx context.Context, integrationID string, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
	p, ok := r.Integration(integrationID)
	if !ok {
		return []commonconfig.ValidationIssue{{Code: "unknown_integration", Message: "unknown integration " + integrationID}}
	}
	if cfg.IntegrationID == "" {
		cfg.IntegrationID = integrationID
	}
	commonconfig.NormalizeIntegrationConfig(&cfg)
	return p.ValidateConfig(ctx, cfg)
}

// Initialize resolves and initializes an integration provider.
func (r *IntegrationRegistry) Initialize(ctx context.Context, integrationID string, cfg models.IntegrationConfig) error {
	p, ok := r.Integration(integrationID)
	if !ok {
		return errors.New("registry: unknown integration " + integrationID)
	}
	if cfg.IntegrationID == "" {
		cfg.IntegrationID = integrationID
	}
	commonconfig.NormalizeIntegrationConfig(&cfg)
	return p.Initialize(ctx, cfg)
}

// RegisterIntegration registers a provider in the default integration registry.
func RegisterIntegration(p contracts.Provider) []error {
	return DefaultIntegrationRegistry.Register(p)
}

// Integration resolves one provider from the default registry.
func Integration(id string) (contracts.Provider, bool) {
	return DefaultIntegrationRegistry.Integration(id)
}

// Integrations returns all registered integration metadata.
func Integrations() []models.Integration {
	return DefaultIntegrationRegistry.Integrations()
}

// IntegrationsByCategory returns providers in a category from the default registry.
func IntegrationsByCategory(category models.Category) []models.Integration {
	return DefaultIntegrationRegistry.IntegrationsByCategory(category)
}

// IntegrationsByProvider returns providers for a provider from the default registry.
func IntegrationsByProvider(provider string) []models.Integration {
	return DefaultIntegrationRegistry.IntegrationsByProvider(provider)
}

// IntegrationCapabilities returns static capabilities for an integration.
func IntegrationCapabilities(integrationID string) []capabilities.Descriptor {
	return DefaultIntegrationRegistry.IntegrationCapabilities(integrationID)
}

// ValidateIntegrationConfig validates config through the default registry.
func ValidateIntegrationConfig(ctx context.Context, integrationID string, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
	return DefaultIntegrationRegistry.ValidateConfig(ctx, integrationID, cfg)
}

// InitializeIntegration initializes a provider through the default registry.
func InitializeIntegration(ctx context.Context, integrationID string, cfg models.IntegrationConfig) error {
	return DefaultIntegrationRegistry.Initialize(ctx, integrationID, cfg)
}

// ResetDefaultIntegrationsForTests clears the default integration registry and
// its capabilities. Intended only for isolate tests that register providers.
func ResetDefaultIntegrationsForTests() {
	DefaultIntegrationRegistry.integrationMu.Lock()
	DefaultIntegrationRegistry.integrations = map[string]contracts.Provider{}
	DefaultIntegrationRegistry.integrationMu.Unlock()
	capabilities.Default = capabilities.NewRegistry()
}
