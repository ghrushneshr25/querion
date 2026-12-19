package awsssm

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestSSMTransportValidation(t *testing.T) {
	if _, err := registry.OpenTransport(context.Background(), registry.TransportSpec{
		Type:    "aws_ssm",
		Options: map[string]any{},
	}, nil); err == nil {
		t.Fatal("missing SSM target should fail validation")
	}
	tunnel := registry.ActiveTunnel(registry.TunnelProfile{Target: "i-1"})
	if tunnel == nil || tunnel.Name != "aws_ssm" {
		t.Fatalf("active tunnel = %+v", tunnel)
	}
}
