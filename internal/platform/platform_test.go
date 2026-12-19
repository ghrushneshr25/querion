package platform

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestFingerprintSQLNormalizesLiteralsAndComments(t *testing.T) {
	a := `/* load */ SELECT id, name FROM "Users" WHERE email = 'a@example.com' AND id IN (1, 2, $3) -- trailing`
	b := `select id, name from "Users" where email = 'b@example.org' and id in (99, 100, $9)`
	if FingerprintSQL(a) != FingerprintSQL(b) {
		t.Fatalf("equivalent queries should fingerprint identically:\n%s\n%s", NormalizeSQL(a), NormalizeSQL(b))
	}
	c := `SELECT id FROM "Users" WHERE email = 'a'`
	if FingerprintSQL(a) == FingerprintSQL(c) {
		t.Fatal("different query structure must not fingerprint identically")
	}
	if got := NormalizeSQL(a); strings.Contains(got, "a@example.com") || strings.Contains(got, "load") {
		t.Fatalf("normalized SQL leaked literal/comment: %s", got)
	}
}

func TestFingerprintSQLDollarQuotes(t *testing.T) {
	a := `SELECT $$secret$$, $tag$more secret$tag$ FROM t`
	b := `select 'one', 'two' from t`
	if NormalizeSQL(a) != NormalizeSQL(b) {
		t.Fatalf("dollar quotes normalization = %q, want %q", NormalizeSQL(a), NormalizeSQL(b))
	}
}

func TestRedactQueryTextModes(t *testing.T) {
	raw := `SELECT * FROM users WHERE password = 'hunter2' AND url = 'postgres://u:p@host/db'`
	text, applied := RedactQueryText(raw, QueryTextFull)
	if text == nil || !applied || strings.Contains(*text, "hunter2") || strings.Contains(*text, "u:p@") {
		t.Fatalf("full redaction leak: %v applied=%v", text, applied)
	}
	red, _ := RedactQueryText(raw, QueryTextRedacted)
	if red == nil || strings.Contains(*red, "hunter2") || !strings.Contains(*red, "'?'") {
		t.Fatalf("redacted mode unexpected: %v", red)
	}
	off, applied := RedactQueryText(raw, QueryTextDisabled)
	if off != nil || applied {
		t.Fatalf("disabled mode should not store text: %v %v", off, applied)
	}
}

func TestAuthorizerScopesAndACL(t *testing.T) {
	az := Authorizer{}
	readActor := Actor{Type: ActorUser, Subject: "u1", Roles: []string{"read_only"}, Scopes: map[string]bool{
		string(CapConnectionRead): true, string(CapConnectionExecuteRead): true, string(CapActivityRead): true,
	}}
	if err := az.Authorize(readActor, CapConnectionExecuteRead, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true}); err != nil {
		t.Fatalf("read allowed: %v", err)
	}
	if err := az.Authorize(readActor, CapConnectionExecuteRead, Resource{ConnectionID: "c1", AccessLevel: AccessNone, Enabled: true}); err == nil {
		t.Fatal("default-deny ACL should reject no grant")
	}
	if err := az.Authorize(readActor, CapConnectionExecuteWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true}); err == nil {
		t.Fatal("read-only role must not write even with write ACL")
	}
	dev := Actor{Type: ActorUser, Subject: "u2", Roles: []string{"developer"}, Scopes: map[string]bool{
		string(CapConnectionExecuteWrite): true, string(CapConnectionExecuteRead): true, string(CapConnectionRead): true,
	}}
	if err := az.Authorize(dev, CapConnectionExecuteWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: false}); err == nil {
		t.Fatal("write must be blocked when profile allow_writes is false")
	}
	if err := az.Authorize(dev, CapConnectionExecuteWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true}); err != nil {
		t.Fatalf("developer with write ACL should write: %v", err)
	}
	if err := az.Authorize(dev, CapConnectionExecuteWrite, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true, AllowWrites: true}); err == nil {
		t.Fatal("read ACL must not permit write")
	}
	admin := Actor{Type: ActorUser, Subject: "a", Roles: []string{"admin"}, Scopes: map[string]bool{"*": true}}
	if err := az.Authorize(admin, CapRolesManage, Resource{ConnectionID: "c1", AccessLevel: AccessNone}); err != nil {
		t.Fatalf("admin wildcard should allow any scope/ACL: %v", err)
	}
	// Custom scopes work without code changes.
	custom := Actor{Type: ActorUser, Subject: "custom", Roles: []string{"auditor"}, Scopes: map[string]bool{"future.endpoint.scope": true}}
	if err := az.Authorize(custom, "future.endpoint.scope", Resource{}); err != nil {
		t.Fatalf("custom scope should authorize: %v", err)
	}
}

func TestResolveConnectionAccessBatchFastPaths(t *testing.T) {
	app := &App{}
	admin := Actor{Type: ActorUser, Roles: []string{"admin"}, Scopes: map[string]bool{"*": true}}
	levels, err := app.ResolveConnectionAccessBatch(context.Background(), admin, []string{"c1", "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if levels["c1"] != AccessFull || levels["c2"] != AccessFull {
		t.Fatalf("admin levels = %+v", levels)
	}
	anon := Actor{Type: ActorAnonymous}
	levels, err = app.ResolveConnectionAccessBatch(context.Background(), anon, []string{"c1"})
	if err != nil {
		t.Fatal(err)
	}
	if levels["c1"] != AccessNone {
		t.Fatalf("anonymous level = %q", levels["c1"])
	}
	empty, err := app.ResolveConnectionAccessBatch(context.Background(), admin, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty batch = %v, %v", empty, err)
	}
}

type sqlStateError struct{}

func (sqlStateError) Error() string    { return "boom" }
func (sqlStateError) SQLState() string { return "08006" }

func TestClientErrorMessage(t *testing.T) {
	if got := clientErrorMessage(sqlStateError{}, "internal error"); got != "internal error" {
		t.Fatalf("sqlstate message = %q", got)
	}
	if got := clientErrorMessage(fmt.Errorf("dial tcp 127.0.0.1:5432: connect: connection refused"), "internal error"); got != "internal error" {
		t.Fatalf("network message = %q", got)
	}
	if got := clientErrorMessage(fmt.Errorf("role already exists"), "internal error"); got != "role already exists" {
		t.Fatalf("validation message = %q", got)
	}
}

func TestExtractRolesClaims(t *testing.T) {
	cfg := OIDCClientConfig{}
	claims := jwt.MapClaims{
		"querion_roles": []any{"Developer", "custom_role", "admin"},
		"roles":         []any{"ignored_role"},
	}
	got := extractRoles(claims, cfg, "my-client")
	want := map[string]bool{"developer": true, "custom_role": true, "admin": true}
	if len(got) != len(want) {
		t.Fatalf("roles = %v, want %v", got, want)
	}
	for _, r := range got {
		if !want[r] {
			t.Fatalf("unexpected role %q in %v", r, got)
		}
	}
}

func TestValidateAccessTokenAndIDToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "test-key"
	n := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes())
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/auth",
				"token_endpoint":         server.URL + "/token",
				"jwks_uri":               server.URL + "/jwks",
				"end_session_endpoint":   server.URL + "/logout",
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
				"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e,
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := OIDCClientConfig{Issuer: server.URL, ClientID: "querion-dashboard", Audience: "querion-dashboard,mcp-client"}
	sign := func(claims jwt.MapClaims) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = kid
		s, err := tok.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	v := NewOIDCValidator()
	ctx := context.Background()
	// ID token validation + nonce.
	idTok := sign(jwt.MapClaims{
		"iss": server.URL, "sub": "user-1", "aud": "querion-dashboard", "exp": time.Now().Add(time.Hour).Unix(),
		"nonce": "n1", "preferred_username": "alice", "email": "alice@example.com", "name": "Alice",
		"querion_roles": []any{"developer"},
	})
	claims, err := v.ValidateIDToken(ctx, cfg, idTok, "n1")
	if err != nil {
		t.Fatalf("ID token: %v", err)
	}
	if claims.Subject != "user-1" || claims.Username != "alice" || claims.IsService || len(claims.Roles) != 1 || claims.Roles[0] != "developer" {
		t.Fatalf("claims = %+v", claims)
	}
	if _, err := v.ValidateIDToken(ctx, cfg, idTok, "wrong"); err == nil {
		t.Fatal("nonce mismatch should fail")
	}
	// Access token for a service account client.
	accessTok := sign(jwt.MapClaims{
		"iss": server.URL, "sub": "svc-sub", "azp": "mcp-client", "client_id": "mcp-client", "aud": "account",
		"exp": time.Now().Add(time.Hour).Unix(), "preferred_username": "service-account-mcp-client",
		"querion_roles": []any{"read_only"},
	})
	ac, err := v.ValidateAccessToken(ctx, cfg, accessTok)
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	if !ac.IsService || ac.Subject != "mcp-client" || ac.ClientID != "mcp-client" || len(ac.Roles) != 1 || ac.Roles[0] != "read_only" {
		t.Fatalf("access claims = %+v", ac)
	}
	// Wrong audience/client must fail.
	badCfg := cfg
	badCfg.Audience = "other-client"
	if _, err := v.ValidateAccessToken(ctx, badCfg, accessTok); err == nil {
		t.Fatal("unexpected client should fail audience check")
	}
	// Expired token must fail.
	expired := sign(jwt.MapClaims{"iss": server.URL, "sub": "u", "aud": "querion-dashboard", "exp": time.Now().Add(-time.Hour).Unix()})
	if _, err := v.ValidateIDToken(ctx, cfg, expired, ""); err == nil {
		t.Fatal("expired token should fail")
	}
}

func TestPKCE(t *testing.T) {
	verifier, challenge, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	if verifier == "" || challenge != PKCEChallenge(verifier) || strings.Contains(challenge, "=") {
		t.Fatalf("bad PKCE pair: %q %q", verifier, challenge)
	}
	if fmt.Sprintf("%s", challenge) == verifier {
		t.Fatal("challenge must differ from verifier")
	}
}

func TestOpenSearchAuthorizerPolicy(t *testing.T) {
	az := Authorizer{}
	reader := Actor{Type: ActorUser, Subject: "u", Roles: []string{"read_only"}, Scopes: map[string]bool{
		string(CapOpenSearchConnectionView): true,
		string(CapOpenSearchSearchExecute):  true,
		string(CapOpenSearchDocumentRead):   true,
	}}
	if err := az.Authorize(reader, CapOpenSearchSearchExecute, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true}); err != nil {
		t.Fatalf("OpenSearch search read allowed: %v", err)
	}
	if err := az.Authorize(reader, CapOpenSearchSearchExecute, Resource{ConnectionID: "c1", AccessLevel: AccessNone, Enabled: true}); err == nil {
		t.Fatal("missing OpenSearch ACL grant must deny")
	}
	if err := az.Authorize(reader, CapOpenSearchSearchExecute, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: false}); err == nil {
		t.Fatal("disabled OpenSearch connection must deny")
	}
	if err := az.Authorize(reader, CapOpenSearchDocumentWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true}); err == nil {
		t.Fatal("read-only role must not mutate OpenSearch")
	}

	developer := Actor{Type: ActorUser, Subject: "dev", Roles: []string{"developer"}, Scopes: map[string]bool{
		string(CapOpenSearchDocumentWrite):    true,
		string(CapOpenSearchIndexManage):      true,
		string(CapOpenSearchClusterManage):    true,
		string(CapOpenSearchSnapshotManage):   true,
		string(CapOpenSearchSecurityManage):   true,
		string(CapOpenSearchConnectionManage): true,
	}}
	if err := az.Authorize(developer, CapOpenSearchDocumentWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: false}); !errors.Is(err, ErrPolicy) {
		t.Fatalf("allow_writes=false should return policy error, got %v", err)
	}
	if err := az.Authorize(developer, CapOpenSearchDocumentWrite, Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true}); err != nil {
		t.Fatalf("developer with write ACL and allow_writes should mutate: %v", err)
	}
	if err := az.Authorize(developer, CapOpenSearchDocumentWrite, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true, AllowWrites: true}); err == nil {
		t.Fatal("read ACL must not permit OpenSearch mutation")
	}
	if err := az.Authorize(developer, CapOpenSearchConnectionManage, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true}); err == nil {
		t.Fatal("read ACL must not permit OpenSearch connection management")
	}
	if err := az.Authorize(developer, CapOpenSearchConnectionManage, Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true}); err != nil {
		t.Fatalf("full ACL should delegate OpenSearch management: %v", err)
	}
	// Full connection ACL delegates management even without the management scope.
	fullOnly := Actor{Type: ActorUser, Subject: "full", Roles: []string{"custom"}, Scopes: map[string]bool{}}
	if err := az.Authorize(fullOnly, CapOpenSearchConnectionManage, Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true}); err != nil {
		t.Fatalf("full ACL delegation failed: %v", err)
	}
	admin := Actor{Type: ActorUser, Scopes: map[string]bool{"*": true}}
	if err := az.Authorize(admin, CapOpenSearchSecurityManage, Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true, AllowWrites: true}); err != nil {
		t.Fatalf("admin should pass OpenSearch policy: %v", err)
	}
}
