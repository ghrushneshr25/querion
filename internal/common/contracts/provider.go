package contracts

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Provider is the registry-facing integration contract. Integrations may embed
// BaseProvider and override only the hooks they need.
type Provider interface {
	Metadata() models.Integration
	Capabilities() []capabilities.Descriptor
	ValidateConfig(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue
	Initialize(ctx context.Context, cfg models.IntegrationConfig) error
}

// BaseProvider provides default capability/config/init behavior for simple
// integrations.
type BaseProvider struct {
	Info           models.Integration
	CapabilityList []capabilities.Descriptor
	ValidateFn     func(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue
	InitFn         func(ctx context.Context, cfg models.IntegrationConfig) error
}

func (b *BaseProvider) Metadata() models.Integration { return b.Info }

func (b *BaseProvider) Capabilities() []capabilities.Descriptor {
	if len(b.CapabilityList) > 0 {
		out := make([]capabilities.Descriptor, len(b.CapabilityList))
		copy(out, b.CapabilityList)
		return out
	}
	return capabilities.Default.ByIntegration(b.Info.ID)
}

func (b *BaseProvider) ValidateConfig(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
	if b.ValidateFn != nil {
		return b.ValidateFn(ctx, cfg)
	}
	return nil
}

func (b *BaseProvider) Initialize(ctx context.Context, cfg models.IntegrationConfig) error {
	if b.InitFn != nil {
		return b.InitFn(ctx, cfg)
	}
	return nil
}

// ProviderFactory is a convenience constructor for BaseProvider.
func ProviderFactory(info models.Integration, validate func(context.Context, models.IntegrationConfig) []commonconfig.ValidationIssue, init func(context.Context, models.IntegrationConfig) error) *BaseProvider {
	return &BaseProvider{Info: info, ValidateFn: validate, InitFn: init}
}

var (
	_ Provider             = (*BaseProvider)(nil)
	_ OperationExecutor    = (OperationExecutor)(nil)
	_ Connection           = (Connection)(nil)
	_ CapabilityDiscoverer = (CapabilityDiscoverer)(nil)
)
