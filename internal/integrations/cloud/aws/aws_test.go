package aws

import (
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestAWSIntegrationRegistration(t *testing.T) {
	provider, ok := registry.Integration(IntegrationID)
	if !ok {
		t.Fatal("aws integration not registered")
	}
	meta := provider.Metadata()
	if meta.Category != models.CategoryCloud || meta.Provider != "aws" {
		t.Fatalf("metadata = %+v", meta)
	}
	if meta.SupportsConnections {
		t.Fatalf("aws is a supporting cloud provider, not a connection engine: %+v", meta)
	}
	if caps := registry.IntegrationCapabilities(IntegrationID); len(caps) != 3 {
		t.Fatalf("capabilities = %+v", caps)
	}
}
