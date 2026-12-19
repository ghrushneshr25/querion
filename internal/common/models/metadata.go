package models

import (
	"encoding/json"
	"sort"
	"strings"
)

// Metadata is an extensible, JSON-serializable bag for integration-specific
// structured metadata. Secrets must never be stored here.
type Metadata map[string]any

// Get returns a metadata value.
func (m Metadata) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m[key]
	return v, ok
}

// String returns a string value or empty string.
func (m Metadata) String(key string) string {
	v, _ := m.Get(key)
	s, _ := v.(string)
	return s
}

// Bool returns a boolean value and whether it was present.
func (m Metadata) Bool(key string) (bool, bool) {
	v, ok := m.Get(key)
	b, _ := v.(bool)
	return b, ok
}

// Clone returns a shallow copy of the metadata.
func (m Metadata) Clone() Metadata {
	if m == nil {
		return nil
	}
	out := make(Metadata, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Keys returns sorted metadata keys for deterministic output.
func (m Metadata) Keys() []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// IntegrationConfig is the generic configuration envelope passed to provider
// config validation and initialization. Provider-specific typed settings stay
// inside each integration package.
type IntegrationConfig struct {
	IntegrationID string         `json:"integration_id"`
	ConnectionID  string         `json:"connection_id,omitempty"`
	Name          string         `json:"name,omitempty"`
	Enabled       bool           `json:"enabled"`
	AllowWrites   bool           `json:"allow_writes"`
	Version       string         `json:"config_version,omitempty"`
	Settings      Metadata       `json:"settings,omitempty"`
	Raw           map[string]any `json:"raw,omitempty"`
}

// AccessMode returns the derived access mode for this configuration.
func (c IntegrationConfig) AccessMode() AccessMode {
	return AccessModeFromAllowWrites(c.AllowWrites)
}

// MetadataFromJSON decodes arbitrary JSON object bytes into Metadata.
func MetadataFromJSON(raw []byte) Metadata {
	if len(raw) == 0 {
		return nil
	}
	var out Metadata
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// IsSensitiveKey reports whether a metadata key names a secret-bearing field.
func IsSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{"password", "secret", "api_key", "apikey", "token", "authorization", "credential", "private_key"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}
