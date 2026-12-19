package audit

import (
	"encoding/json"

	"github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Metadata is the extensible metadata bag attached to audit events. Provider
// specific values belong in structured Metadata/Extended maps, never as
// provider-specific event structs.
type Metadata = models.Metadata

// MarshalMetadata encodes metadata to JSON with secret-bearing keys redacted.
func MarshalMetadata(meta Metadata) json.RawMessage {
	if len(meta) == 0 {
		return json.RawMessage(`{}`)
	}
	redacted := config.RedactSecrets(map[string]any(meta))
	raw, err := json.Marshal(redacted)
	if err != nil || len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

// ParseMetadata decodes legacy raw JSON metadata into a map.
func ParseMetadata(raw json.RawMessage) Metadata {
	if len(raw) == 0 {
		return Metadata{}
	}
	var out Metadata
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return Metadata{}
	}
	return out
}

// RedactRawMetadata recursively redacts sensitive keys in arbitrary JSON
// metadata while preserving all non-sensitive fields.
func RedactRawMetadata(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return raw
	}
	redacted := config.RedactSecrets(decoded)
	out, err := json.Marshal(redacted)
	if err != nil {
		return raw
	}
	return out
}

// MergeMetadata combines extension metadata with legacy raw metadata.
func MergeMetadata(raw json.RawMessage, extra Metadata) json.RawMessage {
	merged := ParseMetadata(raw)
	for k, v := range extra {
		merged[k] = v
	}
	return MarshalMetadata(merged)
}
