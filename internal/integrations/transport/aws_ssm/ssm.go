package awsssm

import (
	"context"
	"fmt"
	"strconv"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	ssm "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssm"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
)

func init() {
	registry.RegisterTunnel(&registry.TunnelPlugin{
		Name:   "aws_ssm",
		Active: func(p registry.TunnelProfile) bool { return p.Target != "" },
		Ensure: ensure,
	})
	registry.RegisterTransport(&registry.TransportPlugin{
		Name:     "aws_ssm",
		Validate: validateTransport,
		Open:     openTransport,
	})
}

func validateTransport(spec registry.TransportSpec) error {
	if registry.StringOption(spec.Options, "target") == "" {
		return fmt.Errorf("SSM transport target is required")
	}
	return nil
}

func openTransport(ctx context.Context, spec registry.TransportSpec, run registry.TunnelRunner) (registry.Endpoint, error) {
	params, _ := spec.Options["parameters"].(map[string]any)
	tp := registry.TunnelProfile{
		AWSProfile:   registry.StringOption(spec.Options, "aws_profile"),
		AWSRegion:    registry.StringOption(spec.Options, "aws_region"),
		Target:       registry.StringOption(spec.Options, "target"),
		DocumentName: registry.StringOption(spec.Options, "document_name"),
		Parameters:   params,
	}
	port, stop, done, err := ssm.NewManager(run).EnsureWatch(ctx, tp, 0)
	if err != nil {
		return registry.Endpoint{}, err
	}
	remotePort, _ := strconv.Atoi(ssmparams.Scalar(params, ssmparams.RemotePortParameter))
	return registry.Endpoint{
		Network:    "tcp",
		Host:       "127.0.0.1",
		Port:       port,
		ServerName: ssmparams.Scalar(params, ssmparams.RemoteHostParameter),
		RemoteHost: ssmparams.Scalar(params, ssmparams.RemoteHostParameter),
		RemotePort: remotePort,
		Stop:       stop,
		Done:       done,
	}, nil
}

func ensure(ctx context.Context, p registry.TunnelProfile, fixedConnPort int, run registry.TunnelRunner) (int, func() error, error) {
	return ssm.NewManager(run).Ensure(ctx, p, fixedConnPort)
}
