package opensearch

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestOpenSearchIntegrationRegistrationAndContracts(t *testing.T) {
	provider, ok := registry.Integration(IntegrationID)
	if !ok {
		t.Fatal("OpenSearch integration not registered")
	}
	meta := provider.Metadata()
	if meta.ID != "opensearch" || meta.Category != models.CategorySearch || meta.Provider != "opensearch" || meta.Version == "" {
		t.Fatalf("metadata = %+v", meta)
	}
	if !meta.SupportsConnections || len(meta.Fields) == 0 || len(meta.Sections) == 0 || meta.DefaultProfile == nil {
		t.Fatalf("dynamic UI schema metadata missing: %+v", meta)
	}
	keys := map[string]bool{}
	for _, field := range meta.Fields {
		keys[field.Key] = true
	}
	for _, key := range []string{"name", "connection.endpoint", "connection.auth_type", "credentials.password", "credentials.api_key", "allow_writes"} {
		if !keys[key] {
			t.Fatalf("missing dynamic form field %q: %+v", key, meta.Fields)
		}
	}
	caps := registry.IntegrationCapabilities(IntegrationID)
	if len(caps) == 0 {
		t.Fatal("OpenSearch capabilities not registered")
	}
	found := map[string]bool{}
	for _, desc := range caps {
		found[desc.ID] = true
	}
	for _, id := range []string{"security", "ism", "snapshots", "ingest"} {
		if !found[id] {
			t.Fatalf("missing capability %q in %+v", id, caps)
		}
	}

	issues := registry.ValidateIntegrationConfig(context.Background(), IntegrationID, models.IntegrationConfig{
		Name: "os", Settings: models.Metadata{"endpoint": "https://localhost:9200"},
	})
	if len(issues) != 0 {
		t.Fatalf("valid config issues = %+v", issues)
	}
	issues = registry.ValidateIntegrationConfig(context.Background(), IntegrationID, models.IntegrationConfig{
		Name: "os", Settings: models.Metadata{"endpoint": "ftp://bad"},
	})
	if len(issues) == 0 {
		t.Fatal("invalid endpoint config accepted")
	}
	if err := registry.InitializeIntegration(context.Background(), IntegrationID, models.IntegrationConfig{}); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	// Operation catalog/classifier expose standardized models.
	op, err := (&Manager{}).ClassifyOperation("documents.index")
	if err != nil {
		t.Fatal(err)
	}
	if op.Class != models.OperationMutation || !op.Mutating || op.Capability != "opensearch.document.write" {
		t.Fatalf("classified operation = %+v", op)
	}
	if _, err := (&Manager{}).ClassifyOperation("unknown.operation"); err == nil {
		t.Fatal("unknown OpenSearch operation should be rejected")
	}
	if ops := (&Manager{}).Operations(); len(ops) < 50 {
		t.Fatalf("operation catalog too small: %d", len(ops))
	}

	// Discovery projection is normalized common model.
	capsModel := Capabilities{Version: "2.17.0", Features: map[string]bool{"security": true, "snapshots": true}}
	discovery := capsModel.ToDiscovery()
	if discovery.IntegrationID != IntegrationID || !discovery.Has("security") || discovery.DiscoveredAt.IsZero() {
		t.Fatalf("discovery = %+v", discovery)
	}

	// Adapters satisfy common contracts.
	var _ contracts.OperationExecutor = ExecutorAdapter{}
	var _ contracts.CapabilityDiscoverer = ConnectionAdapters{}
	_ = capabilities.Default
}

func TestOpenSearchManagerContractLifecycle(t *testing.T) {
	mock := newMockOpenSearch()
	srv := httptest.NewServer(mock)
	defer srv.Close()
	readOnly := osProfile("os-read", srv.URL, false, "none")
	readWrite := osProfile("os-write", srv.URL, true, "none")
	st := newOSStore(t, readOnly, readWrite)
	mgr := NewManager(st)
	defer mgr.Close()
	ctx := context.Background()

	meta, err := mgr.ResolveConnection(ctx, "os-read")
	if err != nil {
		t.Fatal(err)
	}
	if meta.AccessMode != models.AccessModeReadOnly || meta.AllowWrites || meta.Category != models.CategorySearch || meta.IntegrationType != IntegrationID {
		t.Fatalf("read-only metadata = %+v", meta)
	}
	meta, err = mgr.ResolveConnection(ctx, "os-write")
	if err != nil {
		t.Fatal(err)
	}
	if meta.AccessMode != models.AccessModeReadWrite || !meta.AllowWrites {
		t.Fatalf("read-write metadata = %+v", meta)
	}

	health, err := mgr.HealthCheck(ctx, "os-read")
	if err != nil || health.Status != models.HealthHealthy || health.LatencyMS < 0 {
		t.Fatalf("health = %+v err=%v", health, err)
	}
	adapter := mgr.ConnectionContract("os-read")
	if result, err := adapter.HealthCheck(ctx); err != nil || result.Status != models.HealthHealthy {
		t.Fatalf("adapter health = %+v err=%v", result, err)
	}
	discovery, err := adapter.DiscoverCapabilities(ctx)
	if err != nil || !discovery.Has("security") || discovery.IntegrationID != IntegrationID {
		t.Fatalf("adapter discovery = %+v err=%v", discovery, err)
	}

	executor := ExecutorAdapter{Manager: mgr}
	result, err := executor.Execute(ctx, models.OperationRequest{
		ConnectionID: "os-read", Operation: "search.execute",
		Params: map[string]string{"index": "logs"}, Body: []byte(`{}`),
	})
	if err != nil || result.Class != models.OperationRead || result.Operation != "search.execute" {
		t.Fatalf("executor read result = %+v err=%v", result, err)
	}
	if _, err := executor.Execute(ctx, models.OperationRequest{
		ConnectionID: "os-read", Operation: "indices.create",
		Params: map[string]string{"index": "blocked"},
	}); err == nil || AsError(err).Kind != KindReadOnlyRestriction {
		t.Fatalf("read-only mutation error = %v", err)
	}
}
