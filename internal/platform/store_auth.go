package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type User struct {
	ID          uuid.UUID `json:"id"`
	Username    string    `json:"username"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Enabled     bool      `json:"enabled"`
	Roles       []string  `json:"roles"`
}

type UserInput struct {
	Username    string
	Email       string
	DisplayName string
	Password    string
	Roles       []string
	Enabled     *bool
}

// BootstrapAdmin creates the first local administrator when no users exist.
func (a *App) BootstrapAdmin(ctx context.Context, username, email, password string) (User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" {
		return User{}, errors.New("username is required")
	}
	var count int
	if err := a.S.Pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil {
		return User{}, err
	}
	if count > 0 {
		return User{}, errors.New("users already exist")
	}
	return a.CreateLocalUser(ctx, UserInput{Username: username, Email: strings.ToLower(strings.TrimSpace(email)), DisplayName: username, Password: password, Roles: []string{"admin"}})
}

func (a *App) CreateLocalUser(ctx context.Context, in UserInput) (User, error) {
	username := strings.ToLower(strings.TrimSpace(in.Username))
	if username == "" {
		return User{}, errors.New("username is required")
	}
	var hash string
	var err error
	if in.Password != "" {
		hash, err = HashPassword(in.Password)
		if err != nil {
			return User{}, err
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	roles := compactLower(in.Roles)
	if len(roles) == 0 {
		roles = []string{"read_only"}
	}
	for _, r := range roles {
		var exists int
		_ = a.S.Pool.QueryRow(ctx, `SELECT count(*) FROM roles WHERE name=$1`, r).Scan(&exists)
		if exists == 0 {
			return User{}, fmt.Errorf("unknown role %q", r)
		}
	}
	id := uuid.New()
	_, err = a.S.Pool.Exec(ctx, `INSERT INTO users(id, username, email, display_name, password_hash, enabled)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`, id, username, strings.ToLower(strings.TrimSpace(in.Email)), strings.TrimSpace(in.DisplayName), hash, enabled)
	if err != nil {
		if isUniqueErr(err) {
			return User{}, errors.New("username or email already exists")
		}
		return User{}, err
	}
	for _, r := range roles {
		if _, err := a.S.Pool.Exec(ctx, `INSERT INTO user_roles(user_id, role_name) VALUES($1,$2)`, id, r); err != nil {
			return User{}, err
		}
	}
	return a.GetUser(ctx, id)
}

func compactLower(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range in {
		r = strings.ToLower(strings.TrimSpace(r))
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

func (a *App) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	var u User
	err := a.S.Pool.QueryRow(ctx, `SELECT id, username, COALESCE(email,''), display_name, enabled FROM users WHERE id=$1`, id).
		Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.Enabled)
	if err != nil {
		return u, err
	}
	u.Roles, err = a.rolesForUser(ctx, id)
	return u, err
}

func (a *App) rolesForUser(ctx context.Context, id uuid.UUID) ([]string, error) {
	rows, err := a.S.Pool.Query(ctx, `SELECT role_name FROM user_roles WHERE user_id=$1 ORDER BY role_name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoginLocal authenticates a local username/email + password and creates a session.
func (a *App) LoginLocal(ctx context.Context, identifier, password string, meta AuthMeta) (string, *IdentityClaims, error) {
	if !a.Cfg.Auth.Local.IsEnabled() {
		return "", nil, errors.New("local password authentication is disabled")
	}
	var id uuid.UUID
	var username, email, displayName string
	var hash *string
	var enabled bool
	var failed int
	var locked *time.Time
	err := a.S.Pool.QueryRow(ctx, `SELECT id, username, COALESCE(email,''), display_name, password_hash, enabled, failed_login_count, locked_until
		FROM users WHERE lower(username)=lower($1) OR (email <> '' AND lower(email)=lower($1)) LIMIT 1`, strings.TrimSpace(identifier)).
		Scan(&id, &username, &email, &displayName, &hash, &enabled, &failed, &locked)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, errors.New("invalid credentials")
		}
		return "", nil, err
	}
	if !enabled {
		return "", nil, errors.New("invalid credentials")
	}
	now := time.Now().UTC()
	if locked != nil && locked.After(now) {
		return "", nil, errors.New("account temporarily locked; try again later")
	}
	if hash == nil || !VerifyPassword(password, *hash) {
		failed++
		var until *time.Time
		if failed >= 5 {
			t := now.Add(15 * time.Minute)
			until = &t
			failed = 0
		}
		_, _ = a.S.Pool.Exec(ctx, `UPDATE users SET failed_login_count=$1, locked_until=$2, updated_at=now() WHERE id=$3`, failed, until, id)
		return "", nil, errors.New("invalid credentials")
	}
	_, _ = a.S.Pool.Exec(ctx, `UPDATE users SET failed_login_count=0, locked_until=NULL, last_login_at=now(), updated_at=now() WHERE id=$1`, id)
	roles, err := a.rolesForUser(ctx, id)
	if err != nil {
		return "", nil, err
	}
	claims := &IdentityClaims{Subject: id.String(), Username: username, Email: email, DisplayName: displayName, ClientID: "local", Roles: roles, AuthMethod: "password"}
	raw, _, err := a.CreateSession(ctx, claims, meta)
	if err != nil {
		return "", nil, err
	}
	return raw, claims, nil
}

// AuthenticateBearer accepts a Querion session token as a bearer credential
// (used by CLI/API/MCP automation in self-hosted basic/SSO mode).
func (a *App) AuthenticateBearer(ctx context.Context, rawToken string) (Actor, error) {
	if strings.Contains(rawToken, ":") {
		parts := strings.SplitN(rawToken, ":", 2)
		if actor, err := a.AuthenticateMCPCredential(ctx, parts[0], parts[1]); err == nil {
			return actor, nil
		}
	}
	actor, _, err := a.AuthenticateSession(ctx, rawToken)
	if err != nil {
		return Actor{}, ErrUnauthenticated
	}
	actor.AuthMethod = "bearer"
	return actor, nil
}

// --- Direct OIDC SSO (configured via config file, not database CRUD) ---

func (a *App) ssoConfig() (SSOConfig, bool) {
	s := a.Cfg.Auth.SSO
	if !s.Enabled {
		return s, false
	}
	if s.Name == "" {
		s.Name = "SSO"
	}
	if s.Slug == "" {
		s.Slug = "sso"
	}
	if s.Scopes == "" {
		s.Scopes = "openid profile email"
	}
	if s.DefaultRole == "" {
		s.DefaultRole = "read_only"
	}
	return s, true
}

func (a *App) ssoClientConfig(redirectURI string) OIDCClientConfig {
	s, _ := a.ssoConfig()
	issuer := strings.TrimRight(strings.TrimSpace(s.Issuer), "/")
	return OIDCClientConfig{
		Issuer: issuer, ClientID: s.ClientID, ClientSecret: s.ClientSecret, Scopes: s.Scopes,
		RedirectURL: redirectURI, PostLogoutRedirectURL: strings.TrimRight(a.Cfg.PublicURL, "/") + "/login",
		Audience: s.ClientID,
	}
}

func (a *App) ssoRedirectURI(s SSOConfig) string {
	if s.RedirectURL != "" {
		return s.RedirectURL
	}
	return strings.TrimRight(a.Cfg.PublicURL, "/") + "/auth/oidc/" + s.Slug + "/callback"
}

// StartSSOLogin starts Authorization Code + PKCE against the configured SSO provider.
func (a *App) StartSSOLogin(ctx context.Context, slug string) (authURL, state string, err error) {
	s, ok := a.ssoConfig()
	if !ok || (slug != "" && !strings.EqualFold(slug, s.Slug)) {
		return "", "", errors.New("SSO provider not configured")
	}
	if a.Cfg.PublicURL == "" && s.RedirectURL == "" {
		return "", "", errors.New("public_url or auth.sso.redirect_url is required for SSO")
	}
	redirectURI := a.ssoRedirectURI(s)
	state, err = randomToken(24)
	if err != nil {
		return "", "", err
	}
	nonce, err := randomToken(24)
	if err != nil {
		return "", "", err
	}
	verifier, challenge, err := NewPKCE()
	if err != nil {
		return "", "", err
	}
	stateHash := hashToken(state)
	sealed, err := a.S.seal(ctx, "auth-state", stateHash, []byte(verifier))
	if err != nil {
		return "", "", err
	}
	if _, err := a.S.Pool.Exec(ctx, `INSERT INTO auth_states(state_hash, provider_slug, nonce, pkce_verifier_encrypted, redirect_uri, expires_at)
		VALUES($1,$2,$3,$4,$5,now() + interval '10 minutes')`, stateHash, s.Slug, nonce, sealed, redirectURI); err != nil {
		return "", "", err
	}
	authURL, err = a.OIDC.AuthorizationURL(ctx, a.ssoClientConfig(redirectURI), state, nonce, challenge, redirectURI)
	if err != nil {
		return "", "", err
	}
	return authURL, state, nil
}

// CompleteSSOLogin finishes the OIDC callback and creates a session.
func (a *App) CompleteSSOLogin(ctx context.Context, slug, code, state, stateCookie string, meta AuthMeta) (string, *IdentityClaims, error) {
	s, ok := a.ssoConfig()
	if !ok || !strings.EqualFold(s.Slug, slug) {
		return "", nil, errors.New("SSO provider not configured")
	}
	if code == "" || state == "" || stateCookie == "" || !subtleCompare(state, stateCookie) {
		return "", nil, errors.New("invalid authentication state")
	}
	stateHash := hashToken(state)
	var providerSlug, nonce, redirectURI string
	var sealed []byte
	err := a.S.Pool.QueryRow(ctx, `SELECT provider_slug, nonce, pkce_verifier_encrypted, redirect_uri FROM auth_states
		WHERE state_hash=$1 AND consumed_at IS NULL AND expires_at > now() FOR UPDATE`, stateHash).Scan(&providerSlug, &nonce, &sealed, &redirectURI)
	if err != nil || !strings.EqualFold(providerSlug, s.Slug) {
		return "", nil, errors.New("invalid or expired authentication state")
	}
	if _, err := a.S.Pool.Exec(ctx, `UPDATE auth_states SET consumed_at=now() WHERE state_hash=$1`, stateHash); err != nil {
		return "", nil, err
	}
	verifier, err := a.S.open(ctx, "auth-state", stateHash, sealed)
	if err != nil {
		return "", nil, err
	}
	cfg := a.ssoClientConfig(redirectURI)
	idToken, _, err := a.OIDC.ExchangeCode(ctx, cfg, code, redirectURI, string(verifier))
	if err != nil {
		return "", nil, err
	}
	claims, err := a.OIDC.ValidateIDToken(ctx, cfg, idToken, nonce)
	if err != nil {
		return "", nil, err
	}
	var userID uuid.UUID
	err = a.S.Pool.QueryRow(ctx, `SELECT user_id FROM user_identities WHERE provider_slug=$1 AND subject=$2`, s.Slug, claims.Subject).Scan(&userID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
		if !s.AutoProvision || !claims.EmailVerified || claims.Email == "" || !emailDomainAllowed(claims.Email, s.AllowedEmailDomains) {
			return "", nil, errors.New("account is not linked; ask an administrator to link it")
		}
		base := strings.Split(strings.ToLower(claims.Email), "@")[0]
		username := base
		for i := 1; i < 100; i++ {
			var taken int
			_ = a.S.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE lower(username)=lower($1)`, username).Scan(&taken)
			if taken == 0 {
				break
			}
			username = fmt.Sprintf("%s-%d", base, i)
		}
		u, err := a.CreateLocalUser(ctx, UserInput{Username: username, Email: claims.Email, DisplayName: firstNonEmpty(claims.DisplayName, username), Roles: []string{s.DefaultRole}})
		if err != nil {
			return "", nil, err
		}
		userID = u.ID
		if _, err := a.S.Pool.Exec(ctx, `INSERT INTO user_identities(id, user_id, provider_slug, subject, email, email_verified, last_login_at)
			VALUES($1,$2,$3,$4,$5,$6,now())`, uuid.New(), userID, s.Slug, claims.Subject, claims.Email, claims.EmailVerified); err != nil {
			return "", nil, err
		}
	} else {
		_, _ = a.S.Pool.Exec(ctx, `UPDATE user_identities SET last_login_at=now(), email=$1, email_verified=$2 WHERE provider_slug=$3 AND subject=$4`, claims.Email, claims.EmailVerified, s.Slug, claims.Subject)
	}
	u, err := a.GetUser(ctx, userID)
	if err != nil || !u.Enabled {
		return "", nil, errors.New("account is disabled")
	}
	cache, _ := a.loadScopeCache(ctx)
	roleSet := map[string]bool{}
	var roles []string
	for _, r := range u.Roles {
		if !roleSet[r] {
			roleSet[r] = true
			roles = append(roles, r)
		}
	}
	for _, r := range claims.Roles {
		if _, ok := cache[strings.ToLower(r)]; ok && !roleSet[strings.ToLower(r)] {
			roleSet[strings.ToLower(r)] = true
			roles = append(roles, strings.ToLower(r))
		}
	}
	claims.Subject = u.ID.String()
	claims.Username = u.Username
	claims.Email = u.Email
	claims.DisplayName = u.DisplayName
	claims.ClientID = s.Slug
	claims.Roles = roles
	claims.AuthMethod = "oidc:" + s.Slug
	raw, _, err := a.CreateSession(ctx, claims, meta)
	if err != nil {
		return "", nil, err
	}
	_, _ = a.S.Pool.Exec(ctx, `UPDATE users SET last_login_at=now(), updated_at=now() WHERE id=$1`, u.ID)
	return raw, claims, nil
}

func emailDomainAllowed(email string, domains []string) bool {
	if len(domains) == 0 {
		return true
	}
	parts := strings.SplitN(strings.ToLower(email), "@", 2)
	if len(parts) != 2 {
		return false
	}
	for _, d := range domains {
		if strings.EqualFold(strings.TrimSpace(d), parts[1]) {
			return true
		}
	}
	return false
}

// LinkUserIdentity links an SSO subject to an existing local user.
func (a *App) LinkUserIdentity(ctx context.Context, userID uuid.UUID, providerSlug, subject, email string, verified bool) error {
	if subject == "" {
		return errors.New("subject is required")
	}
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO user_identities(id, user_id, provider_slug, subject, email, email_verified)
		VALUES($1,$2,$3,$4,$5,$6)`, uuid.New(), userID, strings.ToLower(providerSlug), subject, email, verified)
	if err != nil && isUniqueErr(err) {
		return errors.New("identity already linked")
	}
	return err
}
