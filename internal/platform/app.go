package platform

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// App coordinates platform persistence, SSO authentication, table-driven
// authorization, and activity recording.
func subtleCompare(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func isUniqueErr(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	type sqlStater interface{ SQLState() string }
	var st sqlStater
	if errors.As(err, &st) {
		return st.SQLState() == "23505"
	}
	return strings.Contains(strings.ToLower(err.Error()), "duplicate key")
}

type App struct {
	S           *Store
	Cfg         Config
	Authz       Authorizer
	OIDC        *OIDCValidator
	Connections *ConnectionsStore

	scopeMu    sync.RWMutex
	scopeCache map[string][]Capability
	scopeAt    time.Time
}

func NewApp(ctx context.Context, cfg Config, keys KeyProvider) (*App, error) {
	s, err := OpenStore(ctx, cfg, keys)
	if err != nil {
		return nil, err
	}
	return &App{
		S: s, Cfg: cfg, OIDC: NewOIDCValidator(), Connections: &ConnectionsStore{S: s},
		scopeCache: map[string][]Capability{},
	}, nil
}

func (a *App) Close() { a.S.Close() }

// --- Settings ---

func (a *App) GetSettings(ctx context.Context) (Settings, error) {
	var st Settings
	err := a.S.Pool.QueryRow(ctx, `SELECT default_retention_days, slow_query_threshold_ms, query_text_mode,
		audit_failure_policy, session_ttl_seconds, updated_at FROM platform_settings WHERE singleton=true`).Scan(
		&st.DefaultRetentionDays, &st.SlowQueryThresholdMS, &st.QueryTextMode,
		&st.AuditFailurePolicy, &st.SessionTTLSeconds, &st.UpdatedAt)
	return st, err
}

func (a *App) UpdateSettings(ctx context.Context, st Settings, actorID string) (Settings, error) {
	if st.DefaultRetentionDays < 1 || st.DefaultRetentionDays > 3650 {
		return Settings{}, errors.New("default_retention_days must be between 1 and 3650")
	}
	if st.QueryTextMode != string(QueryTextFull) && st.QueryTextMode != string(QueryTextRedacted) && st.QueryTextMode != string(QueryTextDisabled) {
		return Settings{}, errors.New("invalid query_text_mode")
	}
	if st.SlowQueryThresholdMS < 1 {
		return Settings{}, errors.New("slow_query_threshold_ms must be positive")
	}
	if st.SessionTTLSeconds < 300 {
		return Settings{}, errors.New("session_ttl_seconds must be at least 300")
	}
	_, err := a.S.Pool.Exec(ctx, `UPDATE platform_settings SET
		default_retention_days=$1, slow_query_threshold_ms=$2, query_text_mode=$3,
		session_ttl_seconds=$4, updated_at=now(), updated_by=$5 WHERE singleton=true`,
		st.DefaultRetentionDays, st.SlowQueryThresholdMS, st.QueryTextMode, st.SessionTTLSeconds, actorID)
	if err != nil {
		return Settings{}, err
	}
	return a.GetSettings(ctx)
}

// --- Roles & scopes ---

func (a *App) invalidateScopeCache() {
	a.scopeMu.Lock()
	a.scopeCache = map[string][]Capability{}
	a.scopeAt = time.Time{}
	a.scopeMu.Unlock()
}

var scopeNameRe = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{0,63}$`)

func (a *App) loadScopeCache(ctx context.Context) (map[string][]Capability, error) {
	a.scopeMu.RLock()
	if a.scopeCache != nil && len(a.scopeCache) > 0 && time.Since(a.scopeAt) < 30*time.Second {
		cache := a.scopeCache
		a.scopeMu.RUnlock()
		return cache, nil
	}
	a.scopeMu.RUnlock()
	rows, err := a.S.Pool.Query(ctx, `SELECT lower(r.name), rs.scope FROM roles r LEFT JOIN role_scopes rs ON rs.role_name=r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := map[string][]Capability{}
	for rows.Next() {
		var role string
		var scope *string
		if err := rows.Scan(&role, &scope); err != nil {
			return nil, err
		}
		if scope != nil {
			cache[role] = append(cache[role], Capability(*scope))
		} else if _, ok := cache[role]; !ok {
			cache[role] = nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	a.scopeMu.Lock()
	a.scopeCache = cache
	a.scopeAt = time.Now()
	a.scopeMu.Unlock()
	return cache, nil
}

// ScopesForRoles resolves the union of scopes for SSO role names matched
// case-insensitively to Querion roles.
func (a *App) ScopesForRoles(ctx context.Context, roles []string) (map[string]bool, error) {
	cache, err := a.loadScopeCache(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range roles {
		for _, sc := range cache[strings.ToLower(strings.TrimSpace(r))] {
			out[string(sc)] = true
		}
	}
	return out, nil
}

func (a *App) KnownRoles(ctx context.Context, roles []string) ([]string, error) {
	cache, err := a.loadScopeCache(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range roles {
		key := strings.ToLower(strings.TrimSpace(r))
		if _, ok := cache[key]; ok && !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out, nil
}

func (a *App) ActorFromClaims(ctx context.Context, claims *IdentityClaims, authMethod string) (Actor, error) {
	known, err := a.KnownRoles(ctx, claims.Roles)
	if err != nil {
		return Actor{}, err
	}
	scopes, err := a.ScopesForRoles(ctx, known)
	if err != nil {
		return Actor{}, err
	}
	typ := ActorUser
	if claims.IsService {
		typ = ActorServiceAccount
	}
	return Actor{
		Type: typ, Subject: claims.Subject, Username: claims.Username, Email: claims.Email,
		DisplayName: claims.DisplayName, ClientID: claims.ClientID, Roles: known, Scopes: scopes, AuthMethod: authMethod,
	}, nil
}

func (a *App) ListRoles(ctx context.Context) ([]Role, error) {
	rows, err := a.S.Pool.Query(ctx, `SELECT name, description, built_in FROM roles ORDER BY built_in DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.Name, &r.Description, &r.BuiltIn); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Scopes, err = a.roleScopes(ctx, out[i].Name)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (a *App) roleScopes(ctx context.Context, role string) ([]Capability, error) {
	rows, err := a.S.Pool.Query(ctx, `SELECT scope FROM role_scopes WHERE role_name=$1 ORDER BY scope`, role)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Capability
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, Capability(s))
	}
	return out, rows.Err()
}

func (a *App) GetRole(ctx context.Context, name string) (Role, error) {
	var r Role
	err := a.S.Pool.QueryRow(ctx, `SELECT name, description, built_in FROM roles WHERE lower(name)=lower($1)`, name).Scan(&r.Name, &r.Description, &r.BuiltIn)
	if err != nil {
		return r, err
	}
	r.Scopes, err = a.roleScopes(ctx, r.Name)
	return r, err
}

func (a *App) ListScopes(ctx context.Context) ([]Scope, error) {
	rows, err := a.S.Pool.Query(ctx, `SELECT name, description FROM scopes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Scope
	for rows.Next() {
		var s Scope
		if err := rows.Scan(&s.Name, &s.Description); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (a *App) CreateScope(ctx context.Context, name, description string) (Scope, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name != "*" && !scopeNameRe.MatchString(name) {
		return Scope{}, errors.New("scope name must match [a-z][a-z0-9_.:-]*")
	}
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO scopes(name, description) VALUES($1,$2)`, name, strings.TrimSpace(description))
	if err != nil {
		if isUniqueErr(err) {
			return Scope{}, errors.New("scope already exists")
		}
		return Scope{}, err
	}
	return Scope{Name: name, Description: strings.TrimSpace(description)}, nil
}

func (a *App) validateRoleScopes(ctx context.Context, scopes []string) ([]string, error) {
	seen := map[string]bool{}
	var clean []string
	for _, s := range scopes {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		var exists int
		if err := a.S.Pool.QueryRow(ctx, `SELECT count(*) FROM scopes WHERE name=$1`, s).Scan(&exists); err != nil {
			return nil, err
		}
		if exists == 0 {
			return nil, fmt.Errorf("unknown scope %q", s)
		}
		seen[s] = true
		clean = append(clean, s)
	}
	return clean, nil
}

func (a *App) setRoleScopesTx(ctx context.Context, tx pgx.Tx, role string, scopes []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM role_scopes WHERE role_name=$1`, role); err != nil {
		return err
	}
	for _, s := range scopes {
		if _, err := tx.Exec(ctx, `INSERT INTO role_scopes(role_name, scope) VALUES($1,$2)`, role, s); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) CreateRole(ctx context.Context, name, description string, scopes []string) (Role, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !scopeNameRe.MatchString(name) {
		return Role{}, errors.New("role name must match [a-z][a-z0-9_-]*")
	}
	clean, err := a.validateRoleScopes(ctx, scopes)
	if err != nil {
		return Role{}, err
	}
	tx, err := a.S.Pool.Begin(ctx)
	if err != nil {
		return Role{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO roles(name, description, built_in) VALUES($1,$2,false)`, name, strings.TrimSpace(description)); err != nil {
		if isUniqueErr(err) {
			return Role{}, errors.New("role already exists")
		}
		return Role{}, err
	}
	if err := a.setRoleScopesTx(ctx, tx, name, clean); err != nil {
		return Role{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Role{}, err
	}
	a.invalidateScopeCache()
	return a.GetRole(ctx, name)
}

func (a *App) UpdateRole(ctx context.Context, name, description string, scopes []string) (Role, error) {
	cur, err := a.GetRole(ctx, name)
	if err != nil {
		return cur, err
	}
	if cur.Name == "admin" {
		return cur, errors.New("the built-in admin role is protected and cannot be modified")
	}
	clean, err := a.validateRoleScopes(ctx, scopes)
	if err != nil {
		return cur, err
	}
	tx, err := a.S.Pool.Begin(ctx)
	if err != nil {
		return cur, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE roles SET description=$1, updated_at=now() WHERE name=$2`, strings.TrimSpace(description), cur.Name); err != nil {
		return cur, err
	}
	if err := a.setRoleScopesTx(ctx, tx, cur.Name, clean); err != nil {
		return cur, err
	}
	if err := tx.Commit(ctx); err != nil {
		return cur, err
	}
	a.invalidateScopeCache()
	return a.GetRole(ctx, cur.Name)
}

func (a *App) DeleteRole(ctx context.Context, name string) error {
	cur, err := a.GetRole(ctx, name)
	if err != nil {
		return err
	}
	if cur.BuiltIn {
		return errors.New("built-in roles cannot be deleted")
	}
	if _, err := a.S.Pool.Exec(ctx, `DELETE FROM roles WHERE name=$1`, cur.Name); err != nil {
		return err
	}
	a.invalidateScopeCache()
	return nil
}

// --- Sessions & SSO BFF ---

func (a *App) CreateSession(ctx context.Context, claims *IdentityClaims, meta AuthMeta) (string, Session, error) {
	raw, err := randomToken(32)
	if err != nil {
		return "", Session{}, err
	}
	st, err := a.GetSettings(ctx)
	if err != nil {
		return "", Session{}, err
	}
	id := uuid.New()
	now := time.Now().UTC()
	expires := now.Add(time.Duration(st.SessionTTLSeconds) * time.Second)
	var ip any
	if meta.SourceIP != "" {
		ip = meta.SourceIP
	}
	roles := claims.Roles
	if roles == nil {
		roles = []string{}
	}
	_, err = a.S.Pool.Exec(ctx, `INSERT INTO sessions(id, token_hash, subject, username, email, display_name, roles, auth_method, created_at, expires_at, last_seen_at, ip, user_agent)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$9,$11,$12)`,
		id, hashToken(raw), claims.Subject, claims.Username, claims.Email, claims.DisplayName, roles, firstNonEmpty(claims.AuthMethod, "session"), now, expires, ip, meta.UserAgent)
	if err != nil {
		return "", Session{}, err
	}
	return raw, Session{ID: id, Subject: claims.Subject, Username: claims.Username, Email: claims.Email, DisplayName: claims.DisplayName, Roles: roles, AuthMethod: firstNonEmpty(claims.AuthMethod, "session"), CreatedAt: now, ExpiresAt: expires, LastSeenAt: now, IP: meta.SourceIP, UserAgent: meta.UserAgent}, nil
}

func (a *App) AuthenticateSession(ctx context.Context, rawToken string) (Actor, Session, error) {
	var s Session
	err := a.S.Pool.QueryRow(ctx, `SELECT id, subject, username, COALESCE(email,''), COALESCE(display_name,''), roles, auth_method, created_at, expires_at, last_seen_at, revoked_at, ip::text, user_agent
		FROM sessions WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at > now()`, hashToken(rawToken)).Scan(
		&s.ID, &s.Subject, &s.Username, &s.Email, &s.DisplayName, &s.Roles, &s.AuthMethod,
		&s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt, &s.RevokedAt, &s.IP, &s.UserAgent)
	if err != nil {
		return Actor{}, s, ErrUnauthenticated
	}
	known, err := a.KnownRoles(ctx, s.Roles)
	if err != nil {
		return Actor{}, s, err
	}
	scopes, err := a.ScopesForRoles(ctx, known)
	if err != nil {
		return Actor{}, s, err
	}
	_, _ = a.S.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at=now() WHERE id=$1 AND last_seen_at < now() - interval '1 minute'`, s.ID)
	sid := s.ID
	return Actor{
		Type: ActorUser, Subject: s.Subject, Username: s.Username, Email: s.Email, DisplayName: s.DisplayName,
		ClientID: s.ID.String(), Roles: known, Scopes: scopes, AuthMethod: "session", SessionID: &sid,
	}, s, nil
}

func (a *App) LogoutSession(ctx context.Context, rawToken string) error {
	_, err := a.S.Pool.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL`, hashToken(rawToken))
	return err
}

func (a *App) RevokeSession(ctx context.Context, id uuid.UUID) error {
	_, err := a.S.Pool.Exec(ctx, `UPDATE sessions SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, id)
	return err
}

// --- Connection ACL ---

func (a *App) ConnectionGrants(ctx context.Context, connectionID string) ([]ConnectionAccessGrant, error) {
	rows, err := a.S.Pool.Query(ctx, `SELECT connection_id, principal_type, principal_id, access_level, COALESCE(granted_by,''), granted_at
		FROM connection_access WHERE connection_id=$1 ORDER BY principal_type, principal_id`, connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConnectionAccessGrant{}
	for rows.Next() {
		var g ConnectionAccessGrant
		if err := rows.Scan(&g.ConnectionID, &g.PrincipalType, &g.PrincipalID, &g.AccessLevel, &g.GrantedBy, &g.GrantedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (a *App) SetConnectionGrants(ctx context.Context, connectionID string, grants []ConnectionAccessGrant, grantedBy string) error {
	tx, err := a.S.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM connection_profiles WHERE id=$1`, connectionID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return errors.New("connection not found")
	}
	seen := map[string]bool{}
	for _, g := range grants {
		if g.PrincipalType != "user" && g.PrincipalType != "service_account" {
			return errors.New("principal_type must be user or service_account")
		}
		if strings.TrimSpace(g.PrincipalID) == "" {
			return errors.New("principal_id is required")
		}
		if _, ok := ParseAccessLevel(g.AccessLevel); !ok || g.AccessLevel == "" {
			return errors.New("access_level must be read, write, or full")
		}
		key := g.PrincipalType + "\x00" + g.PrincipalID
		if seen[key] {
			return errors.New("duplicate principal grant")
		}
		seen[key] = true
	}
	if _, err := tx.Exec(ctx, `DELETE FROM connection_access WHERE connection_id=$1`, connectionID); err != nil {
		return err
	}
	for _, g := range grants {
		if _, err := tx.Exec(ctx, `INSERT INTO connection_access(connection_id, principal_type, principal_id, access_level, granted_by)
			VALUES($1,$2,$3,$4,NULLIF($5,''))`, connectionID, g.PrincipalType, strings.TrimSpace(g.PrincipalID), g.AccessLevel, grantedBy); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func connectionPrincipal(actor Actor) (string, []string) {
	ptype := "user"
	if actor.Type == ActorServiceAccount {
		ptype = "service_account"
	}
	candidates := []string{actor.Subject}
	if actor.Username != "" {
		candidates = append(candidates, actor.Username)
	}
	if actor.ClientID != "" {
		candidates = append(candidates, actor.ClientID)
	}
	return ptype, candidates
}

// ResolveConnectionAccess returns the actor's highest connection ACL level.
// Admin (wildcard * scope) has implicit full access.
func (a *App) ResolveConnectionAccess(ctx context.Context, actor Actor, connectionID string) (AccessLevel, error) {
	levels, err := a.ResolveConnectionAccessBatch(ctx, actor, []string{connectionID})
	if err != nil {
		return AccessNone, err
	}
	return levels[connectionID], nil
}

// ResolveConnectionAccessBatch resolves the actor's highest ACL level for each
// connection in one query. Missing IDs map to AccessNone.
func (a *App) ResolveConnectionAccessBatch(ctx context.Context, actor Actor, connectionIDs []string) (map[string]AccessLevel, error) {
	out := make(map[string]AccessLevel, len(connectionIDs))
	for _, id := range connectionIDs {
		out[id] = AccessNone
	}
	if len(connectionIDs) == 0 {
		return out, nil
	}
	if actor.IsAdmin() {
		for _, id := range connectionIDs {
			out[id] = AccessFull
		}
		return out, nil
	}
	if actor.Type == ActorAnonymous {
		return out, nil
	}
	ptype, candidates := connectionPrincipal(actor)
	rows, err := a.S.Pool.Query(ctx, `SELECT connection_id, access_level FROM connection_access
		WHERE connection_id = ANY($1) AND principal_type=$2 AND principal_id = ANY($3)`, connectionIDs, ptype, candidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, lvl string
		if err := rows.Scan(&id, &lvl); err != nil {
			return nil, err
		}
		parsed, ok := ParseAccessLevel(lvl)
		if !ok {
			continue
		}
		if parsed.AtLeast(out[id]) {
			out[id] = parsed
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// AuthorizeConnection checks scopes + ACL + enabled/write policy.
func (a *App) AuthorizeConnection(ctx context.Context, actor Actor, capability Capability, connectionID string, allowWrites bool) error {
	level, err := a.ResolveConnectionAccess(ctx, actor, connectionID)
	if err != nil {
		return err
	}
	enabled := a.S.EnabledConnection(ctx, connectionID)
	return a.Authz.Authorize(actor, capability, Resource{ConnectionID: connectionID, AccessLevel: level, AllowWrites: allowWrites, Enabled: enabled})
}

// AccessibleConnectionIDs returns IDs visible to actor; nil means all (Admin).
func (a *App) AccessibleConnectionIDs(ctx context.Context, actor Actor) ([]string, error) {
	if actor.IsAdmin() {
		return nil, nil
	}
	ptype, candidates := connectionPrincipal(actor)
	rows, err := a.S.Pool.Query(ctx, `SELECT DISTINCT connection_id FROM connection_access
		WHERE principal_type=$1 AND principal_id = ANY($2) AND access_level IN ('read','write','full')`, ptype, candidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
