// Package capabilities defines the common capability descriptor and discovery
// model shared by all integrations. Authorization scopes live in
// internal/common/authorization; these descriptors describe provider features
// that can be discovered, gated, and displayed.
package capabilities

import (
	"time"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Descriptor describes one capability an integration can provide.
type Descriptor struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	IntegrationID    string   `json:"integration_id"`
	Category         string   `json:"category,omitempty"`
	PluginHints      []string `json:"plugin_hints,omitempty"`
	DefaultAvailable bool     `json:"default_available,omitempty"`
	Mutating         bool     `json:"mutating,omitempty"`
}

// FeatureState is the result of capability discovery for one feature.
type FeatureState struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
	Source    string `json:"source,omitempty"`
}

// Discovery is the normalized result returned by a capability discoverer.
// Integration-specific details belong in Metadata.
type Discovery struct {
	IntegrationID string          `json:"integration_id,omitempty"`
	Version       string          `json:"version"`
	Provider      string          `json:"provider,omitempty"`
	Features      map[string]bool `json:"features"`
	FeatureStates []FeatureState  `json:"feature_states,omitempty"`
	Metadata      models.Metadata `json:"metadata,omitempty"`
	DiscoveredAt  time.Time       `json:"discovered_at"`
}

// Has reports whether a discovered feature is available.
func (d *Discovery) Has(feature string) bool {
	if d == nil {
		return false
	}
	return d.Features[feature]
}

// Normalize ensures deterministic feature maps and timestamps.
func (d Discovery) Normalize() Discovery {
	if d.Features == nil {
		d.Features = map[string]bool{}
	}
	if d.DiscoveredAt.IsZero() {
		d.DiscoveredAt = time.Now().UTC()
	}
	if len(d.FeatureStates) == 0 && len(d.Features) > 0 {
		keys := make([]string, 0, len(d.Features))
		for k := range d.Features {
			keys = append(keys, k)
		}
		// stable order independent of caller map iteration
		sortStrings(keys)
		for _, k := range keys {
			d.FeatureStates = append(d.FeatureStates, FeatureState{ID: k, Available: d.Features[k]})
		}
	}
	return d
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
