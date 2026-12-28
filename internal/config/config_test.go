package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secretsmanager"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/auth/password"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/postgres"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestValidateRejectsDuplicateIDs(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [
	    {
	      "id": "same",
	      "name": "one",
	      "connection": { "host": "127.0.0.1", "port": 5432, "database": "db", "user": "u" },
	      "credentials": { "provider": "inline", "password": "p" }
	    },
	    {
	      "id": "same",
	      "name": "two",
	      "connection": { "host": "127.0.0.1", "port": 5432, "database": "db", "user": "u" },
	      "credentials": { "provider": "inline", "password": "p" }
	    }
	  ]
	}`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "duplicate id") {
		t.Fatalf("expected duplicate id error, got %v", err)
	}
}

func TestProfileByID(t *testing.T) {
	cfg := &Config{Profiles: []Profile{{ID: "a", Name: "one"}, {ID: "b", Name: "two"}, {Name: "legacy"}}}
	if p, ok := cfg.ProfileByID("b"); !ok || p.Name != "two" {
		t.Fatalf("ProfileByID = %+v, %v", p, ok)
	}
	if _, ok := cfg.ProfileByID(""); ok {
		t.Fatal("empty id must not resolve")
	}
}

func TestProfileFingerprintIgnoresID(t *testing.T) {
	a := Profile{Name: "local"}
	b := a
	a.ID = "one"
	b.ID = "two"
	fa, err := ProfileFingerprint(a)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := ProfileFingerprint(b)
	if err != nil {
		t.Fatal(err)
	}
	if fa != fb {
		t.Fatalf("id changed the fingerprint: %q != %q", fa, fb)
	}
}

func TestAWSProfileNames(t *testing.T) {
	base := Profile{Name: "db", Connection: Connection{Database: "db"}, Credentials: Credentials{Provider: "inline"}}
	if got := base.AWSProfileNames(); len(got) != 0 {
		t.Fatalf("inline profile AWS names = %v, want none", got)
	}
	ssm := base
	ssm.AWS = &AWSConfig{Profile: "prod"}
	if got, want := ssm.AWSProfileNames(), []string{"prod"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("SSM profile AWS names = %v, want %v", got, want)
	}
	secret := base
	secret.Credentials = Credentials{Provider: "aws_secrets_manager", Profile: "secrets"}
	if got, want := secret.AWSProfileNames(), []string{"secrets"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Secrets Manager AWS names = %v, want %v", got, want)
	}
	iamDefault := base
	iamDefault.Credentials = Credentials{Provider: "aws_iam"}
	if got, want := iamDefault.AWSProfileNames(), []string{"default"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("default IAM AWS names = %v, want %v", got, want)
	}
	osProfile := Profile{
		Name:        "os",
		Connection:  Connection{Engine: EngineOpenSearch, AuthType: AuthTypeSigV4},
		Credentials: Credentials{Provider: "inline", Profile: "os-aws"},
	}
	if got, want := osProfile.AWSProfileNames(), []string{"os-aws"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OpenSearch SigV4 AWS names = %v, want %v", got, want)
	}
}

func TestTLSConfigResolvesSymbolicRoots(t *testing.T) {
	p := Profile{Connection: Connection{SSLMode: "verify-full", SSLRootCert: "aws-rds"}}
	tlsCfg, err := p.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(tlsCfg.RootCertPEM) == 0 {
		t.Fatal("aws-rds did not resolve to PEM")
	}

	p.Connection.SSLRootCert = "system"
	tlsCfg, err = p.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	if tlsCfg.RootCertPEM != nil {
		t.Fatal("system roots should not produce PEM bytes")
	}

	p.Connection.SSLRootCert = filepath.Join(t.TempDir(), "missing.pem")
	if _, err := p.TLSConfig(); err == nil {
		t.Fatal("expected a missing custom CA bundle to fail")
	}
}

func TestDefaultTLSModeVerifiesTunnel(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "prod",
	    "connection": { "host": "127.0.0.1", "database": "db", "user": "u" },
	    "credentials": { "provider": "inline", "password": "p" },
	    "aws": {
	      "profile": "prod",
	      "ssm_tunnel": {
	        "target": "i-1",
	        "parameters": { "host": ["db.example"], "portNumber": ["5432"] }
	      }
	    }
	  }]
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Profiles[0].Connection.SSLMode; got != "verify-full" {
		t.Fatalf("default sslmode = %q, want verify-full", got)
	}
}

func TestValidateRejectsConnectionPassword(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "x",
	    "connection": { "host": "127.0.0.1", "port": 5432, "database": "db", "user": "u", "password": "secret" },
	    "credentials": { "provider": "inline", "password": "p" }
	  }]
	}`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected validation error")
	}
}

func TestValidateRequiresCredentials(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "x",
	    "connection": { "host": "127.0.0.1", "database": "db", "user": "u" }
	  }]
	}`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestSecretsManagerRequiresAWS(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "x",
	    "connection": { "database": "db", "user": "u" },
	    "credentials": { "provider": "aws_secrets_manager", "secret_id": "id" }
	  }]
	}`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestAWSRequiresProfile(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "x",
	    "connection": { "database": "db", "user": "u" },
	    "credentials": { "provider": "inline", "password": "p" },
	    "aws": { "ssm_tunnel": { "target": "i-1", "parameters": { "host": ["h"], "portNumber": ["5432"] } } }
	  }]
	}`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestMismatchedPorts(t *testing.T) {
	path := writeConfig(t, `{
	  "profiles": [{
	    "name": "x",
	    "connection": { "host": "127.0.0.1", "port": 5433, "database": "db", "user": "u" },
	    "credentials": { "provider": "inline", "password": "p" },
	    "aws": {
	      "profile": "dev",
	      "ssm_tunnel": {
	        "target": "i-1",
	        "parameters": { "host": ["h"], "portNumber": ["5432"], "localPortNumber": ["5432"] }
	      }
	    }
	  }]
	}`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected port mismatch error")
	}
}

func TestRegionFromARN(t *testing.T) {
	p := Profile{
		Credentials: Credentials{SecretID: "arn:aws:secretsmanager:us-east-1:123:secret:x"},
	}
	if got := p.SecretsManagerRegion(); got != "us-east-1" {
		t.Fatalf("got %q", got)
	}
}

func TestCredentialsRegionOverrides(t *testing.T) {
	p := Profile{
		Credentials: Credentials{Region: "us-west-2", SecretID: "arn:aws:secretsmanager:us-east-1:123:secret:x"},
		AWS:         &AWSConfig{Region: "ap-south-1"},
	}
	if got := p.SecretsManagerRegion(); got != "us-west-2" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveProfileNameSingle(t *testing.T) {
	cfg := &Config{Profiles: []Profile{{Name: "only"}}}
	name, err := cfg.ResolveProfileName("")
	if err != nil || name != "only" {
		t.Fatalf("got %q %v", name, err)
	}
}

func TestOpenSearchProfileValidationAndDefaults(t *testing.T) {
	cfg := &Config{Profiles: []Profile{{
		Name: "logs",
		Connection: Connection{
			Engine:   EngineOpenSearch,
			Endpoint: "https://localhost:9200",
		},
		Credentials: Credentials{Provider: "inline"},
		AllowWrites: true,
	}}}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid OpenSearch profile rejected: %v", err)
	}
	p := cfg.Profiles[0]
	if p.Connection.DeploymentType != DeploymentSelfManaged || p.Connection.AuthType != AuthTypeNone {
		t.Fatalf("defaults: %+v", p.Connection)
	}
	if p.Connection.RequestTimeoutSeconds != 30 || p.Connection.ConnectionTimeoutSeconds != 10 {
		t.Fatalf("timeouts: %+v", p.Connection)
	}
	if !p.WritesAllowed() || !p.IsOpenSearch() {
		t.Fatalf("policy = %v os=%v", p.WritesAllowed(), p.IsOpenSearch())
	}

	cases := []Profile{
		{Name: "bad-endpoint", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "ftp://x"}},
		{Name: "embedded-creds", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://u:p@x:9200"}},
		{Name: "bad-deploy", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", DeploymentType: "mars"}},
		{Name: "basic-user", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", AuthType: AuthTypeBasic}, Credentials: Credentials{Password: "p"}},
		{Name: "basic-pass", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", AuthType: AuthTypeBasic, User: "u"}},
		{Name: "api-key", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", AuthType: AuthTypeAPIKey}},
		{Name: "sigv4-region", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", AuthType: AuthTypeSigV4}},
		{Name: "bad-auth", Connection: Connection{Engine: EngineOpenSearch, Endpoint: "https://x", AuthType: "kerberos"}},
	}
	for _, profile := range cases {
		c := &Config{Profiles: []Profile{profile}}
		c.Normalize()
		if err := c.Validate(); err == nil {
			t.Errorf("profile %s: expected validation error", profile.Name)
		}
	}
}
