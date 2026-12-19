package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

func testProvider(id string, category models.Category, provider string) *contracts.BaseProvider {
	return &contracts.BaseProvider{
		Info: models.Integration{
			ID: id, Name: id, Category: category, Provider: provider, Version: "1.0.0",
			Capabilities: []string{id + ".read"},
		},
		CapabilityList: []capabilities.Descriptor{
			{ID: id + ".read", Name: "Read", IntegrationID: id, Category: string(category), DefaultAvailable: true},
		},
		ValidateFn: func(_ context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
			if cfg.Settings.String("endpoint") == "" {
				return []commonconfig.ValidationIssue{{Field: "endpoint", Code: "required", Message: "endpoint is required"}}
			}
			return nil
		},
		InitFn: func(_ context.Context, cfg models.IntegrationConfig) error {
			if cfg.Settings.String("fail") == "true" {
				return errors.New("init failed")
			}
			return nil
		},
	}
}

func TestIntegrationRegistryDiscoveryValidationAndInitialization(t *testing.T) {
	r := NewIntegrationRegistry()
	r.Register(testProvider("search-x", models.CategorySearch, "x"))
	r.Register(testProvider("db-y", models.CategoryDatabase, "y"))
	r.Register(testProvider("search-z", models.CategorySearch, "z"))

	all := r.Integrations()
	if len(all) != 3 || all[0].ID != "db-y" || all[1].ID != "search-x" || all[2].ID != "search-z" {
		t.Fatalf("deterministic integrations = %+v", all)
	}
	if got := r.IntegrationsByCategory(models.CategorySearch); len(got) != 2 || got[0].ID != "search-x" || got[1].ID != "search-z" {
		t.Fatalf("by category = %+v", got)
	}
	if got := r.IntegrationsByProvider("x"); len(got) != 1 || got[0].ID != "search-x" {
		t.Fatalf("by provider = %+v", got)
	}
	if p, ok := r.Integration("search-x"); !ok || p.Metadata().ID != "search-x" {
		t.Fatalf("lookup = %+v %v", p, ok)
	}
	if _, ok := r.Integration("missing"); ok {
		t.Fatal("missing integration lookup should fail")
	}
	caps := r.IntegrationCapabilities("search-x")
	if len(caps) != 1 || caps[0].ID != "search-x.read" {
		t.Fatalf("capabilities = %+v", caps)
	}
	if desc, ok := capabilities.Default.Lookup("search-x", "search-x.read"); !ok || desc.IntegrationID != "search-x" {
		t.Fatalf("capability synced to common registry: %+v %v", desc, ok)
	}

	issues := r.ValidateConfig(context.Background(), "search-x", models.IntegrationConfig{})
	if len(issues) != 1 || issues[0].Field != "endpoint" {
		t.Fatalf("validation issues = %+v", issues)
	}
	issues = r.ValidateConfig(context.Background(), "search-x", models.IntegrationConfig{Settings: models.Metadata{"endpoint": "https://localhost"}})
	if len(issues) != 0 {
		t.Fatalf("valid config issues = %+v", issues)
	}
	if issues := r.ValidateConfig(context.Background(), "missing", models.IntegrationConfig{}); len(issues) != 1 || issues[0].Code != "unknown_integration" {
		t.Fatalf("unknown integration issues = %+v", issues)
	}
	if err := r.Initialize(context.Background(), "search-x", models.IntegrationConfig{Settings: models.Metadata{"endpoint": "x"}}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if err := r.Initialize(context.Background(), "search-x", models.IntegrationConfig{Settings: models.Metadata{"fail": "true"}}); err == nil {
		t.Fatal("initialize should propagate provider error")
	}
	if err := r.Initialize(context.Background(), "missing", models.IntegrationConfig{}); err == nil {
		t.Fatal("initialize unknown should fail")
	}
	// Identical duplicate registration is idempotent.
	r.Register(testProvider("search-x", models.CategorySearch, "x"))
	r.Register(testProvider("db-y", models.CategoryDatabase, "y"))
	r.Register(testProvider("search-z", models.CategorySearch, "z"))
}

func TestIntegrationRegistryDuplicateConflictPanics(t *testing.T) {
	r := NewIntegrationRegistry()
	r.Register(testProvider("one", models.CategorySearch, "x"))
	defer func() {
		if recover() == nil {
			t.Fatal("conflicting duplicate integration should panic")
		}
	}()
	conflict := testProvider("one", models.CategorySearch, "different-provider")
	r.Register(conflict)
}

func TestLegacyPluginOptionHelpers(t *testing.T) {
	opts := map[string]any{"s": "v", "i": float64(42), "b": true, "m": map[string]any{"k": "v"}}
	if StringOption(opts, "s") != "v" || IntOption(opts, "i") != 42 || !BoolOption(opts, "b") || MapOption(opts, "m")["k"] != "v" {
		t.Fatal("plugin option helpers mismatch")
	}
	if StringOption(nil, "x") != "" || IntOption(nil, "x") != 0 || BoolOption(nil, "x") || MapOption(nil, "x") != nil {
		t.Fatal("nil option helpers mismatch")
	}
}
