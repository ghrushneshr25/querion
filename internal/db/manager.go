package db

import (
	"context"
	"strings"
	"sync"
	"time"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	awsprofiles "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/profiles"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secrets"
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
	keepalive  keepaliveOptions
	bgWG       sync.WaitGroup
}

type keepaliveOptions struct {
	interval           time.Duration
	pingTimeout        time.Duration
	reconnectMin       time.Duration
	reconnectMax       time.Duration
	attemptTimeout     time.Duration
	awsProfileInterval time.Duration
}

func defaultKeepaliveOptions() keepaliveOptions {
	return keepaliveOptions{
		interval:           30 * time.Second,
		pingTimeout:        10 * time.Second,
		reconnectMin:       time.Second,
		reconnectMax:       30 * time.Second,
		attemptTimeout:     2 * time.Minute,
		awsProfileInterval: awsprofiles.DefaultPollInterval,
	}
}

func (o keepaliveOptions) normalized() keepaliveOptions {
	def := defaultKeepaliveOptions()
	if o.interval <= 0 {
		o.interval = def.interval
	}
	if o.pingTimeout <= 0 {
		o.pingTimeout = def.pingTimeout
	}
	if o.reconnectMin <= 0 {
		o.reconnectMin = def.reconnectMin
	}
	if o.reconnectMax <= 0 {
		o.reconnectMax = def.reconnectMax
	}
	if o.attemptTimeout <= 0 {
		o.attemptTimeout = def.attemptTimeout
	}
	if o.awsProfileInterval <= 0 {
		o.awsProfileInterval = def.awsProfileInterval
	}
	if o.reconnectMax < o.reconnectMin {
		o.reconnectMax = o.reconnectMin
	}
	return o
}

type snapshot struct {
	cfg        *config.Config
	runtimes   map[string]*runtime
	generation int
}

type runtime struct {
	mu           sync.Mutex
	session      *Session
	tunnelStop   func() error
	tunnelDone   <-chan struct{}
	initializing bool
	initErr      error
	initDone     chan struct{}
	attempt      uint64
	refs         int
	retired      bool
	drained      chan struct{}
	stale        bool
	staleDone    chan struct{}
	ctx          context.Context
	cancel       context.CancelFunc
	wake         chan struct{}
	closeOnce    sync.Once
}

func newRuntime(parent context.Context) *runtime {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	return &runtime{ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1)}
}

func (rt *runtime) wakeMonitor() {
	if rt == nil || rt.wake == nil {
		return
	}
	select {
	case rt.wake <- struct{}{}:
	default:
	}
}

func (rt *runtime) releaseLease() {
	rt.mu.Lock()
	if rt.refs > 0 {
		rt.refs--
	}
	var oldSess *Session
	var oldStop func() error
	var staleWait chan struct{}
	var drained chan struct{}
	if rt.refs == 0 {
		if rt.stale {
			oldSess = rt.session
			oldStop = rt.tunnelStop
			rt.session = nil
			rt.tunnelStop = nil
			rt.tunnelDone = nil
			rt.stale = false
			staleWait = rt.staleDone
			rt.staleDone = nil
		}
		drained = rt.drained
		rt.drained = nil
	}
	rt.mu.Unlock()
	if oldSess != nil || oldStop != nil {
		closeSession(oldSess, oldStop)
	}
	if staleWait != nil {
		close(staleWait)
	}
	if drained != nil {
		close(drained)
	}
}

func closeSession(sess *Session, stop func() error) {
	if sess != nil && sess.DB != nil {
		sess.DB.Close()
	}
	if stop != nil {
		_ = stop()
	}
}

func (rt *runtime) retire() {
	rt.mu.Lock()
	if rt.retired {
		ch := rt.drained
		rt.mu.Unlock()
		if ch != nil {
			<-ch
		}
		return
	}
	rt.retired = true
	if rt.refs == 0 {
		rt.mu.Unlock()
		rt.close()
		return
	}
	ch := make(chan struct{})
	rt.drained = ch
	rt.mu.Unlock()
	<-ch
	rt.close()
}

func (rt *runtime) close() {
	rt.closeOnce.Do(func() {
		if rt.cancel != nil {
			rt.cancel()
		}
		rt.mu.Lock()
		sess := rt.session
		stop := rt.tunnelStop
		staleWait := rt.staleDone
		rt.session = nil
		rt.tunnelStop = nil
		rt.tunnelDone = nil
		rt.stale = false
		rt.staleDone = nil
		rt.mu.Unlock()
		closeSession(sess, stop)
		if staleWait != nil {
			close(staleWait)
		}
	})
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
	return newManagerWithOptions(ctx, cfg, sec, run, defaultKeepaliveOptions())
}

func newManagerWithOptions(ctx context.Context, cfg *config.Config, sec *secrets.Resolver, run registry.TunnelRunner, opts keepaliveOptions) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	lifeCtx, cancel := context.WithCancel(ctx)
	m := &Manager{
		secrets:   sec,
		tunnel:    run,
		lifeCtx:   lifeCtx,
		cancel:    cancel,
		keepalive: opts.normalized(),
	}
	if m.secrets == nil {
		m.secrets = secrets.NewResolver(nil)
	}
	rts := make(map[string]*runtime, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		rts[runtimeKey(p)] = newRuntime(lifeCtx)
	}
	m.snapshot = &snapshot{cfg: cfg, runtimes: rts, generation: 1}
	m.storeState = "ready"
	for _, rt := range rts {
		m.startRuntimeMonitor(rt)
	}
	prevAWS, prevAWSOK := awsprofiles.Read()
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		m.monitorAWSProfiles(prevAWS, prevAWSOK == nil)
	}()
	return m
}

func (m *Manager) monitorAWSProfiles(prev awsprofiles.Snapshot, havePrev bool) {
	ticker := time.NewTicker(m.keepalive.awsProfileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.lifeCtx.Done():
			return
		case <-ticker.C:
			cur, err := awsprofiles.Read()
			if err != nil {
				continue
			}
			if !havePrev {
				prev = cur
				havePrev = true
				continue
			}
			changed := cur.ChangedProfiles(prev)
			prev = cur
			if len(changed) > 0 {
				m.RefreshAWSProfiles(changed)
			}
		}
	}
}

func profileDependsOnAWSProfile(p *config.Profile, awsProfiles map[string]struct{}) bool {
	for _, name := range p.AWSProfileNames() {
		if _, ok := awsProfiles[name]; ok {
			return true
		}
	}
	return false
}

// RefreshAWSProfiles invalidates and reconnects active database sessions whose
// connection profile depends on one of the changed named AWS profiles.
func (m *Manager) RefreshAWSProfiles(awsProfiles []string) []string {
	if len(awsProfiles) == 0 {
		return nil
	}
	changed := make(map[string]struct{}, len(awsProfiles))
	for _, name := range awsProfiles {
		name = strings.TrimSpace(name)
		if name == "" {
			name = "default"
		}
		changed[name] = struct{}{}
	}
	m.mu.RLock()
	if m.closed {
		m.mu.RUnlock()
		return nil
	}
	snap := m.snapshot
	m.mu.RUnlock()

	var refreshed []string
	seen := map[*runtime]bool{}
	for i := range snap.cfg.Profiles {
		p := &snap.cfg.Profiles[i]
		if p.IsOpenSearch() || !profileDependsOnAWSProfile(p, changed) {
			continue
		}
		rt := snap.runtimes[runtimeKey(*p)]
		if rt == nil || seen[rt] {
			continue
		}
		seen[rt] = true
		rt.mu.Lock()
		retired := rt.retired
		sess := rt.session
		rt.mu.Unlock()
		if retired {
			continue
		}
		if sess != nil {
			m.invalidateSession(rt, sess)
		} else {
			rt.wakeMonitor()
		}
		refreshed = append(refreshed, p.Name)
	}
	return refreshed
}

func (m *Manager) startRuntimeMonitor(rt *runtime) {
	if rt == nil {
		return
	}
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		m.monitorRuntime(rt)
	}()
}

// monitorRuntime keeps one database runtime alive: it pings the active session
// every keepalive interval and reacts to invalidations (tunnel exits, query
// connection errors) by reconnecting.
func (m *Manager) monitorRuntime(rt *runtime) {
	ticker := time.NewTicker(m.keepalive.interval)
	defer ticker.Stop()
	for {
		select {
		case <-rt.ctx.Done():
			return
		case <-rt.wake:
			m.reconnectRuntime(rt)
		case <-ticker.C:
			m.maintainRuntime(rt)
		}
	}
}

func (m *Manager) maintainRuntime(rt *runtime) {
	if rt == nil || rt.ctx.Err() != nil {
		return
	}
	rt.mu.Lock()
	if rt.retired || rt.initializing {
		rt.mu.Unlock()
		return
	}
	sess := rt.session
	stale := rt.stale
	rt.mu.Unlock()

	if sess != nil && !stale {
		pingCtx, cancel := context.WithTimeout(rt.ctx, m.keepalive.pingTimeout)
		err := sess.DB.Ping(pingCtx)
		cancel()
		if err == nil {
			return
		}
		if rt.ctx.Err() != nil {
			return
		}
		m.invalidateSession(rt, sess)
	}
	m.reconnectRuntime(rt)
}

func (m *Manager) runtimeProfileName(rt *runtime) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.snapshot == nil {
		return "", false
	}
	for i := range m.snapshot.cfg.Profiles {
		p := &m.snapshot.cfg.Profiles[i]
		if p.IsOpenSearch() {
			continue
		}
		if m.snapshot.runtimes[runtimeKey(*p)] == rt {
			return p.Name, true
		}
	}
	return "", false
}

func (m *Manager) runtimeHasUsableSession(rt *runtime) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return !rt.retired && rt.session != nil && !rt.stale
}

// reconnectRuntime tries to establish a usable session for rt until it
// succeeds, the runtime is retired, or the manager closes.
func (m *Manager) reconnectRuntime(rt *runtime) {
	if rt == nil || rt.ctx.Err() != nil {
		return
	}
	name, ok := m.runtimeProfileName(rt)
	if !ok {
		return
	}
	delay := m.keepalive.reconnectMin
	for {
		if rt.ctx.Err() != nil {
			return
		}
		if m.runtimeHasUsableSession(rt) {
			return
		}
		attemptCtx, cancel := context.WithTimeout(rt.ctx, m.keepalive.attemptTimeout)
		_, release, err := m.Acquire(attemptCtx, name)
		cancel()
		if err == nil {
			if release != nil {
				release()
			}
			return
		}
		if rt.ctx.Err() != nil {
			return
		}
		if _, ok := m.runtimeProfileName(rt); !ok {
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-rt.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if delay < m.keepalive.reconnectMax {
			delay *= 2
			if delay > m.keepalive.reconnectMax {
				delay = m.keepalive.reconnectMax
			}
		}
	}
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

type unknownProfileFilterKey struct{}

// WithUnknownProfileFilter limits the profile names reported in an
// unknown-profile error. Commercial callers use it to keep ACL-hidden names
// out of error messages.
func WithUnknownProfileFilter(ctx context.Context, filter func([]string) []string) context.Context {
	return context.WithValue(ctx, unknownProfileFilterKey{}, filter)
}

// ResolveProfile resolves a profile name (including single-profile omission)
// and returns a copy of the profile metadata without connecting.
func (m *Manager) ResolveProfile(ctx context.Context, name string) (*config.Profile, error) {
	m.mu.RLock()
	if m.closed {
		m.mu.RUnlock()
		return nil, apperrors.New(apperrors.KindDatabase, name, "manager is closed")
	}
	snap := m.snapshot
	m.mu.RUnlock()
	return resolveProfileMeta(ctx, snap.cfg, name)
}

func resolveProfileMeta(ctx context.Context, cfg *config.Config, name string) (*config.Profile, error) {
	resolved := name
	if resolved == "" {
		if len(cfg.Profiles) == 1 {
			resolved = cfg.Profiles[0].Name
		} else {
			return nil, unknownProfileError(ctx, cfg, name)
		}
	}
	p, ok := cfg.ProfileByName(resolved)
	if !ok {
		return nil, unknownProfileError(ctx, cfg, name)
	}
	cp := *p
	return &cp, nil
}

func unknownProfileError(ctx context.Context, cfg *config.Config, name string) error {
	available := profileNames(cfg)
	if filter, ok := ctx.Value(unknownProfileFilterKey{}).(func([]string) []string); ok && filter != nil {
		available = filter(available)
	}
	return apperrors.New(apperrors.KindUnknownProfile, name, unknownProfileMessage(available))
}

// Acquire returns a session and a release that must be held through row consumption.
func (m *Manager) Acquire(ctx context.Context, name string) (*Session, func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		m.mu.RLock()
		if m.closed {
			m.mu.RUnlock()
			return nil, nil, apperrors.New(apperrors.KindDatabase, name, "manager is closed")
		}
		snap := m.snapshot
		p, err := resolveProfileMeta(ctx, snap.cfg, name)
		if err != nil {
			m.mu.RUnlock()
			return nil, nil, err
		}
		resolvedName := p.Name
		rt, ok := snap.runtimes[runtimeKey(*p)]
		if !ok {
			m.mu.RUnlock()
			return nil, nil, unknownProfileError(ctx, snap.cfg, name)
		}
		rt.mu.Lock()
		if rt.session != nil && rt.tunnelDone != nil {
			select {
			case <-rt.tunnelDone:
				rt.stale = true
			default:
			}
		}
		if rt.stale {
			if rt.refs == 0 {
				oldSess := rt.session
				oldStop := rt.tunnelStop
				staleWait := rt.staleDone
				rt.session = nil
				rt.tunnelStop = nil
				rt.tunnelDone = nil
				rt.stale = false
				rt.staleDone = nil
				rt.mu.Unlock()
				m.mu.RUnlock()
				closeSession(oldSess, oldStop)
				if staleWait != nil {
					close(staleWait)
				}
				continue
			}
			wait := rt.staleDone
			if wait == nil {
				wait = make(chan struct{})
				rt.staleDone = wait
			}
			rt.mu.Unlock()
			m.mu.RUnlock()
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-wait:
			}
			continue
		}
		if rt.session != nil {
			rt.refs++
			sess := rt.session
			rt.mu.Unlock()
			m.mu.RUnlock()
			return sess, rt.releaseLease, nil
		}
		if rt.initializing {
			wait := rt.initDone
			rt.mu.Unlock()
			m.mu.RUnlock()
			if wait == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-wait:
			}
			continue
		}
		rt.initializing = true
		rt.initDone = make(chan struct{})
		rt.attempt++
		attempt := rt.attempt
		rt.refs++
		rt.mu.Unlock()
		m.mu.RUnlock()

		sess, stop, done, err := m.connectProfile(ctx, resolvedName, snap.cfg)

		rt.mu.Lock()
		if attempt == rt.attempt {
			rt.initializing = false
			if err != nil {
				rt.initErr = err
			} else {
				rt.session = sess
				rt.tunnelStop = stop
				rt.tunnelDone = done
				rt.stale = false
				rt.initErr = nil
			}
			if rt.initDone != nil {
				close(rt.initDone)
				rt.initDone = nil
			}
		}
		if err != nil {
			if rt.refs > 0 {
				rt.refs--
			}
			var drained chan struct{}
			if rt.refs == 0 && rt.drained != nil {
				drained = rt.drained
				rt.drained = nil
			}
			rt.mu.Unlock()
			if drained != nil {
				close(drained)
			}
			rt.wakeMonitor()
			return nil, nil, err
		}
		rt.mu.Unlock()
		if done != nil && sess != nil {
			go m.watchTunnel(rt, sess, done)
		}
		return sess, rt.releaseLease, nil
	}
}

func (m *Manager) watchTunnel(rt *runtime, sess *Session, done <-chan struct{}) {
	select {
	case <-done:
		m.invalidateSession(rt, sess)
	case <-m.lifeCtx.Done():
	}
}

// Invalidate marks sess as unusable and clears it from the runtime so the next
// Acquire recreates the tunnel and database session.
func (m *Manager) Invalidate(sess *Session) {
	if sess == nil {
		return
	}
	m.mu.RLock()
	snap := m.snapshot
	m.mu.RUnlock()
	if snap == nil {
		return
	}
	for _, rt := range snap.runtimes {
		rt.mu.Lock()
		match := rt.session == sess
		rt.mu.Unlock()
		if match {
			m.invalidateSession(rt, sess)
			return
		}
	}
}

func (m *Manager) invalidateSession(rt *runtime, sess *Session) {
	if rt == nil || sess == nil {
		return
	}
	rt.mu.Lock()
	if rt.session != sess || rt.retired || rt.stale {
		rt.mu.Unlock()
		return
	}
	rt.stale = true
	if rt.refs == 0 {
		oldSess := rt.session
		oldStop := rt.tunnelStop
		staleWait := rt.staleDone
		rt.session = nil
		rt.tunnelStop = nil
		rt.tunnelDone = nil
		rt.stale = false
		rt.staleDone = nil
		rt.mu.Unlock()
		closeSession(oldSess, oldStop)
		if staleWait != nil {
			close(staleWait)
		}
		rt.wakeMonitor()
		return
	}
	if rt.staleDone == nil {
		rt.staleDone = make(chan struct{})
	}
	rt.mu.Unlock()
	rt.wakeMonitor()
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

func (m *Manager) connectProfile(ctx context.Context, name string, cfg *config.Config) (*Session, func() error, <-chan struct{}, error) {
	p, ok := cfg.ProfileByName(name)
	if !ok {
		return nil, nil, nil, apperrors.New(apperrors.KindUnknownProfile, name, "profile not found")
	}
	eng, err := registry.Engine(p.EngineName())
	if err != nil {
		return nil, nil, nil, apperrors.New(apperrors.KindValidation, name, err.Error())
	}

	// connectCtx covers only the initial authentication and database
	// connection attempt. The tunnel itself must outlive this function (and
	// the request that triggered it), so it gets a separate context tied to
	// the manager lifecycle and is stopped by runtime teardown/manager Close.
	connectCtx, cancelConnect := context.WithCancel(ctx)
	stopConnectLink := context.AfterFunc(m.lifeCtx, cancelConnect)
	defer func() {
		stopConnectLink()
		cancelConnect()
	}()

	tunnelCtx, cancelTunnel := context.WithCancel(m.lifeCtx)
	stopTunnelOnRequest := context.AfterFunc(ctx, cancelTunnel)
	transport, err := registry.OpenTransport(tunnelCtx, p.TransportSpec(), m.tunnel)
	if err != nil {
		stopTunnelOnRequest()
		cancelTunnel()
		return nil, nil, nil, apperrors.New(apperrors.KindTunnel, name, err.Error())
	}
	if !stopTunnelOnRequest() && ctx.Err() != nil {
		// The caller canceled while the tunnel was opening.
		cancelTunnel()
		if transport.Stop != nil {
			_ = transport.Stop()
		}
		return nil, nil, nil, ctx.Err()
	}
	transportStop := transport.Stop
	stop := func() error {
		cancelTunnel()
		if transportStop != nil {
			return transportStop()
		}
		return nil
	}
	fail := func(err error) (*Session, func() error, <-chan struct{}, error) {
		_ = stop()
		return nil, nil, nil, err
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
	auth, err := registry.Authenticate(connectCtx, authSpec, m.secrets.Fetch())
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

	database, err := eng.Connect(connectCtx, registry.ConnectParams{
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
	}, stop, transport.Done, nil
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
		var freshRuntimes, refreshRuntimes []*runtime
		for _, p := range cfg.Profiles {
			key := runtimeKey(p)
			_, existed := old.runtimes[key]
			if oldRt, ok := old.runtimes[key]; ok {
				if oldP, ok := profileByRuntimeKey(old.cfg, key); ok && sameProfile(*oldP, p) {
					newRuntimes[key] = oldRt
					continue
				}
			}
			rt := newRuntime(m.lifeCtx)
			newRuntimes[key] = rt
			freshRuntimes = append(freshRuntimes, rt)
			if existed {
				// Reconnect changed profiles immediately (for example after
				// credentials were updated) instead of waiting for the next
				// query or keepalive tick.
				refreshRuntimes = append(refreshRuntimes, rt)
			}
		}

		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			for _, rt := range freshRuntimes {
				rt.cancel()
			}
			return 0, apperrors.New(apperrors.KindDatabase, "", "manager is closed")
		}
		if m.snapshot != old {
			m.mu.Unlock()
			for _, rt := range freshRuntimes {
				rt.cancel()
			}
			continue
		}
		gen := old.generation + 1
		m.snapshot = &snapshot{cfg: cfg, runtimes: newRuntimes, generation: gen}
		for _, rt := range freshRuntimes {
			m.startRuntimeMonitor(rt)
		}
		m.mu.Unlock()

		for _, rt := range refreshRuntimes {
			rt.wakeMonitor()
		}
		for name, rt := range old.runtimes {
			if newRuntimes[name] != rt {
				rt.retire()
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
	// Reuse the manager's maintained session for saved profiles so repeated
	// tests do not open a fresh SSM tunnel/session each time.
	sess, release, err := m.Acquire(ctx, name)
	if err != nil {
		return err
	}
	defer release()
	return sess.DB.Ping(ctx)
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
	m.cancel()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	old := m.snapshot
	m.snapshot = &snapshot{cfg: &config.Config{}, runtimes: map[string]*runtime{}, generation: old.generation + 1}
	m.mu.Unlock()
	for _, rt := range old.runtimes {
		rt.retire()
	}
	m.bgWG.Wait()
	return nil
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
