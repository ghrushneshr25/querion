// Package config contains the shared configuration abstractions used by
// integration validation and secret handling. Provider-specific typed settings
// live in each integration package (for example opensearch's config package);
// the application config package is the compatibility envelope persisted on
// disk.
package config

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// SchemaVersion is the current generic integration configuration schema
// version. Provider-specific configs may add their own version field.
const SchemaVersion = "1.0"

// ValidationIssue is a normalized configuration validation failure.
type ValidationIssue struct {
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// Error converts issues into a stable error string for legacy callers.
func (i ValidationIssue) Error() string {
	if i.Field != "" {
		return i.Field + ": " + i.Message
	}
	return i.Message
}

// Validator validates provider-specific configuration. Integration packages
// implement this interface inside their own configuration code.
type Validator interface {
	Validate(ctx context.Context, cfg models.IntegrationConfig) []ValidationIssue
}

// ValidatorFunc adapts a function to Validator.
type ValidatorFunc func(ctx context.Context, cfg models.IntegrationConfig) []ValidationIssue

func (f ValidatorFunc) Validate(ctx context.Context, cfg models.IntegrationConfig) []ValidationIssue {
	return f(ctx, cfg)
}

// SecretRef describes a credential reference without carrying plaintext into
// common models or audit metadata.
type SecretRef struct {
	Provider string `json:"provider,omitempty"`
	Env      string `json:"env,omitempty"`
	SecretID string `json:"secret_id,omitempty"`
	Version  string `json:"version_stage,omitempty"`
	Redacted bool   `json:"redacted,omitempty"`
}

// RequiredString validates a required non-blank string.
func RequiredString(field, value string) *ValidationIssue {
	if strings.TrimSpace(value) == "" {
		return &ValidationIssue{Field: field, Code: "required", Message: field + " is required"}
	}
	return nil
}

// ValidateURLScheme checks a simple http(s) endpoint shape without leaking it
// to provider packages.
func ValidateURLScheme(field, value string) *ValidationIssue {
	lower := strings.ToLower(strings.TrimSpace(value))
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return &ValidationIssue{Field: field, Code: "invalid_url", Message: field + " must be a valid http(s) URL"}
	}
	return nil
}

// NormalizeIntegrationConfig fills common defaults.
func NormalizeIntegrationConfig(cfg *models.IntegrationConfig) {
	if cfg == nil {
		return
	}
	if cfg.Version == "" {
		cfg.Version = SchemaVersion
	}
	if cfg.Settings == nil {
		cfg.Settings = models.Metadata{}
	}
}

// RedactSecrets recursively replaces sensitive values in arbitrary config
// maps. It is intentionally independent from storage and audit persistence so
// every integration and API can share the same redaction policy.
func RedactSecrets(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if models.IsSensitiveKey(key) {
				if item != nil && item != "" {
					out[key] = "[redacted]"
				} else {
					out[key] = item
				}
				continue
			}
			out[key] = RedactSecrets(item)
		}
		return out
	case models.Metadata:
		return RedactSecrets(map[string]any(typed))
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = RedactSecrets(item)
		}
		return out
	case string:
		return typed
	default:
		return value
	}
}

// RedactMetadata redacts sensitive keys from typed integration metadata.
func RedactMetadata(meta models.Metadata) models.Metadata {
	if meta == nil {
		return nil
	}
	redacted, _ := RedactSecrets(map[string]any(meta)).(map[string]any)
	return models.Metadata(redacted)
}

var (
	reURLCredentials = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^:/@\s]+:)[^@\s]+@`)
	reSecretKV       = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|authorization)\s*[=:]\s*)[^\s,;]+`)
)

// RedactText replaces obvious secret-bearing URL credentials and key=value
// tokens in free-form text while preserving structure that is safe to keep.
func RedactText(text string) string {
	if text == "" {
		return text
	}
	out := reURLCredentials.ReplaceAllString(text, `${1}***@`)
	out = reSecretKV.ReplaceAllString(out, `${1}***`)
	return out
}

// SecretReferenceValue reports whether a credential value is an environment
// reference rather than an inline plaintext secret.
func SecretReferenceValue(value string) bool {
	return strings.Contains(value, "${")
}

// TimeoutSeconds converts a positive seconds value to a duration with a
// default, or reports false for invalid negative values.
func TimeoutSeconds(seconds int, fallback time.Duration) (time.Duration, bool) {
	if seconds < 0 {
		return 0, false
	}
	if seconds == 0 {
		return fallback, true
	}
	return time.Duration(seconds) * time.Second, true
}
