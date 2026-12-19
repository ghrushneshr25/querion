package direct

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestDirectTransportRegistration(t *testing.T) {
	ep, err := registry.OpenTransport(context.Background(), registry.TransportSpec{
		Type:    "direct",
		Options: map[string]any{"host": "db.internal", "port": 5432},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ep.Host != "db.internal" || ep.Port != 5432 || ep.Network != "tcp" {
		t.Fatalf("endpoint = %+v", ep)
	}
	if _, err := registry.OpenTransport(context.Background(), registry.TransportSpec{
		Type: "direct", Options: map[string]any{"port": 70000},
	}, nil); err == nil {
		t.Fatal("invalid port should fail validation")
	}
}
