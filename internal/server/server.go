package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ghrushneshr25/querion/internal/apperrors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/logbook"
	"github.com/ghrushneshr25/querion/internal/mcp"
	"github.com/ghrushneshr25/querion/internal/registry"
	"github.com/ghrushneshr25/querion/internal/secrets"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
	"github.com/ghrushneshr25/querion/internal/version"
	"github.com/ghrushneshr25/querion/internal/webui"
	"github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Options struct {
	Addr    string
	Version string
	Home    string
	Store   *store.Store
	Tokens  *tokens.Set
	Logger  *log.Logger
	// UI mounts the embedded web dashboard on the same listener as the daemon.
	// It is disabled unless explicitly requested.
	UI bool
	// Secrets and Tunnel override the default AWS secret resolver and SSM
	// tunnel runner. They exist for integration tests and embedding.
	Secrets *secrets.Resolver
	Tunnel  registry.TunnelRunner
}

type Daemon struct {
	mu             sync.RWMutex
	store          *store.Store
	manager        *db.Manager
	tokens         tokens.Set
	instance       string
	nonce          string
	host           string
	url            string
	port           int
	started        time.Time
	version        string
	lastReloadErr  string
	server         *http.Server
	listener       net.Listener
	ui             *webui.Server
	lock           *startLock
	descriptorPath string
	logger         *log.Logger
	book           *logbook.Logger
	secrets        *secrets.Resolver
	tunnel         registry.TunnelRunner
	stopOnce       sync.Once
}

func New(opts Options) (*Daemon, error) {
	home := opts.Home
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}
	qdir := filepath.Join(home, ".querion")
	if err := os.MkdirAll(qdir, 0700); err != nil {
		return nil, err
	}
	_ = os.Chmod(qdir, 0700)
	book, _ := logbook.Open(qdir)
	keepBook := false
	defer func() {
		if !keepBook && book != nil {
			_ = book.Close()
		}
	}()
	if opts.Store == nil {
		opts.Store = store.New(filepath.Join(qdir, "connections.db"), store.KeychainProvider{})
	}
	if opts.Version == "" {
		opts.Version = version.Version
	}
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:0"
	}
	bindHost, _, err := net.SplitHostPort(opts.Addr)
	if err != nil {
		return nil, fmt.Errorf("invalid daemon address %q: %w", opts.Addr, err)
	}
	bindHost = strings.Trim(bindHost, "[]")
	if !validBindHost(bindHost) {
		return nil, fmt.Errorf("daemon address must bind localhost or all interfaces (0.0.0.0 / ::), got %q", opts.Addr)
	}
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	if opts.Logger == nil {
		opts.Logger = log.New(os.Stderr, "querion: ", log.LstdFlags)
	}
	lock, err := acquireStartLock(filepath.Join(qdir, "server.lock"))
	if err != nil {
		return nil, err
	}
	var startupErr string
	snap, err := opts.Store.Load()
	if err != nil {
		book.Error("server", err)
		startupErr = redact(err.Error())
		state := "locked"
		if errors.Is(err, store.ErrCorrupt) {
			state = "corrupt"
		}
		snap = &store.Snapshot{Config: &config.Config{}, State: state}
	}
	if snap.State == "absent" {
		snap, err = opts.Store.Save(store.Update{Mutate: func(c *config.Config) error { return nil }})
		if err != nil {
			startupErr = redact(err.Error())
			snap = &store.Snapshot{Config: &config.Config{}, State: "locked"}
		}
	}
	if err := PreflightEnv(snap.Config); err != nil {
		book.Error("server", err)
		lock.release()
		return nil, err
	}
	tk := tokens.Set{}
	if opts.Tokens != nil {
		tk = *opts.Tokens
	} else {
		tk, err = tokens.Ensure()
		if err != nil {
			book.Error("server", err)
			lock.release()
			return nil, err
		}
	}
	mgr := db.NewManagerFromConfig(snap.Config, opts.Secrets, opts.Tunnel)
	mgr.SetStoreState(snap.State)
	listener, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		book.Error("server", err)
		mgr.Close()
		lock.release()
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	controlURL := "http://" + net.JoinHostPort(controlHost(bindHost), fmt.Sprint(port))
	d := &Daemon{
		store:          opts.Store,
		manager:        mgr,
		tokens:         tk,
		instance:       randomHex(16),
		nonce:          randomHex(16),
		host:           bindHost,
		url:            controlURL,
		port:           port,
		started:        time.Now().UTC(),
		version:        opts.Version,
		lastReloadErr:  startupErr,
		listener:       listener,
		lock:           lock,
		descriptorPath: filepath.Join(qdir, "server.json"),
		logger:         opts.Logger,
		book:           book,
		secrets:        opts.Secrets,
		tunnel:         opts.Tunnel,
	}
	if opts.UI {
		uiSrv, uiErr := webui.New(opts.Store, control.New(d.url, tk.Admin))
		if uiErr != nil {
			_ = listener.Close()
			mgr.Close()
			lock.release()
			return nil, uiErr
		}
		uiSrv.SetAddress(d.host, fmt.Sprint(port))
		d.ui = uiSrv
	}
	d.server = &http.Server{
		Handler:           d.buildHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if err := d.writeDescriptor(); err != nil {
		book.Error("server", err)
		_ = listener.Close()
		mgr.Close()
		lock.release()
		return nil, err
	}
	keepBook = true
	d.logInfof("server", "daemon started url=%s generation=%d", d.url, mgr.Generation())
	if startupErr != "" {
		d.logErrorf("server", "startup store error: %s", startupErr)
	}
	return d, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (d *Daemon) URL() string { return d.url }

// UIEnabled reports whether the embedded web dashboard is mounted.
func (d *Daemon) UIEnabled() bool { return d.ui != nil }

// UILoginToken returns the one-time dashboard login token when UI is enabled.
func (d *Daemon) UILoginToken() string {
	if d.ui == nil {
		return ""
	}
	return d.ui.LoginToken()
}

// ListenerAddr returns the actual address the daemon bound.
func (d *Daemon) ListenerAddr() net.Addr { return d.listener.Addr() }

// BindHost returns the host the daemon bound, with wildcard hosts normalized.
func (d *Daemon) BindHost() string { return d.host }

// Port returns the actual listening port.
func (d *Daemon) Port() int { return d.port }

func validBindHost(host string) bool {
	switch host {
	case "", "127.0.0.1", "localhost", "::1", "0.0.0.0", "::":
		return true
	default:
		return false
	}
}

func controlHost(bindHost string) string {
	switch bindHost {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::":
		return "::1"
	default:
		return bindHost
	}
}

func isLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func (d *Daemon) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() { errCh <- d.server.Serve(d.listener) }()
	select {
	case <-ctx.Done():
		return d.Stop()
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.logError("server", err)
		}
		_ = d.Stop()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (d *Daemon) Stop() error {
	var err error
	d.stopOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.server.Shutdown(ctx)
		_ = d.server.Close()
		_ = d.manager.Close()
		d.logInfof("server", "daemon stopped")
		d.removeOwnDescriptor()
		if d.lock != nil {
			d.lock.release()
		}
		_ = d.book.Close()
	})
	return err
}

func (d *Daemon) removeOwnDescriptor() {
	raw, err := os.ReadFile(d.descriptorPath)
	if err != nil {
		return
	}
	var desc struct {
		Instance string `json:"instance"`
	}
	if json.Unmarshal(raw, &desc) == nil && desc.Instance == d.instance {
		_ = os.Remove(d.descriptorPath)
	}
}

func (d *Daemon) buildHandler() http.Handler {
	mcpServer := mcp.NewServer(d.manager)
	stream := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return mcpServer
	}, &sdkmcp.StreamableHTTPOptions{SessionTimeout: 0})

	mux := http.NewServeMux()
	mux.HandleFunc("/health", d.hostGuard(d.handleHealth))
	mux.Handle("/mcp", d.protect(d.verifier(true), stream))
	mux.Handle("/status", d.protect(d.verifier(false), http.HandlerFunc(d.handleStatus)))
	mux.Handle("/reload/preview", d.protect(d.verifier(false), http.HandlerFunc(d.handlePreview)))
	mux.Handle("/reload", d.protect(d.verifier(false), http.HandlerFunc(d.handleApply)))
	mux.Handle("/test", d.protect(d.verifier(false), http.HandlerFunc(d.handleTest)))
	mux.Handle("/databases", d.protect(d.verifier(false), http.HandlerFunc(d.handleDatabases)))
	mux.Handle("/token/rotate", d.protect(d.verifier(false), http.HandlerFunc(d.handleTokenRotate)))
	mux.Handle("/shutdown", d.protect(d.verifier(false), http.HandlerFunc(d.handleShutdown)))
	if d.ui != nil {
		d.ui.Register(mux)
	}
	return http.NewCrossOriginProtection().Handler(mux)
}

func (d *Daemon) hostGuard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.hostOK(r) {
			writeError(w, http.StatusForbidden, "host", "forbidden host")
			return
		}
		h(w, r)
	}
}

func (d *Daemon) protect(v auth.TokenVerifier, h http.Handler) http.Handler {
	inner := auth.RequireBearerToken(v, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !d.hostOK(r) {
			writeError(w, http.StatusForbidden, "host", "forbidden host")
			return
		}
		if r.URL.Query().Get("token") != "" || r.URL.Query().Get("access_token") != "" {
			writeError(w, http.StatusUnauthorized, "auth", "tokens must not be sent in the query string")
			return
		}
		inner.ServeHTTP(&challengeWriter{ResponseWriter: w}, r)
	})
}

type challengeWriter struct{ http.ResponseWriter }

func (w *challengeWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *challengeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *challengeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (d *Daemon) hostOK(r *http.Request) bool {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		return false
	}
	if port != fmt.Sprint(d.port) {
		return false
	}
	switch d.host {
	case "0.0.0.0", "::":
		return true
	default:
		return host == d.host || isLoopbackHost(host)
	}
}

func (d *Daemon) verifier(mcpToken bool) auth.TokenVerifier {
	return func(ctx context.Context, token string, req *http.Request) (*auth.TokenInfo, error) {
		d.mu.RLock()
		want := d.tokens.Admin
		if mcpToken {
			want = d.tokens.MCP
		}
		d.mu.RUnlock()
		if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(hashToken(want))) != 1 {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: "local"}, nil
	}
}

func hashToken(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (d *Daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"nonce": d.nonce})
}

func (d *Daemon) snapshotStatus() control.Status {
	st := control.Status{
		Version:           d.version,
		ControlAPIVersion: control.APIVersion,
		PID:               os.Getpid(),
		URL:               d.url + "/mcp",
		Generation:        d.manager.Generation(),
		Encryption:        "none",
		StartedAt:         d.started,
	}
	snap, err := d.store.Load()
	d.mu.RLock()
	st.LastReloadError = d.lastReloadErr
	d.mu.RUnlock()
	if err != nil {
		st.StoreState = storeStateOf(err)
		d.manager.SetStoreState(st.StoreState)
	} else {
		st.StoreState = snap.State
		st.StoreRevision = snap.Revision
		st.ContentHash = snap.ContentHash
		d.manager.SetStoreState(snap.State)
		if snap.Encrypted {
			st.Encryption = "aes-256-gcm"
		} else {
			st.Encryption = "none"
		}
	}
	for _, p := range d.manager.Profiles() {
		st.Profiles = append(st.Profiles, control.ProfileInfo{
			ID: p.ID, Name: p.Name, Engine: p.EngineName(), Database: p.Connection.Database,
			AllowWrites: p.AllowWrites, MaxRows: p.MaxRows,
		})
	}
	return st
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, d.snapshotStatus())
}

func (d *Daemon) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	snap, err := d.store.Load()
	if err != nil {
		d.manager.SetStoreState(storeStateOf(err))
		d.setReloadError(err)
		writeError(w, http.StatusConflict, "store", err.Error())
		return
	}
	diff, _ := compareProfiles(d.manager.Profiles(), snap.Config.Profiles)
	writeJSON(w, http.StatusOK, control.ReloadPreview{
		Generation:    d.manager.Generation(),
		StoreRevision: snap.Revision,
		ContentHash:   snap.ContentHash,
		Diff:          diff,
	})
}

func (d *Daemon) handleApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req struct {
		StoreRevision string `json:"store_revision"`
		PreviewHash   string `json:"preview_hash"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid reload request")
		return
	}
	if req.StoreRevision == "" || req.PreviewHash == "" {
		writeError(w, http.StatusBadRequest, "request", "store_revision and preview_hash are required")
		return
	}
	snap, err := d.store.Load()
	if err != nil {
		d.logError("store", err)
		d.manager.SetStoreState(storeStateOf(err))
		writeError(w, http.StatusConflict, "store", err.Error())
		return
	}
	if req.StoreRevision != snap.Revision {
		writeError(w, http.StatusConflict, "conflict", "store changed since preview")
		return
	}
	if req.PreviewHash != snap.ContentHash {
		writeError(w, http.StatusConflict, "conflict", "preview changed since preview")
		return
	}
	oldProfiles := d.manager.Profiles()
	gen, err := d.manager.Reload(snap.Config)
	if err != nil {
		d.setReloadError(err)
		writeError(w, http.StatusUnprocessableEntity, "reload", err.Error())
		return
	}
	d.setReloadError(nil)
	d.manager.SetStoreState(snap.State)
	diff, _ := compareProfiles(oldProfiles, snap.Config.Profiles)
	writeJSON(w, http.StatusOK, control.ReloadApply{
		Applied: true, Generation: gen, StoreRevision: snap.Revision, ContentHash: snap.ContentHash, Diff: diff,
	})
}

func (d *Daemon) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req control.TestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid test request")
		return
	}
	start := time.Now()
	var err error
	if req.Draft != nil {
		draft := *req.Draft
		if draft.Name == "" {
			draft.Name = "draft"
		}
		err = db.TestProfile(r.Context(), draft, d.secrets, d.tunnel)
	} else {
		err = d.manager.Test(r.Context(), req.Name)
	}
	res := control.TestResult{Name: req.Name, Draft: req.Draft != nil, OK: err == nil, LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		d.logError("test", err)
		var app *apperrors.Error
		if errors.As(err, &app) {
			res.ErrorKind = string(app.Kind)
		}
		res.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}

func (d *Daemon) handleDatabases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req control.TestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid database list request")
		return
	}
	d.logInfof("databases", "request name=%s draft=%v", req.Name, req.Draft != nil)
	var list *db.DatabaseList
	var err error
	if req.Draft != nil {
		draft := *req.Draft
		if draft.Name == "" {
			draft.Name = "draft"
		}
		list, err = db.ListDatabases(r.Context(), draft, d.secrets, d.tunnel)
	} else {
		list, err = d.manager.ListDatabases(r.Context(), req.Name)
	}
	if err != nil {
		d.logError("databases", err)
		kind := "database"
		var app *apperrors.Error
		if errors.As(err, &app) {
			kind = string(app.Kind)
		}
		writeError(w, http.StatusUnprocessableEntity, kind, err.Error())
		return
	}
	d.logInfof("databases", "listed=%d maintenance=%s", len(list.Databases), list.MaintenanceDatabase)
	writeJSON(w, http.StatusOK, control.DatabaseList{
		Databases:           list.Databases,
		MaintenanceDatabase: list.MaintenanceDatabase,
	})
}

func (d *Daemon) handleTokenRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	tk, err := tokens.Rotate()
	if err != nil {
		d.logError("tokens", err)
		writeError(w, http.StatusInternalServerError, "tokens", err.Error())
		return
	}
	d.mu.Lock()
	d.tokens = tk
	d.mu.Unlock()
	_ = d.writeDescriptor()
	writeJSON(w, http.StatusOK, control.TokenRotateResult{TokenGeneration: tk.Generation})
}

func (d *Daemon) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go func() { _ = d.Stop() }()
}

func (d *Daemon) logInfof(component, format string, args ...any) {
	if d.book != nil {
		d.book.Infof(component, format, args...)
	}
}

func (d *Daemon) logErrorf(component, format string, args ...any) {
	if d.book != nil {
		d.book.Errorf(component, format, args...)
	}
}

func (d *Daemon) logError(component string, err error) {
	if d.book != nil {
		d.book.Error(component, err)
	}
}

func (d *Daemon) setReloadError(err error) {
	if err != nil {
		d.logError("reload", err)
	}
	d.mu.Lock()
	if err == nil {
		d.lastReloadErr = ""
	} else {
		d.lastReloadErr = redact(err.Error())
	}
	d.mu.Unlock()
}

func storeStateOf(err error) string {
	if errors.Is(err, store.ErrCorrupt) {
		return "corrupt"
	}
	return "locked"
}

func redact(s string) string {
	// Control responses never carry raw DB/AWS text. Keep the error kind and a
	// short message; the full detail belongs in the local log.
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

func compareProfiles(old, next []config.Profile) (control.Diff, bool) {
	oldMap := map[string]config.Profile{}
	nextMap := map[string]config.Profile{}
	for _, p := range old {
		oldMap[p.Name] = p
	}
	for _, p := range next {
		nextMap[p.Name] = p
	}
	var diff control.Diff
	for name, p := range nextMap {
		op, ok := oldMap[name]
		if !ok {
			diff.Added = append(diff.Added, name)
			diff.SecurityRelevant = true
			diff.SecurityDetail = append(diff.SecurityDetail, name+" (added)")
			continue
		}
		if !sameJSON(op, p) {
			diff.Changed = append(diff.Changed, name)
			if securityChanged(op, p) {
				diff.SecurityRelevant = true
				diff.SecurityDetail = append(diff.SecurityDetail, name)
			}
		}
	}
	for name := range oldMap {
		if _, ok := nextMap[name]; !ok {
			diff.Removed = append(diff.Removed, name)
			diff.SecurityRelevant = true
			diff.SecurityDetail = append(diff.SecurityDetail, name+" (removed)")
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	sort.Strings(diff.SecurityDetail)
	return diff, diff.SecurityRelevant
}

func sameJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

func securityChanged(a, b config.Profile) bool {
	if a.EngineName() != b.EngineName() {
		return true
	}
	if a.AllowWrites != b.AllowWrites {
		return true
	}
	if a.Credentials.Provider != b.Credentials.Provider || a.Credentials.Password != b.Credentials.Password ||
		a.Credentials.SecretID != b.Credentials.SecretID || a.Credentials.Profile != b.Credentials.Profile ||
		a.Credentials.Region != b.Credentials.Region || a.Credentials.UsernameField != b.Credentials.UsernameField ||
		a.Credentials.PasswordField != b.Credentials.PasswordField || a.Credentials.VersionStage != b.Credentials.VersionStage {
		return true
	}
	ac, bc := a.Connection, b.Connection
	return ac.Host != bc.Host || ac.Port != bc.Port || ac.Database != bc.Database || ac.User != bc.User ||
		ac.SSLMode != bc.SSLMode || ac.SSLRootCert != bc.SSLRootCert || ac.SSLCert != bc.SSLCert || ac.SSLKey != bc.SSLKey ||
		ac.AllowInsecureTunnelTLS != bc.AllowInsecureTunnelTLS || !sameJSON(a.AWS, b.AWS)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, kind, msg string) {
	writeJSON(w, status, control.ErrorEnvelope{Error: control.ErrorBody{Kind: kind, Message: msg}})
}

func PreflightEnv(cfg *config.Config) error {
	for _, p := range cfg.Profiles {
		for _, name := range envRefs(p.Credentials.Password) {
			if _, ok := os.LookupEnv(name); !ok {
				return apperrors.New(apperrors.KindCredentials, p.Name,
					fmt.Sprintf("environment variable %s is not set in the daemon launch environment; export it and restart querion", name))
			}
		}
	}
	return nil
}

func envRefs(s string) []string {
	var out []string
	for {
		start := strings.Index(s, "${")
		if start < 0 {
			return out
		}
		s = s[start+2:]
		end := strings.IndexByte(s, '}')
		if end < 0 {
			return out
		}
		name := s[:end]
		if name != "" {
			out = append(out, name)
		}
		s = s[end+1:]
	}
}

func (d *Daemon) writeDescriptor() error {
	d.mu.RLock()
	tokenGeneration := d.tokens.Generation
	d.mu.RUnlock()
	data, err := json.MarshalIndent(map[string]any{
		"version":             d.version,
		"control_api_version": control.APIVersion,
		"pid":                 os.Getpid(),
		"instance":            d.instance,
		"nonce":               d.nonce,
		"url":                 d.url,
		"port":                d.port,
		"token_generation":    tokenGeneration,
		"started_at":          d.started,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.descriptorPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0600)
	return os.Rename(tmp, d.descriptorPath)
}
