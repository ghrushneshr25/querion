package registry

import (
	"context"
	"fmt"
	"sync"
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
