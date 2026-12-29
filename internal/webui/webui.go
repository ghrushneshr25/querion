package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	activitylog "github.com/ghrushneshr25/querion/internal/activity"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/hostutil"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/ui"
)

type Server struct {
	store    store.ConfigStore
	control  *control.Client
	activity *activitylog.Store

	mu         sync.Mutex
	loginToken string
	session    string
	host       string
	port       string

	personalMode     bool
	personalAuth     string // none | password
	personalAuthFile string
	personalSessions map[string]time.Time
	personalMu       sync.Mutex
	personalSettings personalSettings
}

type profileEntry struct {
	Profile         *config.Profile `json:"profile"`
	HasInlineSecret bool            `json:"has_inline_secret"`
	AccessLevel     string          `json:"access_level,omitempty"`
}

type storeState struct {
	State       string `json:"state"`
	Revision    string `json:"revision"`
	ContentHash string `json:"content_hash"`
	Encrypted   bool   `json:"encrypted"`
	Error       string `json:"error,omitempty"`
}

type daemonState struct {
	OK            bool   `json:"ok"`
	Generation    int    `json:"generation,omitempty"`
	Version       string `json:"version,omitempty"`
	StoreRevision string `json:"store_revision,omitempty"`
	StoreState    string `json:"store_state,omitempty"`
	Error         string `json:"error,omitempty"`
}

type stateResponse struct {
	Store    storeState     `json:"store"`
	Daemon   daemonState    `json:"daemon"`
	Profiles []profileEntry `json:"profiles"`
}

func New(st store.ConfigStore, cl *control.Client) (*Server, error) {
	login, err := randomToken()
	if err != nil {
		return nil, err
	}
	session, err := randomToken()
	if err != nil {
		return nil, err
	}
	return &Server{
		store: st, control: cl, loginToken: login, session: session,
		personalSessions: map[string]time.Time{},
		personalSettings: defaultPersonalSettings(),
	}, nil
}

func (s *Server) LoginToken() string { return s.loginToken }

// SetControlToken updates the daemon control client after token rotation.
func (s *Server) SetControlToken(token string) {
	if s.control != nil {
		s.control.SetAdminToken(token)
	}
}

// IsPersonal reports whether the dashboard is running in Personal edition mode.
func (s *Server) IsPersonal() bool { return s.personalMode }

// SetActivity attaches the Personal activity store used by the activity APIs.
func (s *Server) SetActivity(act *activitylog.Store) {
	s.activity = act
	if act == nil {
		return
	}
	s.mu.Lock()
	st := s.personalSettings
	s.mu.Unlock()
	act.SetQueryTextMode(st.QueryTextMode)
	act.SetSlowQueryThresholdMS(st.SlowQueryThresholdMS)
}

// SetPort configures the port used by the host guard. It is retained for
// callers that only need the port; SetAddress also records the bind host.
func (s *Server) SetPort(port string) { s.port = port }

// SetAddress configures the host and port accepted by the host guard.
func (s *Server) SetAddress(host, port string) {
	s.host = host
	s.port = port
}

// Register mounts the dashboard routes on mux. The caller is responsible for
// ensuring the listener host/port is configured via SetAddress and that
// security headers are applied; standalone callers should use Handler.
func (s *Server) Register(mux *http.ServeMux) {
	wrap := s.securityHeaders
	if !s.personalMode {
		mux.Handle("/login", wrap(http.HandlerFunc(s.handleLogin)))
	}
	mux.Handle("/api", wrap(s.requireSession(s.handleAPIRoot)))
	mux.Handle("/api/state", wrap(s.requireSession(s.handleState)))
	mux.Handle("/api/connections", wrap(s.requireSession(s.handleAdd)))
	mux.Handle("/api/connections/update", wrap(s.requireSession(s.handleUpdate)))
	mux.Handle("/api/connections/delete", wrap(s.requireSession(s.handleDelete)))
	mux.Handle("/api/test", wrap(s.requireSession(s.handleTest)))
	mux.Handle("/api/apply", wrap(s.requireSession(s.handleApply)))
	if s.personalMode {
		mux.Handle("/auth/config", wrap(http.HandlerFunc(s.handlePersonalConfig)))
		mux.Handle("/auth/providers", wrap(http.HandlerFunc(s.handlePersonalProviders)))
		mux.Handle("/auth/local/login", wrap(http.HandlerFunc(s.handlePersonalLogin)))
		mux.Handle("/auth/logout", wrap(http.HandlerFunc(s.handlePersonalLogout)))
		mux.Handle("/auth/", wrap(http.HandlerFunc(s.handlePersonalNotFound)))
		mux.Handle("/api/v1/auth/session", wrap(s.requireSession(s.handlePersonalSession)))
		mux.Handle("/api/v1/activity/overview", wrap(s.requireSession(s.handlePersonalOverview)))
		mux.Handle("/api/v1/activity/retention", wrap(s.requireSession(s.handlePersonalRetention)))
		mux.Handle("/api/v1/activity/requests", wrap(s.requireSession(s.handlePersonalActivityRequests)))
		mux.Handle("/api/v1/activity/requests/", wrap(s.requireSession(s.handlePersonalActivityRequestDetail)))
		mux.Handle("/api/v1/activity/executions", wrap(s.requireSession(s.handlePersonalActivityExecutions)))
		mux.Handle("/api/v1/activity/executions/", wrap(s.requireSession(s.handlePersonalActivityExecutionDetail)))
		mux.Handle("/api/v1/activity/audit", wrap(s.requireSession(s.handlePersonalActivityAudit)))
		mux.Handle("/api/v1/platform/status", wrap(s.requireSession(s.handlePersonalStatus)))
		mux.Handle("/api/v1/platform/settings", wrap(s.requireSession(s.handlePersonalSettings)))
		mux.Handle("/api/v1/roles", wrap(s.requireSession(s.handlePersonalRoles)))
		mux.Handle("/api/v1/scopes", wrap(s.requireSession(s.handlePersonalScopes)))
		mux.Handle("/api/v1/aws/profiles", wrap(s.requireSession(s.handleAWSProfiles)))
		mux.Handle("/api/v1/aws/profiles/import", wrap(s.requireSession(s.handleAWSProfileImport)))
		mux.Handle("/api/v1/aws/profiles/", wrap(s.requireSession(s.handleAWSProfileItem)))
		mux.Handle("/api/v1/connections/", wrap(s.requireSession(s.handlePersonalConnectionScoped)))
		mux.Handle("/api/", wrap(s.requireSession(s.handleAPINotFound)))
		mux.Handle("/assets/", wrap(http.HandlerFunc(s.handleAsset)))
		mux.Handle("/", wrap(http.HandlerFunc(s.handleSPA)))
	} else {
		mux.Handle("/api/", wrap(s.requireSession(s.handleAPINotFound)))
		mux.Handle("/assets/", wrap(s.requireSession(s.handleAsset)))
		mux.Handle("/", wrap(s.requireSession(s.handleSPA)))
	}
}

// WrapSession applies host validation, security headers, session auth and
// CSRF checks to an additional API handler mounted by the daemon.
func (s *Server) WrapSession(next http.Handler) http.Handler {
	return s.securityHeaders(s.requireSession(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux)
	return mux
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.personalMode {
			if s.personalAuth == "password" && !s.validPersonalSession(r) {
				if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
					writeError(w, http.StatusUnauthorized, "authentication required")
					return
				}
				http.Error(w, "authentication required", http.StatusUnauthorized)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !personalCSRFOK(r) {
				writeError(w, http.StatusForbidden, "missing X-Querion-UI header or cross-origin request rejected")
				return
			}
			next(w, r)
			return
		}
		c, err := r.Cookie("querion_ui")
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) != 1 {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
				writeError(w, http.StatusUnauthorized, "open the URL printed by `querion ui`")
				return
			}
			http.Error(w, "open the URL printed by `querion ui`", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Querion-UI") != "1" {
				writeError(w, http.StatusForbidden, "missing X-Querion-UI header")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				writeError(w, http.StatusForbidden, "cross-origin request rejected")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := r.URL.Query().Get("token")
	s.mu.Lock()
	want := s.loginToken
	if subtle.ConstantTimeCompare([]byte(token), []byte(want)) == 1 && want != "" {
		s.loginToken = ""
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{
			Name:     "querion_ui",
			Value:    s.session,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   int((12 * time.Hour).Seconds()),
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.mu.Unlock()
	http.Error(w, "invalid or already-used UI token; run `querion ui` again", http.StatusUnauthorized)
}

func (s *Server) handleAPIRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        "querion",
		"api_version": control.APIVersion,
	})
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if !strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	data, err := ui.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ui.ContentType(name))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "." {
		if ui.Exists(name) {
			data, err := ui.ReadFile(name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", ui.ContentType(name))
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(data)
			return
		}
		// Missing files must not be answered with the SPA shell.
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
	}
	data, err := ui.ReadFile("index.html")
	if err != nil {
		http.Error(w, "ui unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	snap, err := s.store.Load()
	resp := stateResponse{Profiles: []profileEntry{}}
	if err != nil {
		resp.Store = storeState{State: "locked", Error: err.Error()}
	} else {
		resp.Store = storeState{
			State: snap.State, Revision: snap.Revision, ContentHash: snap.ContentHash, Encrypted: snap.Encrypted,
		}
		for i := range snap.Config.Profiles {
			p := snap.Config.Profiles[i]
			hasSecret := store.HasInlineSecret(p)
			if hasSecret {
				p.Credentials.Password = ""
				p.Credentials.APIKey = ""
			}
			entry := profileEntry{Profile: &p, HasInlineSecret: hasSecret}
			if s.personalMode {
				entry.AccessLevel = "full"
			}
			resp.Profiles = append(resp.Profiles, entry)
		}
	}
	if s.control != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if st, err := s.control.Status(ctx); err == nil {
			resp.Daemon = daemonState{
				OK: true, Generation: st.Generation, Version: st.Version,
				StoreRevision: st.StoreRevision, StoreState: st.StoreState,
			}
		} else {
			resp.Daemon = daemonState{Error: err.Error()}
		}
	} else {
		resp.Daemon = daemonState{Error: "daemon is not running"}
	}
	writeJSON(w, http.StatusOK, resp)
}

type addRequest struct {
	ExpectedRevision string         `json:"expected_revision"`
	Profile          config.Profile `json:"profile"`
	CloneFrom        string         `json:"clone_from,omitempty"`
}

var errCloneSourceNotFound = errors.New("clone source connection not found")

func (s *Server) copyCloneSecrets(dst *config.Profile, sourceID string) error {
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" || dst == nil {
		return nil
	}
	snap, err := s.store.Load()
	if err != nil {
		return err
	}
	src, ok := findProfile(snap.Config, sourceID, "")
	if !ok {
		return errCloneSourceNotFound
	}
	// Copy stored inline secrets only when the clone stays on the same engine
	// and credential provider; explicitly entered secrets always win.
	if !strings.EqualFold(dst.EngineName(), src.EngineName()) || dst.Credentials.Provider != src.Credentials.Provider {
		return nil
	}
	if dst.Credentials.Password == "" && src.Credentials.Password != "" {
		dst.Credentials.Password = src.Credentials.Password
	}
	if dst.Credentials.APIKey == "" && src.Credentials.APIKey != "" {
		dst.Credentials.APIKey = src.Credentials.APIKey
	}
	return nil
}

func cloneErrorStatus(err error) int {
	if errors.Is(err, errCloneSourceNotFound) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func (s *Server) handleAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req addRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.Profile.ID != "" {
		writeError(w, http.StatusBadRequest, "connection id is assigned by the store")
		return
	}
	if req.CloneFrom != "" {
		if err := s.copyCloneSecrets(&req.Profile, req.CloneFrom); err != nil {
			status := cloneErrorStatus(err)
			if status == http.StatusNotFound {
				writeError(w, status, err.Error())
			} else {
				writeError(w, status, "store unavailable")
			}
			return
		}
	}
	snap, err := s.store.Save(store.Update{
		ExpectedRevision: req.ExpectedRevision,
		Profile:          req.Profile.Name,
		Draft:            &req.Profile,
		Mutate: func(c *config.Config) error {
			if _, exists := c.ProfileByName(req.Profile.Name); exists {
				return fmt.Errorf("connection %q already exists", req.Profile.Name)
			}
			c.Profiles = append(c.Profiles, req.Profile)
			return nil
		},
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.respondSaved(w, r, snap)
}

type updateRequest struct {
	ExpectedRevision string         `json:"expected_revision"`
	ProfileID        string         `json:"profile_id"`
	Profile          config.Profile `json:"profile"`
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req updateRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := s.store.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store unavailable")
		return
	}
	existing, ok := findProfile(current.Config, req.ProfileID, req.Profile.Name)
	if !ok {
		writeError(w, http.StatusNotFound, "connection not found")
		return
	}
	draft := req.Profile
	draft.ID = existing.ID
	if draft.Credentials.Provider == "inline" && draft.Credentials.Password == "" && existing.Credentials.Provider == "inline" {
		draft.Credentials.Password = existing.Credentials.Password
	}
	if draft.Credentials.Password == "-" {
		draft.Credentials.Password = ""
	}
	if draft.Credentials.APIKey == "" && existing.Credentials.APIKey != "" {
		draft.Credentials.APIKey = existing.Credentials.APIKey
	}
	if draft.Credentials.APIKey == "-" {
		draft.Credentials.APIKey = ""
	}
	fp, err := store.Fingerprint(existing)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store unavailable")
		return
	}
	baseName := existing.Name
	snap, err := s.store.Save(store.Update{
		ExpectedRevision: req.ExpectedRevision,
		Profile:          baseName,
		BaseFingerprint:  fp,
		Base:             existing,
		Draft:            &draft,
		Mutate: func(c *config.Config) error {
			for i := range c.Profiles {
				if c.Profiles[i].ID == existing.ID || c.Profiles[i].Name == baseName {
					c.Profiles[i] = draft
					return nil
				}
			}
			return fmt.Errorf("connection %q was removed", baseName)
		},
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.respondSaved(w, r, snap)
}

type deleteRequest struct {
	ExpectedRevision string `json:"expected_revision"`
	ProfileID        string `json:"profile_id"`
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req deleteRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := s.store.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store unavailable")
		return
	}
	existing, ok := findProfile(current.Config, req.ProfileID, "")
	if !ok {
		writeError(w, http.StatusNotFound, "connection not found")
		return
	}
	fp, err := store.Fingerprint(existing)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store unavailable")
		return
	}
	snap, err := s.store.Save(store.Update{
		ExpectedRevision: req.ExpectedRevision,
		Profile:          existing.Name,
		BaseFingerprint:  fp,
		Base:             existing,
		Mutate: func(c *config.Config) error {
			var kept []config.Profile
			for _, p := range c.Profiles {
				if p.ID != existing.ID && p.Name != existing.Name {
					kept = append(kept, p)
				}
			}
			if len(kept) == len(c.Profiles) {
				return fmt.Errorf("connection %q was not found", existing.Name)
			}
			c.Profiles = kept
			return nil
		},
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.respondSaved(w, r, snap)
}

type testRequest struct {
	Profile   *config.Profile `json:"profile"`
	ProfileID string          `json:"profile_id"`
	CloneFrom string          `json:"clone_from,omitempty"`
}

func (s *Server) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req testRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	var p config.Profile
	if req.Profile != nil {
		p = *req.Profile
	} else {
		snap, err := s.store.Load()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store unavailable")
			return
		}
		existing, ok := findProfile(snap.Config, req.ProfileID, "")
		if !ok {
			writeError(w, http.StatusNotFound, "connection not found")
			return
		}
		p = *existing
	}
	if p.Credentials.Provider == "inline" && p.Credentials.Password == "" && p.ID != "" {
		if snap, err := s.store.Load(); err == nil {
			if current, ok := findProfile(snap.Config, p.ID, p.Name); ok && current.Credentials.Provider == "inline" {
				p.Credentials.Password = current.Credentials.Password
			}
		}
	}
	if p.Credentials.APIKey == "" && p.ID != "" {
		if snap, err := s.store.Load(); err == nil {
			if current, ok := findProfile(snap.Config, p.ID, p.Name); ok {
				p.Credentials.APIKey = current.Credentials.APIKey
			}
		}
	}
	if req.Profile != nil && req.CloneFrom != "" {
		if err := s.copyCloneSecrets(&p, req.CloneFrom); err != nil {
			status := cloneErrorStatus(err)
			if status == http.StatusNotFound {
				writeError(w, status, err.Error())
			} else {
				writeError(w, status, "store unavailable")
			}
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	start := time.Now()
	res := control.TestResult{Name: p.Name, Draft: req.Profile != nil, LatencyMS: time.Since(start).Milliseconds()}
	if s.control != nil {
		testReq := control.TestRequest{Name: p.Name}
		if req.Profile != nil {
			testReq.Draft = &p
		}
		out, err := s.control.Test(ctx, testReq)
		if err != nil {
			res.Error = err.Error()
		} else {
			res = *out
		}
	} else {
		err := db.TestProfile(ctx, p, nil, nil)
		res.LatencyMS = time.Since(start).Milliseconds()
		res.OK = err == nil
		if err != nil {
			res.Error = "local test (non-authoritative): " + err.Error()
		}
	}
	writeJSON(w, http.StatusOK, res)
}

type applyRequest struct {
	Revision    string `json:"revision"`
	ContentHash string `json:"content_hash"`
}

func (s *Server) handleApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.control == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon is not running")
		return
	}
	var req applyRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	applied, err := s.control.Apply(ctx, req.Revision, req.ContentHash)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, applied)
}

func (s *Server) respondSaved(w http.ResponseWriter, r *http.Request, snap *store.Snapshot) {
	resp := map[string]any{
		"saved":    true,
		"applied":  false,
		"revision": snap.Revision,
		"state":    snap.State,
	}
	if s.control != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		applied, err := s.control.Apply(ctx, snap.Revision, snap.ContentHash)
		if err != nil {
			resp["apply_error"] = err.Error()
		} else {
			resp["applied"] = true
			resp["generation"] = applied.Generation
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func findProfile(cfg *config.Config, id, name string) (*config.Profile, bool) {
	if cfg == nil {
		return nil, false
	}
	if id != "" {
		if p, ok := cfg.ProfileByID(id); ok {
			return p, true
		}
	}
	if name != "" {
		return cfg.ProfileByName(name)
	}
	return nil, false
}

func (s *Server) hostOK(r *http.Request) bool {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || s.port == "" || port != s.port {
		return false
	}
	switch s.host {
	case "":
		return isLoopbackHost(host)
	case "0.0.0.0", "::", "[::]":
		// The operator explicitly asked to bind all interfaces.
		return true
	default:
		return host == s.host || isLoopbackHost(host)
	}
}

func isLoopbackHost(host string) bool { return hostutil.IsLoopbackHost(host) }

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, out any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeStoreError(w http.ResponseWriter, err error) {
	var conflict *store.Conflict
	if errors.As(err, &conflict) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": conflict.Error(), "revision": conflict.Revision, "profile": conflict.Profile})
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}
