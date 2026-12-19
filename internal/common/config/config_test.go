package config

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

func TestValidationHelpersAndNormalization(t *testing.T) {
	if issue := RequiredString("endpoint", " "); issue == nil || issue.Code != "required" {
		t.Fatalf("RequiredString = %+v", issue)
	}
	if issue := RequiredString("endpoint", "https://localhost:9200"); issue != nil {
		t.Fatalf("valid required string issue = %+v", issue)
	}
	if issue := ValidateURLScheme("endpoint", "ftp://example"); issue == nil || issue.Code != "invalid_url" {
		t.Fatalf("ValidateURLScheme = %+v", issue)
	}
	if issue := ValidateURLScheme("endpoint", "https://example"); issue != nil {
		t.Fatalf("valid url issue = %+v", issue)
	}
	cfg := models.IntegrationConfig{IntegrationID: "x"}
	NormalizeIntegrationConfig(&cfg)
	if cfg.Version != SchemaVersion || cfg.Settings == nil {
		t.Fatalf("normalized config = %+v", cfg)
	}
	if d, ok := TimeoutSeconds(5, time.Second); !ok || d != 5*time.Second {
		t.Fatalf("TimeoutSeconds(5) = %v %v", d, ok)
	}
	if d, ok := TimeoutSeconds(0, 30*time.Second); !ok || d != 30*time.Second {
		t.Fatalf("TimeoutSeconds(0) = %v %v", d, ok)
	}
	if _, ok := TimeoutSeconds(-1, time.Second); ok {
		t.Fatal("negative timeout should fail")
	}
	if !SecretReferenceValue("${PGPASSWORD}") || SecretReferenceValue("plain") {
		t.Fatal("SecretReferenceValue mismatch")
	}
}

func TestRedactSecretsRecursively(t *testing.T) {
	input := map[string]any{
		"endpoint": "https://localhost:9200",
		"password": "secret",
		"api_key":  "key-123",
		"nested": map[string]any{
			"token":  "tok",
			"secret": "s",
			"safe":   "value",
		},
		"list":  []any{map[string]any{"authorization": "Bearer x", "name": "keep"}},
		"empty": "",
	}
	out, ok := RedactSecrets(input).(map[string]any)
	if !ok {
		t.Fatal("redact returned unexpected type")
	}
	if out["password"] != "[redacted]" || out["api_key"] != "[redacted]" || out["endpoint"] != "https://localhost:9200" {
		t.Fatalf("redacted map = %+v", out)
	}
	nested := out["nested"].(map[string]any)
	if nested["token"] != "[redacted]" || nested["secret"] != "[redacted]" || nested["safe"] != "value" {
		t.Fatalf("nested = %+v", nested)
	}
	list := out["list"].([]any)
	if list[0].(map[string]any)["authorization"] != "[redacted]" || list[0].(map[string]any)["name"] != "keep" {
		t.Fatalf("list = %+v", list)
	}
	meta := RedactMetadata(models.Metadata{"password": "x", "ok": "y"})
	if meta["password"] != "[redacted]" || meta["ok"] != "y" {
		t.Fatalf("RedactMetadata = %+v", meta)
	}
	if RedactMetadata(nil) != nil {
		t.Fatal("nil metadata should stay nil")
	}
}

func TestValidatorFunc(t *testing.T) {
	v := ValidatorFunc(func(_ context.Context, cfg models.IntegrationConfig) []ValidationIssue {
		if cfg.IntegrationID == "" {
			return []ValidationIssue{{Field: "integration_id", Code: "required", Message: "integration_id is required"}}
		}
		return nil
	})
	if issues := v.Validate(context.Background(), models.IntegrationConfig{}); len(issues) != 1 || !strings.Contains(issues[0].Error(), "integration_id") {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestRedactText(t *testing.T) {
	in := "connect postgres://user:topsecret@host/db password=abc token: xyz ok"
	out := RedactText(in)
	if strings.Contains(out, "topsecret") || strings.Contains(out, "abc") || strings.Contains(out, "xyz") {
		t.Fatalf("RedactText leaked secret: %q", out)
	}
	if !strings.Contains(out, "postgres://user:***@host/db") || !strings.Contains(out, "ok") {
		t.Fatalf("RedactText preserved too little: %q", out)
	}
	if RedactText("") != "" {
		t.Fatal("empty text")
	}
}
