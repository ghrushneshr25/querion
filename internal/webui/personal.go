package webui

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/personal"
	"github.com/ghrushneshr25/querion/internal/version"
)

type personalSettings struct {
	DefaultRetentionDays int    `json:"default_retention_days"`
	SlowQueryThresholdMS int    `json:"slow_query_threshold_ms"`
	QueryTextMode        string `json:"query_text_mode"`
	AuditFailurePolicy   string `json:"audit_failure_policy"`
	SessionTTLSeconds    int    `json:"session_ttl_seconds"`
}

func defaultPersonalSettings() personalSettings {
	return personalSettings{
		DefaultRetentionDays: 180, SlowQueryThresholdMS: 1000,
		QueryTextMode: "disabled", AuditFailurePolicy: "fail_closed", SessionTTLSeconds: 43200,
	}
}

// ConfigurePersonal enables the Personal edition auth behavior ("none" or
// "password"). When unset, the legacy local token mode is preserved.
func (s *Server) ConfigurePersonal(authMode, authFile string) error {
	authMode = strings.ToLower(strings.TrimSpace(authMode))
	if authMode != "none" && authMode != "password" {
		return nil
	}
	if authFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			authFile = filepath.Join(home, ".querion", "personal-auth.json")
		}
	}
	s.personalMode = true
	s.personalAuth = authMode
	s.personalAuthFile = authFile
	if s.personalSessions == nil {
		s.personalSessions = map[string]time.Time{}
	}
	return nil
}

var personalCapabilities = []string{
	"connection.read", "connection.manage", "connection.execute_read", "connection.execute_write",
	"activity.read", "activity.query_text.read", "activity.export", "retention.manage",
	"access.manage", "roles.manage", "platform.manage",
	"opensearch.connection.view", "opensearch.connection.manage", "opensearch.search.execute",
	"opensearch.document.read", "opensearch.document.write", "opensearch.index.read", "opensearch.index.manage",
	"opensearch.cluster.read", "opensearch.cluster.manage", "opensearch.snapshot.read", "opensearch.snapshot.manage",
	"opensearch.security.read", "opensearch.security.manage", "opensearch.audit.read", "*",
}

func personalCSRFOK(r *http.Request) bool {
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

func (s *Server) validPersonalSession(r *http.Request) bool {
	c, err := r.Cookie("querion_session")
	if err != nil || c.Value == "" {
		return false
	}
	now := time.Now()
	s.personalMu.Lock()
	defer s.personalMu.Unlock()
	for tok, exp := range s.personalSessions {
		if exp.Before(now) {
			delete(s.personalSessions, tok)
		}
	}
	exp, ok := s.personalSessions[c.Value]
	return ok && exp.After(now)
}

func (s *Server) personalActor() map[string]any {
	return map[string]any{
		"type": "user", "subject": "personal", "username": "local",
		"display_name": "Personal user", "client_id": "personal", "roles": []string{"admin"},
	}
}

func (s *Server) handlePersonalProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	items := []map[string]any{}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "providers": items})
}

func (s *Server) handlePersonalConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	configured := personal.Configured(s.personalAuthFile)
	writeJSON(w, http.StatusOK, map[string]any{
		"edition": "personal", "provider": "local", "auth_mode": s.personalAuth,
		"authenticated": s.personalAuth == "none", "configured": configured,
		"needs_setup": s.personalAuth == "password" && !configured,
	})
}

type personalLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handlePersonalLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.personalAuth == "none" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	var req personalLoginRequest
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		_ = r.ParseForm()
		req.Username = r.FormValue("username")
		req.Password = r.FormValue("password")
	} else if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if !personal.Verify(s.personalAuthFile, req.Username, req.Password) {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session error")
		return
	}
	exp := time.Now().Add(12 * time.Hour)
	s.personalMu.Lock()
	s.personalSessions[token] = exp
	s.personalMu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: "querion_session", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int((12 * time.Hour).Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePersonalLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if c, err := r.Cookie("querion_session"); err == nil {
		s.personalMu.Lock()
		delete(s.personalSessions, c.Value)
		s.personalMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "querion_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePersonalSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	access := map[string]string{}
	if snap, err := s.store.Load(); err == nil && snap.Config != nil {
		for _, p := range snap.Config.Profiles {
			access[p.ID] = "full"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true, "edition": "personal", "actor": s.personalActor(),
		"roles": []string{"admin"}, "capabilities": personalCapabilities, "scopes": personalCapabilities,
		"connection_access": access, "allow_local_auth": true,
	})
}

func (s *Server) handlePersonalOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	total := 0
	if snap, err := s.store.Load(); err == nil && snap.Config != nil {
		total = len(snap.Config.Profiles)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total_connections": total, "healthy_connections": 0, "unhealthy_connections": 0, "unknown_connections": total,
		"total_requests": 0, "failed_requests": 0, "denied_operations": 0,
		"total_executions": 0, "failed_executions": 0, "slow_queries": 0,
		"active_users": 1, "active_service_accounts": 0, "recent_activity": []any{},
	})
}

func (s *Server) handlePersonalRetention(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	st := s.personalSettings
	s.mu.Unlock()
	if r.Method == http.MethodPut {
		var req struct {
			DefaultRetentionDays int `json:"default_retention_days"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err == nil && req.DefaultRetentionDays >= 1 && req.DefaultRetentionDays <= 3650 {
			s.mu.Lock()
			s.personalSettings.DefaultRetentionDays = req.DefaultRetentionDays
			st = s.personalSettings
			s.mu.Unlock()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default_retention_days": st.DefaultRetentionDays, "overrides": map[string]int{}, "connections": []any{},
	})
}

func (s *Server) handlePersonalEmptyPage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "next_cursor": ""})
}

func (s *Server) handlePersonalNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}

func (s *Server) handlePersonalStatus(w http.ResponseWriter, r *http.Request) {
	engine := "sqlite"
	if b, ok := s.store.(interface{ Backend() string }); ok {
		if name := b.Backend(); name != "" {
			engine = name
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"edition": "personal", "version": version.Version, "instance_id": "personal", "auth_provider": "personal",
		"identity_provider": "personal", "db_health": map[string]any{"ok": true},
		"database": map[string]any{"ok": true, "engine": engine},
		"sso":      map[string]any{"status": "not used"},
	})
}

func (s *Server) handlePersonalSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var req map[string]json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err == nil {
			s.mu.Lock()
			if raw, ok := req["default_retention_days"]; ok {
				var v int
				if json.Unmarshal(raw, &v) == nil && v >= 1 && v <= 3650 {
					s.personalSettings.DefaultRetentionDays = v
				}
			}
			if raw, ok := req["slow_query_threshold_ms"]; ok {
				var v int
				if json.Unmarshal(raw, &v) == nil && v > 0 {
					s.personalSettings.SlowQueryThresholdMS = v
				}
			}
			if raw, ok := req["query_text_mode"]; ok {
				var v string
				if json.Unmarshal(raw, &v) == nil && (v == "full" || v == "redacted" || v == "disabled") {
					s.personalSettings.QueryTextMode = v
				}
			}
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	st := s.personalSettings
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePersonalRoles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": []any{map[string]any{
		"name": "admin", "description": "Personal edition has a single local owner", "built_in": true, "scopes": []string{"*"},
	}}, "roles": []any{}})
}

func (s *Server) handlePersonalScopes(w http.ResponseWriter, r *http.Request) {
	items := make([]map[string]string, 0, len(personalCapabilities))
	for _, sc := range personalCapabilities {
		items = append(items, map[string]string{"name": sc})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "scopes": items})
}

func (s *Server) handlePersonalConnectionScoped(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/connections/")
	if strings.HasSuffix(rest, "/access") {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "grants": []any{}})
		return
	}
	if strings.HasSuffix(rest, "/retention") {
		writeJSON(w, http.StatusOK, map[string]any{"default_retention_days": 180, "retention_days": nil})
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}
