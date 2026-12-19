package models

import "time"

// Category is a functional integration domain.
type Category string

const (
	CategoryDatabase      Category = "database"
	CategorySearch        Category = "search"
	CategoryCloud         Category = "cloud"
	CategoryMessaging     Category = "messaging"
	CategoryObservability Category = "observability"
)

// Integration describes a registered integration implementation. It contains
// no secrets or connection-specific configuration.
type Integration struct {
	ID                  string        `json:"id"`
	Name                string        `json:"name"`
	Category            Category      `json:"category"`
	Provider            string        `json:"provider"`
	Version             string        `json:"version"`
	Description         string        `json:"description,omitempty"`
	Capabilities        []string      `json:"capabilities,omitempty"`
	ConfigSchema        string        `json:"config_schema_version,omitempty"`
	SupportsConnections bool          `json:"supports_connections"`
	DefaultProfile      Metadata      `json:"default_profile,omitempty"`
	Sections            []FormSection `json:"sections,omitempty"`
	Fields              []FieldSchema `json:"fields,omitempty"`
	Metadata            Metadata      `json:"metadata,omitempty"`
	RegisteredAt        time.Time     `json:"registered_at,omitempty"`
}

// Valid reports whether the integration metadata satisfies the common contract.
func (i Integration) Valid() bool {
	return i.ID != "" && i.Name != "" && i.Category != "" && i.Provider != ""
}
