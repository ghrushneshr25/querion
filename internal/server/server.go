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
	"strings"
	"sync"
	"time"

	activitylog "github.com/ghrushneshr25/querion/internal/activity"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/hostutil"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secrets"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/ghrushneshr25/querion/internal/logbook"
	"github.com/ghrushneshr25/querion/internal/mcp"
	"github.com/ghrushneshr25/querion/internal/platform"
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
	Store   store.ConfigStore
	Tokens  *tokens.Set
	Logger  *log.Logger
	// Platform enables the Commercial platform mode (PostgreSQL + RBAC +
	// activity/retention + local/SSO authentication).
	Platform *platform.App
	// OpenSearch optionally overrides the OpenSearch manager (tests/embedding).
	OpenSearch *opensearch.Manager
	// PersonalAuth enables the Personal edition dashboard auth mode ("none" or
	// "password") backed by the local SQLite store.
	PersonalAuth     string
	PersonalAuthFile string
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
	store          store.ConfigStore
	platform       *platform.App
	platformUI     *platform.HTTPServer
	manager        *db.Manager
	opensearch     *opensearch.Manager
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
	activity       *activitylog.Store
	lock           *startLock
	descriptorPath string
	logger         *log.Logger
	book           *logbook.Logger
	storeClose     func()
	secrets        *secrets.Resolver
	tunnel         registry.TunnelRunner
	workerCtx      context.Context
	workerCancel   context.CancelFunc
	workerWG       sync.WaitGroup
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
	if opts.Store == nil && opts.Platform != nil {
		opts.Store = opts.Platform.Connections
	}
	var storeClose func()
	if opts.Store == nil {
		if dsn := store.PersonalStoreURL(); dsn != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			pgStore, err := store.NewPostgres(ctx, dsn, store.FileKeyProvider{})
			cancel()
			if err != nil {
				return nil, err
			}
			opts.Store = pgStore
			storeClose = pgStore.Close
		} else {
			opts.Store = store.New(filepath.Join(qdir, "connections.db"), store.FileKeyProvider{})
		}
	}
	keepStore := false
	defer func() {
		if !keepStore && storeClose != nil {
			storeClose()
		}
	}()
	var activityStore *activitylog.Store
	if opts.Platform == nil {
		var activityErr error
		if dsn := store.PersonalStoreURL(); dsn != "" {
			openCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			activityStore, activityErr = activitylog.OpenPostgres(openCtx, dsn)
			cancel()
		} else {
			activityStore, activityErr = activitylog.Open(filepath.Join(qdir, "activity.db"))
		}
		if activityErr != nil {
			book.Error("activity", activityErr)
			activityStore, activityErr = activitylog.Open(filepath.Join(qdir, "activity.db"))
			if activityErr != nil {
				book.Error("activity", activityErr)
				activityStore = nil
			}
		}
		if activityStore != nil {
			legacy := filepath.Join(qdir, "activity.json")
			if _, statErr := os.Stat(legacy); statErr == nil {
				if err := activityStore.ImportLegacyJSON(legacy); err != nil {
					book.Error("activity", err)
				} else {
					_ = os.Rename(legacy, legacy+".migrated")
				}
			}
		}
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
	} else if opts.Platform != nil {
		// Platform mode: local static MCP/admin tokens are not exposed.
		// A random in-process admin token is used only for internal control calls;
		// operators may pin it with QUERION_TOKEN for local CLI control access.
		tk, err = tokens.New()
		if err != nil {
			book.Error("server", err)
			lock.release()
			return nil, err
		}
		if envToken := strings.TrimSpace(os.Getenv("QUERION_TOKEN")); envToken != "" {
			tk.Admin = envToken
		}
		opts.Tokens = &tk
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
	openSearchMgr := opts.OpenSearch
	if openSearchMgr == nil {
		openSearchMgr = opensearch.NewManager(opts.Store)
	}
	listener, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		book.Error("server", err)
		mgr.Close()
		lock.release()
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	controlURL := "http://" + net.JoinHostPort(hostutil.PublicHost(bindHost), fmt.Sprint(port))
	if opts.Platform != nil && strings.TrimSpace(opts.Platform.Cfg.PublicURL) == "" {
		opts.Platform.Cfg.PublicURL = controlURL
	}
	d := &Daemon{
		store:          opts.Store,
		platform:       opts.Platform,
		manager:        mgr,
		opensearch:     openSearchMgr,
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
		activity:       activityStore,
		storeClose:     storeClose,
		secrets:        opts.Secrets,
		tunnel:         opts.Tunnel,
		workerCtx:      context.Background(),
		workerCancel:   func() {},
	}
	if opts.UI {
		if opts.Platform != nil {
			uiSrv := platform.NewHTTPServer(opts.Platform, control.New(d.url, tk.Admin))
			uiSrv.Logger = opts.Logger
			uiSrv.SetAddress(d.host, fmt.Sprint(port))
			d.platformUI = uiSrv
		} else {
			uiSrv, uiErr := webui.New(opts.Store, control.New(d.url, tk.Admin))
			if uiErr != nil {
				_ = listener.Close()
				mgr.Close()
				lock.release()
				return nil, uiErr
			}
			if opts.PersonalAuth != "" {
				if err := uiSrv.ConfigurePersonal(opts.PersonalAuth, opts.PersonalAuthFile); err != nil {
					_ = listener.Close()
					mgr.Close()
					lock.release()
					return nil, err
				}
			}
			uiSrv.SetActivity(activityStore)
			uiSrv.SetAddress(d.host, fmt.Sprint(port))
			d.ui = uiSrv
		}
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
	if opts.Platform != nil {
		d.workerCtx, d.workerCancel = context.WithCancel(context.Background())
		d.workerWG.Add(1)
		go d.platformWorker()
	}
	keepBook = true
	keepStore = true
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
func (d *Daemon) UIEnabled() bool { return d.ui != nil || d.platformUI != nil }

// PersonalUI reports whether the dashboard uses Personal edition auth.
func (d *Daemon) PersonalUI() bool { return d.ui != nil && d.ui.IsPersonal() }

// UIBaseURL returns the dashboard base URL for platform/SSO mode.
func (d *Daemon) UIBaseURL() string {
	if d.platformUI == nil {
		return ""
	}
	return "http://" + net.JoinHostPort(hostutil.PublicHost(d.host), fmt.Sprint(d.port))
}

// UILoginToken returns the one-time dashboard login token when UI is enabled.
// In platform (SSO) mode there is no one-time token; it returns empty.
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

func isLoopbackHost(host string) bool { return hostutil.IsLoopbackHost(host) }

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
		if d.workerCancel != nil {
			d.workerCancel()
		}
		d.workerWG.Wait()
		_ = d.manager.Close()
		if d.opensearch != nil {
			d.opensearch.Close()
		}
		if d.storeClose != nil {
			d.storeClose()
		}
		d.logInfof("server", "daemon stopped")
		d.removeOwnDescriptor()
		if d.lock != nil {
			d.lock.release()
		}
		if d.activity != nil {
			_ = d.activity.Close()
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
	mcpServer := mcp.NewServer(d.manager, d.opensearch)
	stream := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return mcpServer
	}, &sdkmcp.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute})

	mux := http.NewServeMux()
	mux.HandleFunc("/health", d.hostGuard(d.handleHealth))
	mcpHandler := http.Handler(stream)
	if d.platform == nil && d.activity != nil {
		mcpHandler = d.personalActivityMiddleware("mcp", mcpHandler)
	}
	mux.Handle("/mcp", d.protect(d.verifier(true), mcpHandler))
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
	if d.platformUI != nil {
		d.platformUI.Register(mux)
	}
	if d.opensearch != nil {
		osHandler := d.openSearchHandler()
		if d.platformUI != nil {
			mux.Handle("/api/connections/", d.platformUI.WrapAuthenticated(osHandler))
		} else if d.ui != nil {
			mux.Handle("/api/connections/", d.ui.WrapSession(osHandler))
		}
	}
	integrationsHandler := http.HandlerFunc(d.handleIntegrationsAPI)
	if d.platformUI != nil {
		wrapped := d.platformUI.WrapAuthenticated(integrationsHandler)
		mux.Handle("/api/integrations", wrapped)
		mux.Handle("/api/v1/integrations", wrapped)
	} else if d.ui != nil {
		wrapped := d.ui.WrapSession(integrationsHandler)
		mux.Handle("/api/integrations", wrapped)
		mux.Handle("/api/v1/integrations", wrapped)
	} else {
		wrapped := d.protect(d.verifier(false), integrationsHandler)
		mux.Handle("/api/integrations", wrapped)
		mux.Handle("/api/v1/integrations", wrapped)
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

type statusWriter struct {
	http.ResponseWriter
	status int
}

type challengeWriter struct{ http.ResponseWriter }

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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, kind, msg string) {
	writeJSON(w, status, control.ErrorEnvelope{Error: control.ErrorBody{Kind: kind, Message: msg}})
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
