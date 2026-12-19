// Package contracts defines the small, composable interfaces shared by every
// Querion integration. Integrations implement only the capability interfaces
// they support; common infrastructure never imports a provider package.
package contracts

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

// MetadataProvider exposes integration identity and metadata.
type MetadataProvider interface {
	Metadata() models.Integration
}

// CapabilityProvider exposes the static capability descriptors an integration
// can offer. Dynamic availability is reported by CapabilityDiscoverer.
type CapabilityProvider interface {
	Capabilities() []capabilities.Descriptor
}

// ConfigValidator validates provider-specific configuration and returns
// standardized validation issues.
type ConfigValidator interface {
	ValidateConfig(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue
}

// Initializable optionally performs integration-level initialization.
type Initializable interface {
	Initialize(ctx context.Context, cfg models.IntegrationConfig) error
}

// Closable releases integration-level resources.
type Closable interface {
	Close(ctx context.Context) error
}

// Integration is the base integration contract. It intentionally does not
// include execution or connection methods so unrelated integrations are never
// forced to implement them.
type Integration interface {
	MetadataProvider
	CapabilityProvider
	ConfigValidator
}
