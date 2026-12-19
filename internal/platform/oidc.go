package platform

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type oidcDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type jwkSet struct {
	Keys []jwk `json:"keys"`
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// IdentityClaims are the validated SSO identity fields used by Querion.
type IdentityClaims struct {
	Subject       string
	Username      string
	Email         string
	EmailVerified bool
	DisplayName   string
	ClientID      string
	Roles         []string
	IsService     bool
	AuthMethod    string
}

// OIDCClientConfig describes a directly configured OIDC/SSO provider.
type OIDCClientConfig struct {
	Issuer                string
	ClientID              string
	ClientSecret          string
	Scopes                string
	RedirectURL           string
	PostLogoutRedirectURL string
	Audience              string
}

// OIDCValidator performs SSO discovery, token exchange, and JWT validation.
type OIDCValidator struct {
	HTTPClient *http.Client

	mu        sync.Mutex
	discovery map[string]*oidcDiscovery
	jwks      map[string]*jwkSet
}

func NewOIDCValidator() *OIDCValidator {
	return &OIDCValidator{
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
		discovery:  map[string]*oidcDiscovery{},
		jwks:       map[string]*jwkSet{},
	}
}

func (v *OIDCValidator) client() *http.Client {
	if v.HTTPClient != nil {
		return v.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func validIssuerURL(issuer string) bool {
	return strings.HasPrefix(issuer, "https://") || strings.HasPrefix(issuer, "http://127.0.0.1") || strings.HasPrefix(issuer, "http://localhost")
}

func (v *OIDCValidator) Discover(ctx context.Context, issuer string) (*oidcDiscovery, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return nil, errors.New("issuer is required")
	}
	if !validIssuerURL(issuer) {
		return nil, errors.New("OIDC issuer must use https")
	}
	v.mu.Lock()
	if d := v.discovery[issuer]; d != nil {
		v.mu.Unlock()
		return d, nil
	}
	v.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC discovery status %d", resp.StatusCode)
	}
	var d oidcDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return nil, fmt.Errorf("parse OIDC discovery: %w", err)
	}
	if strings.TrimRight(d.Issuer, "/") != issuer {
		return nil, errors.New("OIDC discovery issuer mismatch")
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "" {
		return nil, errors.New("OIDC discovery document incomplete")
	}
	v.mu.Lock()
	if v.discovery == nil {
		v.discovery = map[string]*oidcDiscovery{}
	}
	v.discovery[issuer] = &d
	v.mu.Unlock()
	return &d, nil
}

func (v *OIDCValidator) fetchJWKS(ctx context.Context, jwksURL string) (*jwkSet, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("OIDC JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC JWKS status %d", resp.StatusCode)
	}
	var set jwkSet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("parse OIDC JWKS: %w", err)
	}
	v.mu.Lock()
	if v.jwks == nil {
		v.jwks = map[string]*jwkSet{}
	}
	v.jwks[jwksURL] = &set
	v.mu.Unlock()
	return &set, nil
}

func (v *OIDCValidator) keyFor(ctx context.Context, jwksURL, kid string) (any, error) {
	v.mu.Lock()
	set := v.jwks[jwksURL]
	v.mu.Unlock()
	pick := func(s *jwkSet) (any, error) {
		for _, k := range s.Keys {
			if kid != "" && k.Kid != kid {
				continue
			}
			if pub, err := parseJWK(k); err == nil {
				return pub, nil
			}
		}
		return nil, fmt.Errorf("OIDC signing key not found (kid=%q)", kid)
	}
	if set == nil {
		var err error
		set, err = v.fetchJWKS(ctx, jwksURL)
		if err != nil {
			return nil, err
		}
	}
	if pub, err := pick(set); err == nil {
		return pub, nil
	}
	set, err := v.fetchJWKS(ctx, jwksURL)
	if err != nil {
		return nil, err
	}
	return pick(set)
}

func parseJWK(k jwk) (any, error) {
	switch k.Kty {
	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, err
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, err
		}
		e := 0
		for _, b := range eb {
			e = e<<8 | int(b)
		}
		if e <= 0 {
			return nil, errors.New("invalid RSA exponent")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("unsupported EC curve %q", k.Crv)
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, err
		}
		yb, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, err
		}
		return &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(xb), Y: new(big.Int).SetBytes(yb)}, nil
	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", k.Kty)
	}
}

// NewPKCE returns verifier and S256 challenge.
func NewPKCE() (verifier, challenge string, err error) {
	verifier, err = randomToken(32)
	if err != nil {
		return "", "", err
	}
	return verifier, PKCEChallenge(verifier), nil
}

// PKCEChallenge returns BASE64URL(SHA256(verifier)) without padding.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthorizationURL builds the SSO authorization request URL.
func (v *OIDCValidator) AuthorizationURL(ctx context.Context, cfg OIDCClientConfig, state, nonce, challenge, redirectURI string) (string, error) {
	d, err := v.Discover(ctx, cfg.Issuer)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", cfg.Scopes)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode(), nil
}

// EndSessionURL returns the SSO end-session URL when available.
func (v *OIDCValidator) EndSessionURL(ctx context.Context, cfg OIDCClientConfig) string {
	d, err := v.Discover(ctx, cfg.Issuer)
	if err != nil || d.EndSessionEndpoint == "" {
		return ""
	}
	q := url.Values{}
	if cfg.PostLogoutRedirectURL != "" {
		q.Set("post_logout_redirect_uri", cfg.PostLogoutRedirectURL)
	}
	q.Set("client_id", cfg.ClientID)
	sep := "?"
	if strings.Contains(d.EndSessionEndpoint, "?") {
		sep = "&"
	}
	return d.EndSessionEndpoint + sep + q.Encode()
}

// ExchangeCode exchanges an authorization code at SSO's token endpoint.
func (v *OIDCValidator) ExchangeCode(ctx context.Context, cfg OIDCClientConfig, code, redirectURI, verifier string) (idToken, accessToken string, err error) {
	d, err := v.Discover(ctx, cfg.Issuer)
	if err != nil {
		return "", "", err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", cfg.ClientID)
	form.Set("client_secret", cfg.ClientSecret)
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := v.client().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("OIDC token exchange: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("OIDC token endpoint status %d", resp.StatusCode)
	}
	var tok struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.IDToken == "" {
		return "", "", errors.New("OIDC token response missing id_token")
	}
	return tok.IDToken, tok.AccessToken, nil
}

func (v *OIDCValidator) parseAndVerify(ctx context.Context, cfg OIDCClientConfig, rawToken string, requireNonce bool) (jwt.MapClaims, *oidcDiscovery, error) {
	d, err := v.Discover(ctx, cfg.Issuer)
	if err != nil {
		return nil, nil, err
	}
	claims := jwt.MapClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512"}),
		jwt.WithIssuer(strings.TrimRight(cfg.Issuer, "/")),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)
	parsed, err := parser.ParseWithClaims(rawToken, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.keyFor(ctx, d.JWKSURI, kid)
	})
	if err != nil || !parsed.Valid {
		return nil, nil, fmt.Errorf("invalid SSO token: %w", err)
	}
	return claims, d, nil
}

func claimString(claims jwt.MapClaims, key string) string {
	if v, ok := claims[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func claimBool(claims jwt.MapClaims, key string) bool {
	if v, ok := claims[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func claimStrings(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, strings.ToLower(s))
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			out = append(out, strings.ToLower(s))
		}
		return out
	case string:
		if t == "" {
			return nil
		}
		return []string{strings.ToLower(t)}
	}
	return nil
}

// extractRoles reads Querion role names from the fixed "querion_roles" claim.
func extractRoles(claims jwt.MapClaims, cfg OIDCClientConfig, azp string) []string {
	_ = cfg
	_ = azp
	raw := claimStrings(claims[RolesClaim])
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out
}

func lookupPath(m map[string]any, path string) any {
	parts := strings.Split(path, ".")
	var cur any = m
	for _, p := range parts {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = mm[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func audienceContains(v any, want string) bool {
	switch t := v.(type) {
	case string:
		return t == want
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}

// ValidateIDToken validates a SSO ID token (audience, nonce) and extracts identity + roles.
func (v *OIDCValidator) ValidateIDToken(ctx context.Context, cfg OIDCClientConfig, rawToken, nonce string) (*IdentityClaims, error) {
	claims, _, err := v.parseAndVerify(ctx, cfg, rawToken, true)
	if err != nil {
		return nil, err
	}
	if !audienceContains(claims["aud"], cfg.ClientID) {
		return nil, errors.New("ID token audience mismatch")
	}
	if claimString(claims, "nonce") != nonce {
		return nil, errors.New("ID token nonce mismatch")
	}
	sub := claimString(claims, "sub")
	if sub == "" {
		return nil, errors.New("ID token missing subject")
	}
	username := claimString(claims, "preferred_username")
	azp := claimString(claims, "azp")
	return &IdentityClaims{
		Subject:       sub,
		Username:      username,
		Email:         claimString(claims, "email"),
		EmailVerified: claimBool(claims, "email_verified"),
		DisplayName:   firstNonEmpty(claimString(claims, "name"), username),
		ClientID:      firstNonEmpty(azp, cfg.ClientID),
		Roles:         extractRoles(claims, cfg, azp),
		IsService:     strings.HasPrefix(username, "service-account-"),
	}, nil
}

// ValidateAccessToken validates a SSO access token for API/MCP/CLI callers.
func (v *OIDCValidator) ValidateAccessToken(ctx context.Context, cfg OIDCClientConfig, rawToken string) (*IdentityClaims, error) {
	claims, _, err := v.parseAndVerify(ctx, cfg, rawToken, false)
	if err != nil {
		return nil, err
	}
	azp := claimString(claims, "azp")
	clientID := firstNonEmpty(claimString(claims, "client_id"), azp)
	allowed := splitCSV(cfg.Audience)
	if len(allowed) == 0 && cfg.ClientID != "" {
		allowed = []string{cfg.ClientID}
	}
	if !tokenAudienceAllowed(claims, azp, clientID, allowed) {
		return nil, errors.New("access token audience/client mismatch")
	}
	username := claimString(claims, "preferred_username")
	sub := claimString(claims, "sub")
	isService := strings.HasPrefix(username, "service-account-") || (azp != "" && sub == "")
	actorSubject := sub
	if isService {
		actorSubject = firstNonEmpty(clientID, azp)
	}
	if actorSubject == "" {
		return nil, errors.New("access token missing subject")
	}
	return &IdentityClaims{
		Subject:       actorSubject,
		Username:      username,
		Email:         claimString(claims, "email"),
		EmailVerified: claimBool(claims, "email_verified"),
		DisplayName:   firstNonEmpty(claimString(claims, "name"), username),
		ClientID:      firstNonEmpty(clientID, azp),
		Roles:         extractRoles(claims, cfg, firstNonEmpty(azp, clientID)),
		IsService:     isService,
	}, nil
}

func tokenAudienceAllowed(claims jwt.MapClaims, azp, clientID string, allowed []string) bool {
	for _, a := range allowed {
		if a == "" {
			continue
		}
		if azp == a || clientID == a || audienceContains(claims["aud"], a) {
			return true
		}
	}
	return false
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
