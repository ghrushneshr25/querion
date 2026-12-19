package capabilities

import (
	"testing"
	"time"
)

func TestRegistryRegistrationLookupAndOrdering(t *testing.T) {
	r := NewRegistry()
	if !r.Register(Descriptor{ID: "b", IntegrationID: "x", Name: "B", Category: "search"}) {
		t.Fatal("first register should return true")
	}
	// Identical duplicate is idempotent and returns false.
	if r.Register(Descriptor{ID: "b", IntegrationID: "x", Name: "B", Category: "search"}) {
		t.Fatal("identical duplicate should return false")
	}
	r.Register(Descriptor{ID: "a", IntegrationID: "x", Name: "A", Category: "search"})
	r.Register(Descriptor{ID: "c", IntegrationID: "y", Name: "C", Category: "cloud"})
	list := r.ByIntegration("x")
	if len(list) != 2 || list[0].ID != "a" || list[1].ID != "b" {
		t.Fatalf("ByIntegration ordering = %+v", list)
	}
	byCat := r.ByCategory("search")
	if len(byCat) != 2 {
		t.Fatalf("ByCategory = %+v", byCat)
	}
	all := r.List()
	if len(all) != 3 || all[0].IntegrationID != "x" || all[1].IntegrationID != "x" || all[2].IntegrationID != "y" {
		t.Fatalf("List ordering = %+v", all)
	}
	if d, ok := r.Lookup("x", "b"); !ok || d.Name != "B" {
		t.Fatalf("Lookup = %+v %v", d, ok)
	}
	if _, ok := r.Lookup("x", "missing"); ok {
		t.Fatal("missing lookup should fail")
	}
}

func TestRegistryDuplicateConflictPanics(t *testing.T) {
	r := NewRegistry()
	r.Register(Descriptor{ID: "a", IntegrationID: "x", Name: "A"})
	defer func() {
		if recover() == nil {
			t.Fatal("conflicting duplicate should panic")
		}
	}()
	r.Register(Descriptor{ID: "a", IntegrationID: "x", Name: "Different"})
}

func TestEvaluateFeaturesAndDiscovery(t *testing.T) {
	r := NewRegistry()
	r.Register(Descriptor{ID: "core", IntegrationID: "x", Name: "core", DefaultAvailable: true})
	r.Register(Descriptor{ID: "security", IntegrationID: "x", Name: "security", PluginHints: []string{"security"}})
	r.Register(Descriptor{ID: "ism", IntegrationID: "x", Name: "ism", PluginHints: []string{"ism", "index-management"}})
	r.Register(Descriptor{ID: "transform", IntegrationID: "x", Name: "transform", PluginHints: []string{"transform"}})

	features := r.EvaluateFeatures("x", "opensearch-security opensearch-index-management", nil)
	if !features["core"] || !features["security"] || !features["ism"] || features["transform"] {
		t.Fatalf("features = %+v", features)
	}
	excluded := r.EvaluateFeatures("x", "opensearch-security opensearch-index-management", map[string]bool{"security": true, "ism": true})
	if excluded["security"] || excluded["ism"] || !excluded["core"] {
		t.Fatalf("excluded features = %+v", excluded)
	}
	empty := r.EvaluateFeatures("x", "", nil)
	if !empty["core"] || empty["security"] {
		t.Fatalf("empty plugin features = %+v", empty)
	}

	d := Discovery{IntegrationID: "x", Version: "2.17.0", Features: features}
	n := d.Normalize()
	if n.DiscoveredAt.IsZero() || len(n.FeatureStates) != len(features) {
		t.Fatalf("normalized discovery = %+v", n)
	}
	if !n.Has("security") || n.Has("missing") {
		t.Fatal("Discovery.Has failed")
	}
	if d.DiscoveredAt.After(time.Now().Add(time.Minute)) {
		t.Fatal("unexpected future timestamp")
	}
}
