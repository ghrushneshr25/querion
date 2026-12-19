// Package manifest registers OpenSearch integration metadata and capability
// descriptors without importing application persistence packages. This keeps
// the common registry usable from packages that must not depend on the runtime
// manager (and avoids import cycles).
package manifest

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	osconfig "github.com/ghrushneshr25/querion/internal/integrations/search/opensearch/config"
	"github.com/ghrushneshr25/querion/internal/version"
)

// IntegrationID is the stable integration identifier.
const IntegrationID = "opensearch"

var descriptors = []capabilities.Descriptor{
	{ID: "data_streams", Name: "Data streams", Description: "Index and data stream operations", IntegrationID: IntegrationID, Category: "search", DefaultAvailable: true},
	{ID: "snapshots", Name: "Snapshots", Description: "Snapshot repositories, snapshots, and restore", IntegrationID: IntegrationID, Category: "search", DefaultAvailable: true, Mutating: true},
	{ID: "ingest", Name: "Ingest pipelines", Description: "Ingest pipeline inspection and simulation", IntegrationID: IntegrationID, Category: "search", DefaultAvailable: true},
	{ID: "security", Name: "OpenSearch Security", Description: "Security users, roles, mappings, tenants, and configuration", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"security"}, Mutating: true},
	{ID: "ism", Name: "Index State Management", Description: "ISM policy inspection and management", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"ism", "index-management", "index_state_management"}, Mutating: true},
	{ID: "transform", Name: "Transforms", Description: "Index transforms", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"transform"}, Mutating: true},
	{ID: "alerting", Name: "Alerting", Description: "Alerting monitors", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"alerting"}, Mutating: true},
	{ID: "anomaly_detection", Name: "Anomaly detection", Description: "Anomaly detectors", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"anomaly"}, Mutating: true},
	{ID: "ml", Name: "Machine learning", Description: "ML models, kNN, and neural search", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"ml", "neural", "knn"}},
	{ID: "knn", Name: "k-NN", Description: "Approximate k-NN search", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"knn"}},
	{ID: "neural", Name: "Neural search", Description: "Neural search", IntegrationID: IntegrationID, Category: "search", PluginHints: []string{"neural"}},
}

// Register registers OpenSearch capability descriptors and provider metadata
// with the common registries. It is called from the opensearch package init
// (and is idempotent if invoked more than once).
func Register() {
	for _, desc := range descriptors {
		capabilities.RegisterDefault(desc)
	}
	registry.RegisterIntegration(&contracts.BaseProvider{
		Info:           integrationInfo(),
		CapabilityList: descriptors,
		ValidateFn: func(_ context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
			settings := settingsFromConfig(cfg)
			settings.Normalize()
			return settings.ValidationIssues(cfg.Name)
		},
	})
}

func capabilityIDs(descs []capabilities.Descriptor) []string {
	out := make([]string, 0, len(descs))
	for _, desc := range descs {
		out = append(out, desc.ID)
	}
	return out
}

// Capabilities returns the static OpenSearch capability descriptors.
func Capabilities() []capabilities.Descriptor {
	out := make([]capabilities.Descriptor, len(descriptors))
	copy(out, descriptors)
	return out
}

func settingsFromConfig(cfg models.IntegrationConfig) osconfig.Settings {
	settings := osconfig.Settings{
		Endpoint:       cfg.Settings.String("endpoint"),
		DeploymentType: cfg.Settings.String("deployment_type"),
		AuthType:       cfg.Settings.String("auth_type"),
		User:           cfg.Settings.String("user"),
		Password:       cfg.Settings.String("password"),
		APIKey:         cfg.Settings.String("api_key"),
		AWSProfile:     cfg.Settings.String("aws_profile"),
		AWSRegion:      cfg.Settings.String("aws_region"),
		Region:         cfg.Settings.String("region"),
	}
	if raw, ok := cfg.Settings["request_timeout_seconds"].(float64); ok {
		settings.RequestTimeoutSeconds = int(raw)
	}
	if raw, ok := cfg.Settings["connection_timeout_seconds"].(float64); ok {
		settings.ConnectionTimeoutSeconds = int(raw)
	}
	if raw, ok := cfg.Settings["tls_insecure_skip_verify"].(bool); ok {
		settings.TLSInsecureSkipVerify = raw
	}
	return settings
}

// Metadata returns the registered OpenSearch integration metadata.
func Metadata() models.Integration {
	p, ok := registry.Integration(IntegrationID)
	if !ok {
		return models.Integration{ID: IntegrationID, Name: "OpenSearch", Category: models.CategorySearch, Provider: "opensearch", Version: version.Version}
	}
	return p.Metadata()
}

// ValidateConfig validates generic integration configuration via the manifest.
func ValidateConfig(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
	settings := settingsFromConfig(cfg)
	settings.Normalize()
	return settings.ValidationIssues(cfg.Name)
}
