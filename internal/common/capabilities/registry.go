package capabilities

import (
	"sort"
	"strings"
	"sync"
)

// Registry stores capability descriptors by integration. Registration is
// deterministic and duplicate capability IDs within one integration are
// rejected explicitly.
type Registry struct {
	mu    sync.RWMutex
	items map[string]map[string]Descriptor // integrationID -> capability ID -> descriptor
}

// NewRegistry creates an empty capability registry.
func NewRegistry() *Registry {
	return &Registry{items: map[string]map[string]Descriptor{}}
}

// Default is the process-wide capability registry used by integrations.
var Default = NewRegistry()

// Register registers one descriptor. It returns false when an identical
// registration already exists and panics on conflicting duplicates so init
// order bugs surface immediately.
func (r *Registry) Register(desc Descriptor) bool {
	if desc.ID == "" || desc.IntegrationID == "" {
		panic("capabilities: descriptor requires id and integration_id")
	}
	if desc.Name == "" {
		desc.Name = desc.ID
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[desc.IntegrationID] == nil {
		r.items[desc.IntegrationID] = map[string]Descriptor{}
	}
	if existing, ok := r.items[desc.IntegrationID][desc.ID]; ok {
		if existing.Name == desc.Name && existing.Description == desc.Description {
			return false
		}
		panic("capabilities: duplicate capability " + desc.IntegrationID + ":" + desc.ID)
	}
	r.items[desc.IntegrationID][desc.ID] = desc
	return true
}

// RegisterDefault registers a descriptor in the default registry.
func RegisterDefault(desc Descriptor) bool { return Default.Register(desc) }

// Lookup resolves one capability descriptor.
func (r *Registry) Lookup(integrationID, id string) (Descriptor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	desc, ok := r.items[integrationID][id]
	return desc, ok
}

// ByIntegration returns descriptors for one integration sorted by ID.
func (r *Registry) ByIntegration(integrationID string) []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entries := r.items[integrationID]
	out := make([]Descriptor, 0, len(entries))
	for _, desc := range entries {
		out = append(out, desc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ByCategory returns descriptors whose category matches.
func (r *Registry) ByCategory(category string) []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []Descriptor
	for _, entries := range r.items {
		for _, desc := range entries {
			if strings.EqualFold(desc.Category, category) {
				out = append(out, desc)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IntegrationID == out[j].IntegrationID {
			return out[i].ID < out[j].ID
		}
		return out[i].IntegrationID < out[j].IntegrationID
	})
	return out
}

// List returns every registered descriptor sorted by integration and ID.
func (r *Registry) List() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []Descriptor
	for _, entries := range r.items {
		for _, desc := range entries {
			out = append(out, desc)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IntegrationID == out[j].IntegrationID {
			return out[i].ID < out[j].ID
		}
		return out[i].IntegrationID < out[j].IntegrationID
	})
	return out
}

// EvaluateFeatures computes a feature availability map from plugin/hint
// information and registered descriptors. DefaultAvailable descriptors are
// always enabled unless excluded. Plugin descriptors are enabled when any
// PluginHint appears in the normalized hint text.
func (r *Registry) EvaluateFeatures(integrationID string, hintText string, excluded map[string]bool) map[string]bool {
	descs := r.ByIntegration(integrationID)
	lower := strings.ToLower(hintText)
	out := make(map[string]bool, len(descs))
	for _, desc := range descs {
		if excluded != nil && excluded[desc.ID] {
			out[desc.ID] = false
			continue
		}
		if desc.DefaultAvailable {
			out[desc.ID] = true
			continue
		}
		if len(desc.PluginHints) == 0 {
			out[desc.ID] = false
			continue
		}
		available := false
		for _, hint := range desc.PluginHints {
			if strings.Contains(lower, strings.ToLower(hint)) {
				available = true
				break
			}
		}
		out[desc.ID] = available
	}
	return out
}

// DefaultLookup resolves a descriptor from the process-wide registry.
func Lookup(integrationID, id string) (Descriptor, bool) { return Default.Lookup(integrationID, id) }
