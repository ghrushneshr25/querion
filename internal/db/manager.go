package db

import (
	"context"
	"strings"
	"sync"

	"github.com/ghrushneshr25/querion/internal/apperrors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/registry"
	"github.com/ghrushneshr25/querion/internal/secrets"
)

type Manager struct {
	mu         sync.RWMutex
	snapshot   *snapshot
	secrets    *secrets.Resolver
	tunnel     registry.TunnelRunner
	storeState string
	closed     bool
	lifeCtx    context.Context
	cancel     context.CancelFunc
}

type snapshot struct {
	cfg        *config.Config
	runtimes   map[string]*runtime
	generation int
}

type runtime struct {
	mu           sync.Mutex
	cond         *sync.Cond
	session      *Session
	tunnelStop   func() error
	initializing bool
	initErr      error
	attempt      uint64
}

func newRuntime() *runtime {
	rt := &runtime{}
	rt.cond = sync.NewCond(&rt.mu)
	return rt
}

func (rt *runtime) close() {
	rt.mu.Lock()
	sess := rt.session
	stop := rt.tunnelStop
	rt.session = nil
	rt.tunnelStop = nil
	rt.mu.Unlock()
	if sess != nil && sess.DB != nil {
		sess.DB.Close()
	}
	if stop != nil {
		_ = stop()
	}
}

func NewManager(ctx context.Context, configPath string) (*Manager, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	return newManager(ctx, cfg, nil, nil), nil
}

// NewManagerFromConfig builds a manager around an already-validated config.
func NewManagerFromConfig(cfg *config.Config, sec *secrets.Resolver, run registry.TunnelRunner) *Manager {
	return newManager(context.Background(), cfg, sec, run)
}

func newManager(ctx context.Context, cfg *config.Config, sec *secrets.Resolver, run registry.TunnelRunner) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	lifeCtx, cancel := context.WithCancel(ctx)
	m := &Manager{
		secrets: sec,
		tunnel:  run,
		lifeCtx: lifeCtx,
		cancel:  cancel,
	}
	if m.secrets == nil {
		m.secrets = secrets.NewResolver(nil)
	}
	rts := make(map[string]*runtime, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		rts[runtimeKey(p)] = newRuntime()
	}
	m.snapshot = &snapshot{cfg: cfg, runtimes: rts, generation: 1}
	m.storeState = "ready"
	return m
}

// SetStoreState records the store state reported by the daemon.
func (m *Manager) SetStoreState(state string) {
	m.mu.Lock()
	m.storeState = state
	m.mu.Unlock()
}

// StoreState returns the last recorded store state.
func (m *Manager) StoreState() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.storeState
}

// Generation returns the current snapshot generation.
func (m *Manager) Generation() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot.generation
}

// Profiles returns a normalized copy of the current profiles.
func (m *Manager) Profiles() []config.Profile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]config.Profile, len(m.snapshot.cfg.Profiles))
	copy(out, m.snapshot.cfg.Profiles)
	return out
}

// Profile returns a copy of a configured profile.
func (m *Manager) Profile(name string) (*config.Profile, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.snapshot.cfg.ProfileByName(name)
	if !ok {
		return nil, false
	}
	cp := *p
	return &cp, true
}

// Acquire returns a session and a release that must be held through row consumption.
func (m *Manager) Acquire(ctx context.Context, name string) (*Session, func(), error) {
	m.mu.RLock()
	snap := m.snapshot
	if m.closed {
		m.mu.RUnlock()
		return nil, nil, apperrors.New(apperrors.KindDatabase, name, "manager is closed")
	}
	p, ok := snap.cfg.ProfileByName(name)
	if !ok {
		available := profileNames(snap.cfg)
		m.mu.RUnlock()
		return nil, nil, apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(available))
	}
	rt, ok := snap.runtimes[runtimeKey(*p)]
	if !ok {
		available := profileNames(snap.cfg)
		m.mu.RUnlock()
		return nil, nil, apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(available))
	}
	rt.mu.Lock()
	for rt.initializing {
		rt.cond.Wait()
	}
	if rt.session != nil {
		sess := rt.session
		rt.mu.Unlock()
		return sess, m.mu.RUnlock, nil
	}
	rt.initializing = true
	rt.attempt++
	attempt := rt.attempt
	rt.mu.Unlock()

	sess, stop, err := m.connectProfile(ctx, name, snap.cfg)

	rt.mu.Lock()
	if attempt == rt.attempt {
		rt.initializing = false
		if err != nil {
			rt.initErr = err
		} else {
			rt.session = sess
			rt.tunnelStop = stop
			rt.initErr = nil
		}
	}
	rt.cond.Broadcast()
	rt.mu.Unlock()
	if err != nil {
		m.mu.RUnlock()
		return nil, nil, err
	}
	return sess, m.mu.RUnlock, nil
}

// Session is a convenience for tests and callers that do not consume rows.
func (m *Manager) Session(ctx context.Context, name string) (*Session, error) {
	sess, release, err := m.Acquire(ctx, name)
	if err != nil {
		return nil, err
	}
	release()
	return sess, nil
}

func (m *Manager) connectProfile(ctx context.Context, name string, cfg *config.Config) (*Session, func() error, error) {
	p, ok := cfg.ProfileByName(name)
	if !ok {
		return nil, nil, apperrors.New(apperrors.KindUnknownProfile, name, "profile not found")
	}
	eng, err := registry.Engine(p.EngineName())
	if err != nil {
		return nil, nil, apperrors.New(apperrors.KindValidation, name, err.Error())
	}

	transport, err := registry.OpenTransport(m.lifeCtx, p.TransportSpec(), m.tunnel)
	if err != nil {
		return nil, nil, apperrors.New(apperrors.KindTunnel, name, err.Error())
	}
	stop := transport.Stop
	fail := func(err error) (*Session, func() error, error) {
		if stop != nil {
			_ = stop()
		}
		return nil, nil, err
	}

	host := transport.Host
	if host == "" {
		host = p.Connection.Host
	}
	if host == "" {
		host = "127.0.0.1"
	}
	port := transport.Port
	if port == 0 && transport.Network != "unix" {
		if p.Connection.Port != 0 {
			port = p.Connection.Port
		} else {
			port = eng.DefaultPort
		}
	}

	authSpec := p.AuthSpec()
	if authSpec.Options == nil {
		authSpec.Options = map[string]any{}
	}
	if transport.RemoteHost != "" {
		authSpec.Options["host"] = transport.RemoteHost
	}
	if transport.RemotePort != 0 {
		authSpec.Options["port"] = transport.RemotePort
	}
	auth, err := registry.Authenticate(m.lifeCtx, authSpec, m.secrets.Fetch())
	if err != nil {
		return fail(err)
	}
	user := auth.User
	if user == "" {
		user = p.Connection.User
	}
	tlsCfg, err := p.TLSConfig()
	if err != nil {
		return fail(apperrors.New(apperrors.KindValidation, name, err.Error()))
	}
	if auth.ClientCert != "" {
		tlsCfg.Cert = auth.ClientCert
	}
	if auth.ClientKey != "" {
		tlsCfg.Key = auth.ClientKey
	}
	if auth.RootCA != "" {
		tlsCfg.RootCert = auth.RootCA
		tlsCfg.RootCertPEM = nil
	}
	tlsServerName := ""
	if tlsCfg.Mode == "verify-full" {
		tlsServerName = transport.ServerName
	}

	database, err := eng.Connect(m.lifeCtx, registry.ConnectParams{
		Profile:        name,
		Host:           host,
		Port:           port,
		Database:       p.Connection.Database,
		User:           user,
		Password:       auth.Password,
		SSLMode:        tlsCfg.Mode,
		SSLRootCert:    tlsCfg.RootCert,
		SSLRootCertPEM: tlsCfg.RootCertPEM,
		SSLCert:        tlsCfg.Cert,
		SSLKey:         tlsCfg.Key,
		TLSServerName:  tlsServerName,
	})
	if err != nil {
		return fail(apperrors.New(apperrors.KindDatabase, name, err.Error()))
	}

	return &Session{
		ProfileName: name,
		Profile:     p,
		Engine:      eng,
		DB:          database,
	}, stop, nil
}

// Reload builds and validates a new snapshot, then swaps it under the write lock.
func (m *Manager) Reload(cfg *config.Config) (int, error) {
	cfg.Normalize()
	if err := cfg.ValidateAllowEmpty(); err != nil {
		return 0, err
	}
	for attempt := 0; attempt < 8; attempt++ {
		m.mu.RLock()
		if m.closed {
			m.mu.RUnlock()
			return 0, apperrors.New(apperrors.KindDatabase, "", "manager is closed")
		}
		old := m.snapshot
		m.mu.RUnlock()

		newRuntimes := make(map[string]*runtime, len(cfg.Profiles))
		for _, p := range cfg.Profiles {
			key := runtimeKey(p)
			if oldRt, ok := old.runtimes[key]; ok {
				if oldP, ok := profileByRuntimeKey(old.cfg, key); ok && sameProfile(*oldP, p) {
					newRuntimes[key] = oldRt
					continue
				}
			}
			newRuntimes[key] = newRuntime()
		}

		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return 0, apperrors.New(apperrors.KindDatabase, "", "manager is closed")
		}
		if m.snapshot != old {
			m.mu.Unlock()
			continue
		}
		gen := old.generation + 1
		m.snapshot = &snapshot{cfg: cfg, runtimes: newRuntimes, generation: gen}
		m.mu.Unlock()

		for name, rt := range old.runtimes {
			if newRuntimes[name] != rt {
				rt.close()
			}
		}
		return gen, nil
	}
	return 0, apperrors.New(apperrors.KindConflict, "", "configuration changed while reloading; retry")
}

// CloseProfile removes one profile from the current snapshot.
func (m *Manager) CloseProfile(name string) error {
	m.mu.RLock()
	old := m.snapshot
	p, ok := old.cfg.ProfileByName(name)
	m.mu.RUnlock()
	if !ok {
		return apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(profileNames(old.cfg)))
	}
	if _, ok := old.runtimes[runtimeKey(*p)]; !ok {
		return apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(profileNames(old.cfg)))
	}
	cfg := cloneConfig(old.cfg)
	var kept []config.Profile
	for _, p := range cfg.Profiles {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	cfg.Profiles = kept
	_, err := m.Reload(cfg)
	return err
}

// Test opens a temporary session for a profile and pings it.
func (m *Manager) Test(ctx context.Context, name string) error {
	p, ok := m.Profile(name)
	if !ok {
		return apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(profileNames(m.snapshotConfig())))
	}
	return TestProfile(ctx, *p, m.secrets, m.tunnel)
}

func (m *Manager) snapshotConfig() *config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot.cfg
}

// TestProfile tests a saved or draft profile without touching the manager cache.
func TestProfile(ctx context.Context, p config.Profile, sec *secrets.Resolver, run registry.TunnelRunner) error {
	cfg := &config.Config{Profiles: []config.Profile{p}}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	m := newManager(ctx, cfg, sec, run)
	defer m.Close()
	sess, err := m.Session(ctx, p.Name)
	if err != nil {
		return err
	}
	return sess.DB.Ping(ctx)
}

func profileNames(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	names := make([]string, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		names = append(names, p.Name)
	}
	return names
}

func unknownProfileMessage(names []string) string {
	if len(names) == 0 {
		return "profile not configured; no profiles are configured"
	}
	return "profile not configured; available profiles: " + strings.Join(names, ", ")
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	old := m.snapshot
	m.snapshot = &snapshot{cfg: &config.Config{}, runtimes: map[string]*runtime{}, generation: old.generation + 1}
	m.mu.Unlock()
	m.cancel()
	var first error
	for _, rt := range old.runtimes {
		rt.mu.Lock()
		sess := rt.session
		stop := rt.tunnelStop
		rt.mu.Unlock()
		if sess != nil && sess.DB != nil {
			sess.DB.Close()
		}
		if stop != nil {
			if err := stop(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func runtimeKey(p config.Profile) string {
	if p.ID != "" {
		return p.ID
	}
	return "name:" + p.Name
}

func profileByRuntimeKey(cfg *config.Config, key string) (*config.Profile, bool) {
	if name, ok := strings.CutPrefix(key, "name:"); ok {
		return cfg.ProfileByName(name)
	}
	return cfg.ProfileByID(key)
}

func sameProfile(a, b config.Profile) bool {
	ha, err := config.ProfileFingerprint(a)
	if err != nil {
		return false
	}
	hb, err := config.ProfileFingerprint(b)
	if err != nil {
		return false
	}
	return ha == hb
}

func cloneConfig(cfg *config.Config) *config.Config {
	out := &config.Config{Profiles: make([]config.Profile, len(cfg.Profiles))}
	for i, p := range cfg.Profiles {
		if p.AWS != nil {
			aws := *p.AWS
			if aws.SSMTunnel != nil {
				t := *aws.SSMTunnel
				params := make(map[string]interface{}, len(t.Parameters))
				for k, v := range t.Parameters {
					params[k] = v
				}
				t.Parameters = params
				aws.SSMTunnel = &t
			}
			p.AWS = &aws
		}
		out.Profiles[i] = p
	}
	return out
}
