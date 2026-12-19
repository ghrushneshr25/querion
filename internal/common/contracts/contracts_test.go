package contracts

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

type fakeConnection struct{ meta models.Connection }

func (f fakeConnection) Metadata() models.Connection { return f.meta }
func (f fakeConnection) HealthCheck(context.Context) (models.HealthCheckResult, error) {
	return models.HealthCheckResult{Status: models.HealthHealthy}, nil
}
func (f fakeConnection) Close() error { return nil }

type fakeExecutor struct{}

func (fakeExecutor) Execute(context.Context, models.OperationRequest) (*models.OperationResult, error) {
	return &models.OperationResult{Operation: "read", Class: models.OperationRead, Status: "success"}, nil
}

type fakeDiscoverer struct{}

func (fakeDiscoverer) DiscoverCapabilities(context.Context) (capabilities.Discovery, error) {
	return capabilities.Discovery{IntegrationID: "fake", Version: "1.0.0", Features: map[string]bool{"read": true}}, nil
}

func TestBaseProviderDefaultsAndOverrides(t *testing.T) {
	p := ProviderFactory(models.Integration{
		ID: "fake", Name: "Fake", Category: models.CategorySearch, Provider: "fake", Version: "1.0.0",
	}, func(context.Context, models.IntegrationConfig) []commonconfig.ValidationIssue {
		return []commonconfig.ValidationIssue{{Code: "bad", Message: "bad config"}}
	}, func(context.Context, models.IntegrationConfig) error { return nil })
	if p.Metadata().ID != "fake" {
		t.Fatalf("metadata = %+v", p.Metadata())
	}
	if len(p.Capabilities()) != 0 {
		t.Fatalf("unexpected capabilities = %+v", p.Capabilities())
	}
	if issues := p.ValidateConfig(context.Background(), models.IntegrationConfig{}); len(issues) != 1 || issues[0].Code != "bad" {
		t.Fatalf("validate issues = %+v", issues)
	}
	if err := p.Initialize(context.Background(), models.IntegrationConfig{}); err != nil {
		t.Fatal(err)
	}
	var _ Provider = p
}

func TestConnectionAndExecutorContracts(t *testing.T) {
	var conn Connection = fakeConnection{meta: models.Connection{ID: "c1", AccessMode: models.AccessModeReadOnly, AllowWrites: false}}
	if conn.Metadata().AccessMode != models.AccessModeReadOnly || conn.Metadata().AllowWrites {
		t.Fatalf("connection metadata = %+v", conn.Metadata())
	}
	res, err := conn.HealthCheck(context.Background())
	if err != nil || res.Status != models.HealthHealthy {
		t.Fatalf("health = %+v err=%v", res, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	var executor OperationExecutor = fakeExecutor{}
	opRes, err := executor.Execute(context.Background(), models.OperationRequest{Operation: "read"})
	if err != nil || opRes.Class != models.OperationRead {
		t.Fatalf("execution = %+v err=%v", opRes, err)
	}
	var discoverer CapabilityDiscoverer = fakeDiscoverer{}
	discovery, err := discoverer.DiscoverCapabilities(context.Background())
	if err != nil || !discovery.Has("read") {
		t.Fatalf("discovery = %+v err=%v", discovery, err)
	}
}

func TestOperationClassificationDefaults(t *testing.T) {
	if models.NormalizeOperationClass("READ") != models.OperationRead {
		t.Fatal("READ normalization failed")
	}
	if models.NormalizeOperationClass("write") != models.OperationMutation {
		t.Fatal("write normalization failed")
	}
	if models.NormalizeOperationClass("mystery") != models.OperationUnknown {
		t.Fatal("unknown normalization failed")
	}
	if !models.OperationUnknown.IsStateMutating() {
		t.Fatal("UNKNOWN must be treated as potentially mutating")
	}
	if models.OperationRead.IsStateMutating() {
		t.Fatal("READ must not be state mutating")
	}
	op := models.Operation{Name: "x", Class: models.OperationMutation}.Normalize()
	if op.ID != "x" || !op.Mutating {
		t.Fatalf("normalized operation = %+v", op)
	}
}
