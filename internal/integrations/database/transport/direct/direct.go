package direct

import (
	"context"
	"fmt"

	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func init() {
	registry.RegisterTransport(&registry.TransportPlugin{
		Name:     "direct",
		Validate: validate,
		Open:     open,
	})
}

func validate(spec registry.TransportSpec) error {
	if registry.IntOption(spec.Options, "port") < 0 || registry.IntOption(spec.Options, "port") > 65535 {
		return fmt.Errorf("direct transport port must be between 0 and 65535")
	}
	return nil
}

func open(_ context.Context, spec registry.TransportSpec, _ registry.TunnelRunner) (registry.Endpoint, error) {
	host := registry.StringOption(spec.Options, "host")
	if host == "" {
		host = "127.0.0.1"
	}
	port := registry.IntOption(spec.Options, "port")
	return registry.Endpoint{
		Network:    "tcp",
		Host:       host,
		Port:       port,
		RemoteHost: host,
		RemotePort: port,
	}, nil
}
