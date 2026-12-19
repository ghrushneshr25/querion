package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/hostutil"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/ui"
	"github.com/google/uuid"
)

type HTTPServer struct {
	App     *App
	Control *control.Client
	Logger  *log.Logger
	host    string
	port    string
}

func NewHTTPServer(app *App, cl *control.Client) *HTTPServer {
	return &HTTPServer{App: app, Control: cl, Logger: log.Default()}
}

func (h *HTTPServer) logError(r *http.Request, operation string, err error) {
	if err == nil {
		return
	}
	logger := h.Logger
	if logger == nil {
		logger = log.Default()
	}
	if r != nil {
		logger.Printf("platform %s %s (%s): %v", r.Method, r.URL.Path, operation, err)
		return
	}
	logger.Printf("platform (%s): %v", operation, err)
}

// audit records an audit event and logs persistence failures with request
// context instead of silently discarding them.
func (h *HTTPServer) audit(r *http.Request, ev AuditEvent) {
	if err := h.App.AppendAudit(r.Context(), ev); err != nil {
		h.logError(r, "audit "+ev.Operation, err)
	}
}

func (h *HTTPServer) writeInternalError(w http.ResponseWriter, r *http.Request, status int, code, message string, err error) {
	h.logError(r, code, err)
	writeError(w, status, code, message)
}

// clientErrorMessage keeps domain validation messages but hides database,
// driver, and network error details from API clients.
func clientErrorMessage(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	type sqlStater interface{ SQLState() string }
	var st sqlStater
	if errors.As(err, &st) {
		return fallback
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"pgx", "sqlstate", "dial tcp", "connection refused", "connection reset",
		"i/o timeout", "no such host", "password authentication failed",
		"failed to connect", "store locked", "store corrupt",
	} {
		if strings.Contains(msg, marker) {
			return fallback
		}
	}
	return sanitizeError(err.Error())
}

func (h *HTTPServer) SetAddress(host, port string) { h.host, h.port = host, port }

// SetControlToken updates the daemon control client after token rotation.
func (h *HTTPServer) SetControlToken(token string) {
	if h.Control != nil {
		h.Control.SetAdminToken(token)
	}
}

func (h *HTTPServer) Register(mux *http.ServeMux) {
	h.register(mux, "/auth/config", h.handleAuthConfig, false)
	h.register(mux, "/auth/providers", h.handleProviders, false)
	h.register(mux, "/auth/local/login", h.handleLocalLogin, false)
	h.register(mux, "/auth/oidc/", h.handleOIDC, false)
	h.register(mux, "/auth/logout", h.handleLogout, false)
	h.register(mux, "/api/v1/auth/session", h.handleSession, true)
	h.register(mux, "/api/v1/account/mcp-credentials", h.handleMCPCredentials, true)
	h.register(mux, "/api/v1/account/mcp-credentials/", h.handleMCPCredentialByID, true)
	h.register(mux, "/api/v1/platform/status", h.handlePlatformStatus, true)
	h.register(mux, "/api/v1/platform/settings", h.handleSettings, true)
	h.register(mux, "/api/v1/roles", h.handleRoles, true)
	h.register(mux, "/api/v1/roles/", h.handleRoleByName, true)
	h.register(mux, "/api/v1/scopes", h.handleScopes, true)
	h.register(mux, "/api/v1/activity/overview", h.handleOverview, true)
	h.register(mux, "/api/v1/activity/requests", h.handleActivityRequests, true)
	h.register(mux, "/api/v1/activity/requests/", h.handleActivityRequestDetail, true)
	h.register(mux, "/api/v1/activity/executions", h.handleActivityExecutions, true)
	h.register(mux, "/api/v1/activity/executions/", h.handleActivityExecutionDetail, true)
	h.register(mux, "/api/v1/activity/audit", h.handleActivityAudit, true)
	h.register(mux, "/api/v1/activity/retention", h.handleRetention, true)
	h.register(mux, "/api/v1/connections/", h.handleConnectionScoped, true)
	h.register(mux, "/api/state", h.handleState, true)
	h.register(mux, "/api/connections", h.handleConnections, true)
	h.register(mux, "/api/connections/update", h.handleConnections, true)
	h.register(mux, "/api/connections/delete", h.handleConnections, true)
	h.register(mux, "/api/test", h.handleTest, true)
	h.register(mux, "/api/apply", h.handleApply, true)
	h.register(mux, "/api/", func(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found", "code": "not_found"})
	}, true)
	wrapped := h.securityHeaders(http.HandlerFunc(h.handleAsset))
	mux.Handle("/assets/", wrapped)
	wrappedSPA := h.securityHeaders(http.HandlerFunc(h.handleSPA))
	mux.Handle("/", wrappedSPA)
}

// WrapAuthenticated applies host validation, security headers, platform
// authentication, CSRF checks, request auditing, and context enrichment to an
// API handler (for example the OpenSearch REST surface).
func (h *HTTPServer) WrapAuthenticated(next http.Handler) http.Handler {
	return h.securityHeaders(h.requireAuth(func(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
		next.ServeHTTP(w, r)
	}))
}

func (h *HTTPServer) register(mux *http.ServeMux, pattern string, fn func(http.ResponseWriter, *http.Request, Actor, string, bool), auth bool) {
	var handler http.Handler
	if auth {
		handler = h.requireAuth(fn)
	} else {
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fn(w, r, Actor{}, "", false)
		})
	}
	mux.Handle(pattern, h.securityHeaders(handler))
}

func (h *HTTPServer) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.hostOK(r) {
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

func (h *HTTPServer) hostOK(r *http.Request) bool {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || h.port == "" || port != h.port {
		return false
	}
	switch h.host {
	case "", "127.0.0.1", "localhost", "::1":
		return hostutil.IsLoopbackHost(host)
	case "0.0.0.0", "::", "[::]":
		return true
	default:
		return host == h.host || hostutil.IsLoopbackHost(host)
	}
}

func clientMeta(r *http.Request) AuthMeta {
	ua := r.UserAgent()
	if len(ua) > 512 {
		ua = ua[:512]
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return AuthMeta{SourceIP: ip, UserAgent: ua}
}

func (h *HTTPServer) authenticateRequest(r *http.Request) (Actor, string, bool, error) {
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(ah), "bearer ") {
		raw := strings.TrimSpace(ah[len("Bearer "):])
		if raw == "" {
			return Actor{}, "", false, ErrUnauthenticated
		}
		actor, err := h.App.AuthenticateBearer(r.Context(), raw)
		if err != nil {
			return Actor{}, "", false, err
		}
		actor.ClientID = clientIDForBearer(r, actor)
		return actor, "", false, nil
	}
	if c, err := r.Cookie("querion_session"); err == nil && c.Value != "" {
		actor, _, err := h.App.AuthenticateSession(r.Context(), c.Value)
		if err != nil {
			return Actor{}, "", true, err
		}
		return actor, c.Value, true, nil
	}
	return Actor{}, "", false, ErrUnauthenticated
}

func clientIDForBearer(r *http.Request, actor Actor) string {
	if actor.ClientID != "" {
		return actor.ClientID
	}
	return actor.Subject
}

func csrfOK(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	if r.Header.Get("X-Querion-UI") != "1" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != "http://"+r.Host && origin != "https://"+r.Host {
			return false
		}
	}
	return true
}

type platformStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *platformStatusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *platformStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *platformStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (h *HTTPServer) requireAuth(fn func(http.ResponseWriter, *http.Request, Actor, string, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, raw, viaCookie, err := h.authenticateRequest(r)
		if err != nil {
			h.audit(r, AuditEvent{EventType: "auth", Operation: "api.authenticate", Status: "failure", Protocol: protocolFor(r),
				ActorType: "service_account", Subject: "anonymous", ClientID: "anonymous", SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent})
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		if viaCookie && !csrfOK(r) {
			writeError(w, http.StatusForbidden, "csrf", "missing X-Querion-UI header or cross-origin request rejected")
			return
		}
		meta := clientMeta(r)
		meta.Protocol = protocolFor(r)
		meta.ClientID = actor.ClientID
		reqID, err := h.App.StartRequest(r.Context(), meta.Protocol, r.Method+" "+r.URL.Path, r.URL.Path, meta)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "audit_unavailable", "activity persistence unavailable")
			return
		}
		ctx := h.App.EnrichContext(r.Context(), actor, reqID)
		ctx = WithProtocol(ctx, meta.Protocol)
		ctx, outcome := WithRequestOutcome(ctx)
		r = r.WithContext(ctx)
		sw := &platformStatusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			status := "success"
			code, details := "", ""
			if outcomeStatus, c, d := outcome.Get(); outcomeStatus != "" {
				status, code, details = outcomeStatus, c, d
			}
			if sw.status >= 400 {
				if status == "success" {
					status = "failure"
				}
				if sw.status == http.StatusForbidden || sw.status == http.StatusUnauthorized {
					status = "denied"
				}
			}
			if err := h.App.FinishRequestBounded(ctx, reqID, actor, status, sw.status, "", code, details); err != nil {
				h.logError(r, "finish_request", err)
			}
		}()
		fn(sw, r, actor, raw, viaCookie)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": message, "code": code})
}

func decodeJSON(r *http.Request, out any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(out)
}

func scopeDenied(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUnauthenticated) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return true
	}
	if errors.Is(err, ErrPolicy) {
		writeError(w, http.StatusForbidden, "policy", err.Error())
		return true
	}
	writeError(w, http.StatusForbidden, "forbidden", err.Error())
	return true
}

func (h *HTTPServer) requireScope(w http.ResponseWriter, r *http.Request, actor Actor, scope Capability) bool {
	if err := h.App.Authz.Authorize(actor, scope, Resource{}); err != nil {
		h.audit(r, AuditEvent{EventType: "authorization", Operation: string(scope), Status: "denied", Protocol: protocolFor(r),
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
		return !scopeDenied(w, err)
	}
	return true
}

func protocolFor(r *http.Request) string {
	if r.URL.Path == "/mcp" {
		return "mcp"
	}
	return "http"
}

// --- BFF authentication routes (local password + direct OIDC SSO) ---

func (h *HTTPServer) setSessionCookie(w http.ResponseWriter, raw string) {
	st, _ := h.App.GetSettings(context.Background())
	if st.SessionTTLSeconds <= 0 {
		st.SessionTTLSeconds = 43200
	}
	http.SetCookie(w, &http.Cookie{
		Name: "querion_session", Value: raw, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: h.App.Cfg.CookieSecure, MaxAge: st.SessionTTLSeconds,
	})
}

func (h *HTTPServer) handleAuthConfig(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var users int
	if err := h.App.S.Pool.QueryRow(r.Context(), `SELECT count(*) FROM users`).Scan(&users); err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	sso, ssoEnabled := h.App.ssoConfig()
	out := map[string]any{
		"edition": "commercial", "provider": "local", "auth_mode": "local",
		"allow_local_auth": h.App.Cfg.Auth.Local.IsEnabled(), "setup_required": users == 0,
		"sso_enabled": ssoEnabled,
	}
	if ssoEnabled {
		out["sso_name"] = sso.Name
		out["sso_slug"] = sso.Slug
		out["sso_start_url"] = "/auth/oidc/" + sso.Slug + "/start"
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *HTTPServer) handleProviders(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	items := []map[string]any{}
	if s, ok := h.App.ssoConfig(); ok {
		items = append(items, map[string]any{"slug": s.Slug, "name": s.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "providers": items})
}

func (h *HTTPServer) handleLocalLogin(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid request")
		return
	}
	login := req.Username
	if login == "" {
		login = req.Email
	}
	raw, claims, err := h.App.LoginLocal(r.Context(), login, req.Password, clientMeta(r))
	if err != nil {
		h.audit(r, AuditEvent{EventType: "auth", Operation: "local.login", Status: "failure", Protocol: "http",
			ActorType: "service_account", Subject: "anonymous", ClientID: "local", SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent})
		writeError(w, http.StatusUnauthorized, "unauthorized", clientErrorMessage(err, "invalid credentials"))
		return
	}
	h.audit(r, AuditEvent{EventType: "auth", Operation: "local.login", Status: "success", Protocol: "http",
		ActorType: "user", Subject: claims.Subject, ClientID: "local", SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent,
		Metadata: json.RawMessage(`{"roles":` + mustJSON(claims.Roles) + `}`)})
	h.setSessionCookie(w, raw)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *HTTPServer) handleOIDC(w http.ResponseWriter, r *http.Request, _ Actor, _ string, _ bool) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/auth/oidc/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	slug := parts[0]
	switch parts[1] {
	case "start":
		authURL, state, err := h.App.StartSSOLogin(r.Context(), slug)
		if err != nil {
			http.Redirect(w, r, "/login?error="+url.QueryEscape("SSO provider unavailable"), http.StatusFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "querion_auth_state", Value: state, Path: "/auth", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: h.App.Cfg.CookieSecure, MaxAge: 600})
		http.Redirect(w, r, authURL, http.StatusFound)
	case "callback":
		if e := r.URL.Query().Get("error"); e != "" {
			http.Redirect(w, r, "/login?error="+url.QueryEscape(e), http.StatusFound)
			return
		}
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		var stateCookie string
		if c, err := r.Cookie("querion_auth_state"); err == nil {
			stateCookie = c.Value
		}
		raw, claims, err := h.App.CompleteSSOLogin(r.Context(), slug, code, state, stateCookie, clientMeta(r))
		if err != nil {
			h.logError(r, "sso.callback", err)
			h.audit(r, AuditEvent{EventType: "auth", Operation: "sso.callback", Status: "failure", Protocol: "http",
				ActorType: "service_account", Subject: "anonymous", ClientID: slug, SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent})
			http.Redirect(w, r, "/login?error="+url.QueryEscape("SSO authentication failed"), http.StatusFound)
			return
		}
		h.audit(r, AuditEvent{EventType: "auth", Operation: "sso.callback", Status: "success", Protocol: "http",
			ActorType: "user", Subject: claims.Subject, ClientID: claims.ClientID, SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent,
			Metadata: json.RawMessage(`{"roles":` + mustJSON(claims.Roles) + `}`)})
		http.SetCookie(w, &http.Cookie{Name: "querion_auth_state", Value: "", Path: "/auth", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: h.App.Cfg.CookieSecure})
		h.setSessionCookie(w, raw)
		http.Redirect(w, r, "/", http.StatusFound)
	default:
		writeError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func (h *HTTPServer) handleLogout(w http.ResponseWriter, r *http.Request, actor Actor, rawToken string, viaCookie bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	if viaCookie && !csrfOK(r) {
		writeError(w, http.StatusForbidden, "csrf", "missing X-Querion-UI header or cross-origin request rejected")
		return
	}
	actor, raw, _, err := h.authenticateRequest(r)
	if err == nil && raw != "" {
		if err := h.App.LogoutSession(r.Context(), raw); err != nil {
			h.logError(r, "logout", err)
		}
		h.audit(r, AuditEvent{EventType: "auth", Operation: "logout", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent})
	}
	http.SetCookie(w, &http.Cookie{Name: "querion_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: h.App.Cfg.CookieSecure})
	_ = rawToken
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "redirect_url": "/login"})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (h *HTTPServer) handleSession(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	caps := make([]string, 0, len(AllCapabilities)+1)
	if actor.IsAdmin() {
		for _, c := range AllCapabilities {
			caps = append(caps, string(c))
		}
		caps = append(caps, "*")
	} else {
		for s := range actor.Scopes {
			caps = append(caps, s)
		}
		sort.Strings(caps)
	}
	connectionAccess := map[string]string{}
	if snap, err := h.App.Connections.Load(); err == nil && snap.Config != nil {
		for _, p := range snap.Config.Profiles {
			level, err := h.App.ResolveConnectionAccess(r.Context(), actor, p.ID)
			if err == nil && level != AccessNone {
				connectionAccess[p.ID] = string(level)
			}
		}
	}
	actorType := string(actor.Type)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"actor": map[string]any{
			"type": actorType, "subject": actor.Subject, "username": actor.Username, "email": actor.Email,
			"display_name": actor.DisplayName, "client_id": actor.ClientID, "roles": actor.Roles,
		},
		"edition":           "commercial",
		"roles":             actor.Roles,
		"capabilities":      caps,
		"scopes":            caps,
		"connection_access": connectionAccess,
		"allow_local_auth":  true,
	})
}

// --- Static / SPA ---

func (h *HTTPServer) handleAsset(w http.ResponseWriter, r *http.Request) {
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

func (h *HTTPServer) handleSPA(w http.ResponseWriter, r *http.Request) {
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

// --- Legacy dashboard API (/api/state, /api/connections*, /api/test, /api/apply) ---

func (h *HTTPServer) visibleProfiles(ctx context.Context, actor Actor, cfg *config.Config) ([]*config.Profile, error) {
	if actor.IsAdmin() {
		out := make([]*config.Profile, 0, len(cfg.Profiles))
		for i := range cfg.Profiles {
			p := cfg.Profiles[i]
			out = append(out, &p)
		}
		return out, nil
	}
	ids, err := h.App.AccessibleConnectionIDs(ctx, actor)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	var out []*config.Profile
	for i := range cfg.Profiles {
		p := cfg.Profiles[i]
		if set[p.ID] {
			out = append(out, &p)
		}
	}
	return out, nil
}

func (h *HTTPServer) handleState(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	if !h.requireScope(w, r, actor, CapConnectionRead) {
		return
	}
	snap, err := h.App.Connections.Load()
	resp := map[string]any{"profiles": []any{}}
	st := map[string]any{"encrypted": true}
	daemon := map[string]any{"ok": false}
	if err != nil {
		h.logError(r, "state load", err)
		st["state"] = "unavailable"
		st["error"] = "store unavailable"
	} else {
		st["state"] = snap.State
		st["revision"] = snap.Revision
		st["content_hash"] = snap.ContentHash
		visible, err := h.visibleProfiles(r.Context(), actor, snap.Config)
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		ids := make([]string, 0, len(visible))
		for _, p := range visible {
			ids = append(ids, p.ID)
		}
		levels, err := h.App.ResolveConnectionAccessBatch(r.Context(), actor, ids)
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		entries := make([]map[string]any, 0, len(visible))
		for _, p := range visible {
			cp := *p
			hasSecret := store.HasInlineSecret(cp)
			if hasSecret {
				cp.Credentials.Password = ""
				cp.Credentials.APIKey = ""
			}
			level := levels[cp.ID]
			pm := map[string]any{}
			if raw, err := json.Marshal(cp); err == nil {
				_ = json.Unmarshal(raw, &pm)
			} else {
				h.logError(r, "state profile", err)
			}
			pm["access_level"] = string(level)
			entries = append(entries, map[string]any{"profile": pm, "has_inline_secret": hasSecret, "access_level": string(level)})
		}
		resp["profiles"] = entries
	}
	if h.Control != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if status, err := h.Control.Status(ctx); err == nil {
			daemon = map[string]any{"ok": true, "generation": status.Generation, "version": status.Version,
				"store_revision": status.StoreRevision, "store_state": status.StoreState}
		} else {
			daemon["error"] = "daemon unavailable"
		}
	} else {
		daemon["error"] = "daemon is not running"
	}
	resp["store"] = st
	resp["daemon"] = daemon
	writeJSON(w, http.StatusOK, resp)
}

type addReq struct {
	ExpectedRevision string         `json:"expected_revision"`
	Profile          config.Profile `json:"profile"`
}

type updateReq struct {
	ExpectedRevision string         `json:"expected_revision"`
	ProfileID        string         `json:"profile_id"`
	Profile          config.Profile `json:"profile"`
}

type deleteReq struct {
	ExpectedRevision string `json:"expected_revision"`
	ProfileID        string `json:"profile_id"`
}

func (h *HTTPServer) handleConnections(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	switch r.URL.Path {
	case "/api/connections":
		if !h.requireScope(w, r, actor, CapConnectionManage) {
			return
		}
		var req addReq
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		if req.Profile.ID != "" {
			writeError(w, http.StatusBadRequest, "validation", "connection id is assigned by the store")
			return
		}
		snap, err := h.App.Connections.Save(store.Update{
			ExpectedRevision: req.ExpectedRevision, Profile: req.Profile.Name, Draft: &req.Profile,
			Mutate: func(c *config.Config) error {
				if _, ok := c.ProfileByName(req.Profile.Name); ok {
					return fmt.Errorf("connection %q already exists", req.Profile.Name)
				}
				c.Profiles = append(c.Profiles, req.Profile)
				return nil
			},
		})
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		h.afterSave(r, actor, "connection.add", req.Profile.ID, snap)
		h.respondSaved(w, r, actor, snap)
	case "/api/connections/update":
		var req updateReq
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		current, err := h.App.Connections.Load()
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		existing, ok := findProfile(current.Config, req.ProfileID, req.Profile.Name)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "connection not found")
			return
		}
		if err := h.App.AuthorizeConnection(r.Context(), actor, CapConnectionManage, existing.ID, existing.AllowWrites); err != nil {
			_ = scopeDenied(w, err)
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
		oldWrites := existing.WritesAllowed()
		fp, _ := store.Fingerprint(existing)
		snap, err := h.App.Connections.Save(store.Update{
			ExpectedRevision: req.ExpectedRevision, Profile: existing.Name, BaseFingerprint: fp, Base: existing, Draft: &draft,
			Mutate: func(c *config.Config) error {
				for i := range c.Profiles {
					if c.Profiles[i].ID == existing.ID || c.Profiles[i].Name == existing.Name {
						c.Profiles[i] = draft
						return nil
					}
				}
				return fmt.Errorf("connection %q was removed", existing.Name)
			},
		})
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		h.afterSave(r, actor, "connection.update", existing.ID, snap)
		if existing.IsOpenSearch() && oldWrites != draft.AllowWrites {
			h.audit(r, AuditEvent{EventType: "configuration", Operation: "opensearch.allow_writes.update", Status: "success", Protocol: "http",
				ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, ConnectionID: existing.ID,
				Metadata: json.RawMessage(`{"old_allow_writes":` + fmt.Sprint(oldWrites) + `,"new_allow_writes":` + fmt.Sprint(draft.AllowWrites) + `}`)})
		}
		h.respondSaved(w, r, actor, snap)
	case "/api/connections/delete":
		var req deleteReq
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		current, err := h.App.Connections.Load()
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		existing, ok := findProfile(current.Config, req.ProfileID, "")
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "connection not found")
			return
		}
		if err := h.App.AuthorizeConnection(r.Context(), actor, CapConnectionManage, existing.ID, existing.AllowWrites); err != nil {
			_ = scopeDenied(w, err)
			return
		}
		fp, _ := store.Fingerprint(existing)
		snap, err := h.App.Connections.Save(store.Update{
			ExpectedRevision: req.ExpectedRevision, Profile: existing.Name, BaseFingerprint: fp, Base: existing,
			Mutate: func(c *config.Config) error {
				var kept []config.Profile
				for _, p := range c.Profiles {
					if p.ID != existing.ID {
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
			h.writeStoreError(w, r, err)
			return
		}
		h.afterSave(r, actor, "connection.delete", existing.ID, snap)
		h.respondSaved(w, r, actor, snap)
	}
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

func (h *HTTPServer) writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	var c *store.Conflict
	if errors.As(err, &c) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": c.Error(), "code": "conflict", "revision": c.Revision, "profile": c.Profile})
		return
	}
	h.logError(r, "store", err)
	writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "request could not be saved"))
}

func (h *HTTPServer) afterSave(r *http.Request, actor Actor, op, connectionID string, snap *store.Snapshot) {
	h.audit(r, AuditEvent{EventType: "connection_management", Operation: op, Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, ConnectionID: connectionID,
		SourceIP: clientMeta(r).SourceIP, UserAgent: clientMeta(r).UserAgent,
		Metadata: json.RawMessage(`{"revision":` + mustJSON(snap.Revision) + `}`)})
}

func (h *HTTPServer) respondSaved(w http.ResponseWriter, r *http.Request, actor Actor, snap *store.Snapshot) {
	resp := map[string]any{"saved": true, "applied": false, "revision": snap.Revision, "state": snap.State}
	if h.Control != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		applied, err := h.Control.Apply(ctx, snap.Revision, snap.ContentHash)
		if err != nil {
			h.logError(r, "apply", err)
			resp["apply_error"] = "apply failed"
		} else {
			resp["applied"] = true
			resp["generation"] = applied.Generation
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *HTTPServer) handleTest(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req struct {
		Profile   *config.Profile `json:"profile"`
		ProfileID string          `json:"profile_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid request")
		return
	}
	var p config.Profile
	if req.Profile != nil {
		if err := h.App.Authz.Authorize(actor, CapConnectionManage, Resource{}); err != nil {
			scopeDenied(w, err)
			return
		}
		p = *req.Profile
	} else {
		snap, err := h.App.Connections.Load()
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		existing, ok := findProfile(snap.Config, req.ProfileID, "")
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "connection not found")
			return
		}
		if err := h.App.AuthorizeConnection(r.Context(), actor, CapConnectionExecuteRead, existing.ID, existing.AllowWrites); err != nil {
			_ = scopeDenied(w, err)
			return
		}
		p = *existing
	}
	if p.Credentials.Provider == "inline" && p.Credentials.Password == "" && req.Profile == nil && p.ID != "" {
		if snap, err := h.App.Connections.Load(); err == nil {
			if cur, ok := findProfile(snap.Config, p.ID, p.Name); ok && cur.Credentials.Provider == "inline" {
				p.Credentials.Password = cur.Credentials.Password
			}
		}
	}
	if p.Credentials.APIKey == "" && p.ID != "" {
		if snap, err := h.App.Connections.Load(); err == nil {
			if cur, ok := findProfile(snap.Config, p.ID, p.Name); ok {
				p.Credentials.APIKey = cur.Credentials.APIKey
			}
		}
	}
	start := time.Now()
	out := control.TestResult{Name: p.Name, Draft: req.Profile != nil}
	if h.Control == nil {
		out.Error = "daemon is unavailable"
		out.LatencyMS = time.Since(start).Milliseconds()
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	res, err := h.Control.Test(ctx, control.TestRequest{Name: p.Name, Draft: &p})
	if err != nil {
		out.Error = clientErrorMessage(err, "connection test failed")
		out.LatencyMS = time.Since(start).Milliseconds()
	} else {
		out = *res
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *HTTPServer) handleApply(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	if !h.requireScope(w, r, actor, CapConnectionManage) {
		return
	}
	if h.Control == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon", "daemon is not running")
		return
	}
	var req struct {
		Revision    string `json:"revision"`
		ContentHash string `json:"content_hash"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	applied, err := h.Control.Apply(ctx, req.Revision, req.ContentHash)
	if err != nil {
		writeError(w, http.StatusConflict, "conflict", clientErrorMessage(err, "conflict"))
		return
	}
	writeJSON(w, http.StatusOK, applied)
}

// --- Roles, scopes, settings, status ---

func (h *HTTPServer) handleRoles(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	switch r.Method {
	case http.MethodGet:
		roles, err := h.App.ListRoles(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": roles, "roles": roles})
	case http.MethodPost:
		if !h.requireScope(w, r, actor, CapRolesManage) {
			return
		}
		var req struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Scopes      []string `json:"scopes"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		role, err := h.App.CreateRole(r.Context(), req.Name, req.Description, req.Scopes)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "role.create", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, Metadata: json.RawMessage(`{"role":` + mustJSON(role.Name) + `}`)})
		writeJSON(w, http.StatusCreated, role)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handleRoleByName(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapRolesManage) {
		return
	}
	name, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/api/v1/roles/"))
	if err != nil || name == "" || strings.Contains(name, "/") {
		writeError(w, http.StatusBadRequest, "request", "invalid role name")
		return
	}
	switch r.Method {
	case http.MethodGet:
		role, err := h.App.GetRole(r.Context(), name)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "role not found")
			return
		}
		writeJSON(w, http.StatusOK, role)
	case http.MethodPut:
		var req struct {
			Description string   `json:"description"`
			Scopes      []string `json:"scopes"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		role, err := h.App.UpdateRole(r.Context(), name, req.Description, req.Scopes)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "role.update", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, Metadata: json.RawMessage(`{"role":` + mustJSON(role.Name) + `}`)})
		writeJSON(w, http.StatusOK, role)
	case http.MethodDelete:
		if err := h.App.DeleteRole(r.Context(), name); err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "role.delete", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, Metadata: json.RawMessage(`{"role":` + mustJSON(name) + `}`)})
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handleScopes(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	switch r.Method {
	case http.MethodGet:
		scopes, err := h.App.ListScopes(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": scopes, "scopes": scopes})
	case http.MethodPost:
		if !h.requireScope(w, r, actor, CapRolesManage) {
			return
		}
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		sc, err := h.App.CreateScope(r.Context(), req.Name, req.Description)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "scope.create", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, Metadata: json.RawMessage(`{"scope":` + mustJSON(sc.Name) + `}`)})
		writeJSON(w, http.StatusCreated, sc)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handleSettings(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	switch r.Method {
	case http.MethodGet:
		st, err := h.App.GetSettings(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	case http.MethodPut:
		if !h.requireScope(w, r, actor, CapPlatformManage) {
			return
		}
		var req struct {
			DefaultRetentionDays *int    `json:"default_retention_days"`
			SlowQueryThresholdMS *int    `json:"slow_query_threshold_ms"`
			QueryTextMode        *string `json:"query_text_mode"`
			SessionTTLSeconds    *int    `json:"session_ttl_seconds"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		st, err := h.App.GetSettings(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		if req.DefaultRetentionDays != nil {
			st.DefaultRetentionDays = *req.DefaultRetentionDays
		}
		if req.SlowQueryThresholdMS != nil {
			st.SlowQueryThresholdMS = *req.SlowQueryThresholdMS
		}
		if req.QueryTextMode != nil {
			st.QueryTextMode = *req.QueryTextMode
		}
		if req.SessionTTLSeconds != nil {
			st.SessionTTLSeconds = *req.SessionTTLSeconds
		}
		updated, err := h.App.UpdateSettings(r.Context(), st, actor.Subject)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "settings.update", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
		writeJSON(w, http.StatusOK, updated)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handlePlatformStatus(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	st, err := h.App.GetSettings(r.Context())
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	applied, pending, err := MigrationStatus(r.Context(), h.App.S.Pool)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	dbOK := h.App.S.Ping(r.Context()) == nil
	schemaVersion := 0
	if len(applied) > 0 {
		schemaVersion = applied[len(applied)-1]
	}
	sso, ssoEnabled := h.App.ssoConfig()
	authInfo := map[string]any{
		"provider": "local", "local_auth_enabled": h.App.Cfg.Auth.Local.IsEnabled(),
		"sso_enabled": ssoEnabled, "sso_name": sso.Name, "sso_slug": sso.Slug,
	}
	migStatus := "ok"
	if len(pending) > 0 {
		migStatus = "pending"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":           Version,
		"edition":           "commercial",
		"instance_id":       h.App.S.Instance,
		"instance":          map[string]any{"id": h.App.S.Instance, "version": Version},
		"schema_version":    schemaVersion,
		"schema":            map[string]any{"version": schemaVersion, "status": migStatus, "pending_count": len(pending), "pending": pending},
		"migrations":        map[string]any{"applied": applied, "pending": len(pending), "pending_versions": pending, "status": migStatus, "current_version": schemaVersion, "auto_migrate": h.App.Cfg.AutoMigrate},
		"database":          map[string]any{"ok": dbOK, "healthy": dbOK, "engine": "postgresql"},
		"db_health":         map[string]any{"ok": dbOK},
		"sso":               authInfo,
		"oidc":              authInfo,
		"auth":              authInfo,
		"auth_provider":     "local+sso",
		"identity_provider": "local+sso",
		"retention":         map[string]any{"default_retention_days": st.DefaultRetentionDays},
		"platform": map[string]any{
			"db_ok": dbOK, "instance_id": h.App.S.Instance,
			"migrations_applied": applied, "migrations_pending": pending,
		},
		"settings": st,
	})
}

// --- Activity & retention APIs ---

func parseFilter(r *http.Request) RequestFilter {
	q := r.URL.Query()
	f := RequestFilter{
		Subject: q.Get("subject"), ClientID: q.Get("client_id"), ConnectionID: q.Get("connection_id"),
		SourceIP: q.Get("source_ip"), EventType: q.Get("event_type"), Operation: q.Get("operation"),
		Status: q.Get("status"), RequestID: q.Get("request_id"), ExecutionID: q.Get("execution_id"),
		QueryFingerprint: q.Get("query_fingerprint"), Protocol: q.Get("protocol"), ToolName: q.Get("tool_name"),
		Cursor: q.Get("cursor"), ActorType: q.Get("actor_type"),
	}
	if uid := q.Get("user_id"); uid != "" && f.Subject == "" {
		f.Subject = uid
	}
	if sid := q.Get("service_account_id"); sid != "" && f.Subject == "" {
		f.Subject = sid
	}
	if s := q.Get("from"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			f.From = &t
		}
	}
	if s := q.Get("to"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			f.To = &t
		}
	}
	fmt.Sscanf(q.Get("limit"), "%d", &f.Limit)
	return f
}

func (h *HTTPServer) filterForActor(r *http.Request, actor Actor) (RequestFilter, bool, error) {
	f := parseFilter(r)
	if actor.IsAdmin() {
		f.AccessibleIDs = nil
		return f, true, nil
	}
	ids, err := h.App.AccessibleConnectionIDs(r.Context(), actor)
	if err != nil {
		return f, false, err
	}
	f.AccessibleIDs = ids
	return f, false, nil
}

func (h *HTTPServer) handleOverview(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	f, _, err := h.filterForActor(r, actor)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	ov, err := h.App.Overview(r.Context(), f, f.AccessibleIDs)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	h.audit(r, AuditEvent{EventType: "administrative", Operation: "activity.overview.read", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
	writeJSON(w, http.StatusOK, ov)
}

func (h *HTTPServer) handleActivityRequests(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	f, _, err := h.filterForActor(r, actor)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	page, err := h.App.ListRequests(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", clientErrorMessage(err, "invalid request"))
		return
	}
	h.audit(r, AuditEvent{EventType: "administrative", Operation: "activity.requests.read", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
	writeJSON(w, http.StatusOK, page)
}

func (h *HTTPServer) filterExecutionsForActor(page *Page[ExecutionRecord], actor Actor) {
	canText := actor.IsAdmin() || actor.HasScope(CapQueryTextRead)
	for i := range page.Items {
		if !canText && page.Items[i].QueryText != nil {
			page.Items[i].QueryText = nil
			page.Items[i].QueryTextRestricted = true
		}
		// List responses never include raw query text.
		if page.Items[i].QueryText != nil {
			page.Items[i].QueryTextRestricted = true
			page.Items[i].QueryText = nil
		}
	}
}

func (h *HTTPServer) handleActivityExecutions(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	f, _, err := h.filterForActor(r, actor)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	page, err := h.App.ListExecutions(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", clientErrorMessage(err, "invalid request"))
		return
	}
	h.filterExecutionsForActor(&page, actor)
	h.audit(r, AuditEvent{EventType: "administrative", Operation: "activity.executions.read", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
	writeJSON(w, http.StatusOK, page)
}

func (h *HTTPServer) canSeeConnection(r *http.Request, actor Actor, connectionID string) bool {
	if actor.IsAdmin() || connectionID == "" {
		return true
	}
	level, err := h.App.ResolveConnectionAccess(r.Context(), actor, connectionID)
	return err == nil && level != AccessNone
}

func (h *HTTPServer) handleActivityRequestDetail(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	id, err := uuid.Parse(strings.TrimPrefix(r.URL.Path, "/api/v1/activity/requests/"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid request id")
		return
	}
	req, execs, err := h.App.GetRequest(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "request not found")
		return
	}
	if !actor.IsAdmin() && req.Subject != actor.Subject && req.Subject != actor.Username && !h.canSeeConnection(r, actor, req.ConnectionID) {
		writeError(w, http.StatusForbidden, "forbidden", "connection access denied")
		return
	}
	page := Page[ExecutionRecord]{Items: execs}
	h.filterExecutionsForActor(&page, actor)
	h.audit(r, AuditEvent{EventType: "administrative", Operation: "activity.request.read", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, RequestID: &id})
	writeJSON(w, http.StatusOK, map[string]any{"request": req, "executions": page.Items})
}

func (h *HTTPServer) handleActivityExecutionDetail(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	id, err := uuid.Parse(strings.TrimPrefix(r.URL.Path, "/api/v1/activity/executions/"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid execution id")
		return
	}
	exec, err := h.App.GetExecution(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "execution not found")
		return
	}
	if !h.canSeeConnection(r, actor, exec.ConnectionID) && exec.Subject != actor.Subject && exec.Subject != actor.Username {
		writeError(w, http.StatusForbidden, "forbidden", "connection access denied")
		return
	}
	if !actor.IsAdmin() && !actor.HasScope(CapQueryTextRead) {
		if exec.QueryText != nil {
			exec.QueryText = nil
			exec.QueryTextRestricted = true
		}
	}
	op := "activity.execution.read"
	if exec.QueryText != nil {
		op = "activity.query_text.read"
	}
	h.audit(r, AuditEvent{EventType: "administrative", Operation: op, Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, RequestID: &exec.RequestID, ExecutionID: &exec.ExecutionID, ConnectionID: exec.ConnectionID})
	writeJSON(w, http.StatusOK, exec)
}

func (h *HTTPServer) handleActivityAudit(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if !h.requireScope(w, r, actor, CapActivityRead) {
		return
	}
	f, _, err := h.filterForActor(r, actor)
	if err != nil {
		h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
		return
	}
	page, err := h.App.ListAudit(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", clientErrorMessage(err, "invalid request"))
		return
	}
	h.audit(r, AuditEvent{EventType: "administrative", Operation: "activity.audit.read", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
	writeJSON(w, http.StatusOK, page)
}

func (h *HTTPServer) handleRetention(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	switch r.Method {
	case http.MethodGet:
		if !h.requireScope(w, r, actor, CapActivityRead) {
			return
		}
		st, err := h.App.GetSettings(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		overrides, err := h.App.S.ConnectionRetention(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		type connRetention struct {
			ConnectionID  string `json:"connection_id"`
			Name          string `json:"name"`
			RetentionDays *int   `json:"retention_days"`
		}
		var conns []connRetention
		snap, err := h.App.Connections.Load()
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		if snap.Config != nil {
			for _, p := range snap.Config.Profiles {
				var days *int
				if d, ok := overrides[p.ID]; ok {
					v := d
					days = &v
				}
				conns = append(conns, connRetention{ConnectionID: p.ID, Name: p.Name, RetentionDays: days})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"default_retention_days": st.DefaultRetentionDays, "overrides": overrides, "connections": conns})
	case http.MethodPut:
		if !h.requireScope(w, r, actor, CapRetentionManage) {
			return
		}
		var req struct {
			DefaultRetentionDays int `json:"default_retention_days"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		st, err := h.App.GetSettings(r.Context())
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		st.DefaultRetentionDays = req.DefaultRetentionDays
		updated, err := h.App.UpdateSettings(r.Context(), st, actor.Subject)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "retention.update", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
		writeJSON(w, http.StatusOK, map[string]any{"default_retention_days": updated.DefaultRetentionDays, "overrides": map[string]int{}})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

// --- Connection-scoped routes: /retention and /access ---

func (h *HTTPServer) handleConnectionScoped(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/connections/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	connID, err := url.PathUnescape(parts[0])
	if err != nil || connID == "" {
		writeError(w, http.StatusBadRequest, "request", "invalid connection id")
		return
	}
	action := parts[1]
	switch action {
	case "retention":
		h.handleConnectionRetention(w, r, actor, connID)
	case "access":
		h.handleConnectionAccess(w, r, actor, connID)
	default:
		writeError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func (h *HTTPServer) handleConnectionRetention(w http.ResponseWriter, r *http.Request, actor Actor, connID string) {
	switch r.Method {
	case http.MethodPut:
		if actor.IsAdmin() == false && actor.HasScope(CapRetentionManage) == false {
			level, err := h.App.ResolveConnectionAccess(r.Context(), actor, connID)
			if err != nil {
				h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
				return
			}
			if level != AccessFull {
				if !h.requireScope(w, r, actor, CapRetentionManage) {
					return
				}
			}
		}
		var req struct {
			RetentionDays *int `json:"retention_days"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		if err := h.App.S.SetConnectionRetention(r.Context(), connID, req.RetentionDays, actor.Subject); err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "configuration", Operation: "retention.connection.update", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, ConnectionID: connID})
		writeJSON(w, http.StatusOK, map[string]any{"connection_id": connID, "retention_days": req.RetentionDays})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handleConnectionAccess(w http.ResponseWriter, r *http.Request, actor Actor, connID string) {
	switch r.Method {
	case http.MethodGet:
		if !h.requireScope(w, r, actor, CapAccessManage) {
			return
		}
		grants, err := h.App.ConnectionGrants(r.Context(), connID)
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connection_id": connID, "items": grants, "grants": grants})
	case http.MethodPut:
		if !h.requireScope(w, r, actor, CapAccessManage) {
			return
		}
		var req struct {
			Grants []ConnectionAccessGrant `json:"grants"`
			Items  []ConnectionAccessGrant `json:"items"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		grants := req.Grants
		if grants == nil {
			grants = req.Items
		}
		for i := range grants {
			grants[i].ConnectionID = connID
		}
		if err := h.App.SetConnectionGrants(r.Context(), connID, grants, actor.Subject); err != nil {
			writeError(w, http.StatusBadRequest, "validation", clientErrorMessage(err, "validation failed"))
			return
		}
		h.audit(r, AuditEvent{EventType: "authorization", Operation: "connection.acl.update", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID, ConnectionID: connID})
		out, err := h.App.ConnectionGrants(r.Context(), connID)
		if err != nil {
			h.writeInternalError(w, r, http.StatusInternalServerError, "store", "internal store error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connection_id": connID, "items": out, "grants": out})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}
