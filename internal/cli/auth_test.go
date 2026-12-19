package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/personal"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func TestPersonalAuthSetup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("QUERION_EDITION", "personal")
	t.Setenv("QUERION_DATABASE_URL", "")
	t.Setenv("QUERION_OIDC_ISSUER", "")
	authFile := filepath.Join(t.TempDir(), "personal-auth.json")
	t.Setenv("QUERION_PERSONAL_AUTH_FILE", authFile)

	if _, err := runCLI(t, "auth", "setup", "--username", "alice", "--password", "short"); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Fatalf("short password error = %v", err)
	}
	if _, err := runCLI(t, "auth", "setup", "--password", "correct-horse"); err == nil || !strings.Contains(err.Error(), "--username is required") {
		t.Fatalf("missing username error = %v", err)
	}
	if _, err := runCLI(t, "auth", "setup", "--username", "alice"); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("missing password error = %v", err)
	}
	if _, err := runCLI(t, "auth", "setup", "--username", "alice", "--password", "correct-horse"); err != nil {
		t.Fatalf("auth setup: %v", err)
	}
	info, err := os.Stat(authFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("auth file mode = %o, want 600", info.Mode().Perm())
	}
	if !personal.Configured(authFile) || !personal.Verify(authFile, "alice", "correct-horse") {
		t.Fatal("personal credentials were not written correctly")
	}
}

func TestCommercialMigrateAndAuthRequireConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUERION_EDITION", "commercial")
	t.Setenv("QUERION_CONFIG_FILE", "")
	t.Setenv("QUERION_DATABASE_URL", "")
	if _, err := runCLI(t, "migrate", "status"); err == nil || !strings.Contains(err.Error(), "database_url") {
		t.Fatalf("migrate status error = %v", err)
	}
	if _, err := runCLI(t, "auth", "setup", "--username", "admin", "--password", "correct-horse"); err == nil || !strings.Contains(err.Error(), "database_url") {
		t.Fatalf("auth setup error = %v", err)
	}
}

func TestCredentialResolution(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUERION_EDITION", "personal")
	t.Setenv("QUERION_DATABASE_URL", "")
	t.Setenv("QUERION_OIDC_ISSUER", "")
	t.Setenv("QUERION_CLIENT_ID", "")
	t.Setenv("QUERION_CLIENT_SECRET", "")
	t.Setenv("QUERION_TOKEN", "")
	tokenFile := filepath.Join(t.TempDir(), "tokens.json")
	t.Setenv("QUERION_TOKEN_FILE", tokenFile)
	if err := tokens.Save(tokens.Set{Generation: "g", MCP: "mcp-token", Admin: "admin-token"}); err != nil {
		t.Fatal(err)
	}

	raw, err := resolveMCPCredential("test")
	if err != nil || raw != "mcp-token" {
		t.Fatalf("personal MCP credential = %q, %v", raw, err)
	}
	admin, err := resolveDaemonAdminToken()
	if err != nil || admin != "admin-token" {
		t.Fatalf("personal admin token = %q, %v", admin, err)
	}

	t.Setenv("QUERION_CLIENT_ID", "cid")
	t.Setenv("QUERION_CLIENT_SECRET", "csecret")
	t.Setenv("QUERION_TOKEN", "env-token")
	raw, err = resolveMCPCredential("test")
	if err != nil || raw != "cid:csecret" {
		t.Fatalf("client credential precedence = %q, %v", raw, err)
	}
	admin, err = resolveDaemonAdminToken()
	if err != nil || admin != "env-token" {
		t.Fatalf("QUERION_TOKEN admin = %q, %v", admin, err)
	}

	t.Setenv("QUERION_CLIENT_ID", "")
	t.Setenv("QUERION_CLIENT_SECRET", "")
	t.Setenv("QUERION_EDITION", "commercial")
	t.Setenv("QUERION_TOKEN", "")
	if _, err := resolveMCPCredential("querion connect"); err == nil || !strings.Contains(err.Error(), "QUERION_CLIENT_ID") {
		t.Fatalf("commercial MCP credential error = %v", err)
	}
	if _, err := resolveDaemonAdminToken(); err == nil || !strings.Contains(err.Error(), "QUERION_TOKEN") {
		t.Fatalf("commercial admin token error = %v", err)
	}
}
