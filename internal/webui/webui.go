package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/store"
)

//go:embed ui.html ui.css ui.js theme.js logo-mark.png logo-full.png
var assets embed.FS

type Server struct {
	store   *store.Store
	control *control.Client

	mu         sync.Mutex
	loginToken string
	session    string
	port       string
}

type profileEntry struct {
	Profile         *config.Profile `json:"profile"`
	HasInlineSecret bool            `json:"has_inline_secret"`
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

func New(st *store.Store, cl *control.Client) (*Server, error) {
	login, err := randomToken()
	if err != nil {
		return nil, err
	}
	session, err := randomToken()
	if err != nil {
		return nil, err
	}
	return &Server{store: st, control: cl, loginToken: login, session: session}, nil
}

func (s *Server) LoginToken() string { return s.loginToken }

func (s *Server) SetPort(port string) { s.port = port }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/api/state", s.requireSession(s.handleState))
	mux.HandleFunc("/api/connections", s.requireSession(s.handleAdd))
	mux.HandleFunc("/api/connections/update", s.requireSession(s.handleUpdate))
	mux.HandleFunc("/api/connections/delete", s.requireSession(s.handleDelete))
	mux.HandleFunc("/api/test", s.requireSession(s.handleTest))
	mux.HandleFunc("/api/apply", s.requireSession(s.handleApply))
	mux.HandleFunc("/ui.css", s.requireSession(s.asset("ui.css", "text/css; charset=utf-8")))
	mux.HandleFunc("/ui.js", s.requireSession(s.asset("ui.js", "application/javascript; charset=utf-8")))
	mux.HandleFunc("/theme.js", s.requireSession(s.asset("theme.js", "application/javascript; charset=utf-8")))
	mux.HandleFunc("/logo.png", s.requireSession(s.asset("logo-mark.png", "image/png")))
	mux.HandleFunc("/logo-full.png", s.requireSession(s.asset("logo-full.png", "image/png")))
	mux.HandleFunc("/", s.requireSession(s.handleIndex))
	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostOK(r, s.port) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("querion_ui")
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) != 1 {
			http.Error(w, "open the URL printed by `querion ui`", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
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

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := assets.ReadFile("ui.html")
	if err != nil {
		http.Error(w, "ui unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) asset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data, err := assets.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	}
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
			}
			resp.Profiles = append(resp.Profiles, profileEntry{Profile: &p, HasInlineSecret: hasSecret})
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
}

func (s *Server) handleAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req addRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.Profile.ID != "" {
		writeError(w, http.StatusBadRequest, "connection id is assigned by the store")
		return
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := s.store.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
	fp, err := store.Fingerprint(existing)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	current, err := s.store.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	existing, ok := findProfile(current.Config, req.ProfileID, "")
	if !ok {
		writeError(w, http.StatusNotFound, "connection not found")
		return
	}
	fp, err := store.Fingerprint(existing)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
}

func (s *Server) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req testRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	var p config.Profile
	if req.Profile != nil {
		p = *req.Profile
	} else {
		snap, err := s.store.Load()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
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
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	start := time.Now()
	res := control.TestResult{Name: p.Name, Draft: req.Profile != nil, LatencyMS: time.Since(start).Milliseconds()}
	if s.control != nil {
		out, err := s.control.Test(ctx, control.TestRequest{Name: p.Name, Draft: &p})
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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

func hostOK(r *http.Request, port string) bool {
	host, p, err := net.SplitHostPort(r.Host)
	if err != nil || p != port {
		return false
	}
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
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
