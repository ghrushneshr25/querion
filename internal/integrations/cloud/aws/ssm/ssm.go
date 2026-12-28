package ssm

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
	"github.com/ghrushneshr25/nexus"
)

// Runner starts SSM port-forward sessions (overridable in tests).
type Runner = registry.TunnelRunner

func RunnerContract() nexus.Contract[Runner] {
	return nexus.ContractOf[Runner]()
}

func init() {
	nexus.MustDeclare(func() Runner {
		return AWSCLI{}
	})
}

type AWSCLI struct{}

func (AWSCLI) Start(ctx context.Context, p registry.TunnelProfile) (int, func() error, error) {
	port, stop, _, err := AWSCLI{}.StartWatch(ctx, p)
	return port, stop, err
}

func (AWSCLI) StartWatch(ctx context.Context, p registry.TunnelProfile) (int, func() error, <-chan struct{}, error) {
	document := p.DocumentName
	if document == "" {
		document = ssmparams.DefaultDocument
	}
	params := copyParameters(p.Parameters)
	localPortStr := ssmparams.Scalar(params, ssmparams.LocalPortParameter)
	if localPortStr == "" {
		return 0, nil, nil, fmt.Errorf("localPortNumber must be set before starting SSM session")
	}
	localPort, err := strconv.Atoi(localPortStr)
	if err != nil || localPort <= 0 || localPort > 65535 {
		return 0, nil, nil, fmt.Errorf("invalid localPortNumber %q", localPortStr)
	}
	if !PortAvailable(localPort) {
		return 0, nil, nil, fmt.Errorf("local port %d is already in use; refusing to start tunnel", localPort)
	}
	paramJSON, err := json.Marshal(params)
	if err != nil {
		return 0, nil, nil, err
	}

	args := []string{
		"ssm", "start-session",
		"--target", p.Target,
		"--document-name", document,
		"--parameters", string(paramJSON),
		"--profile", p.AWSProfile,
	}
	if p.AWSRegion != "" {
		args = append(args, "--region", p.AWSRegion)
	}

	cmd := exec.CommandContext(ctx, "aws", args...)
	configureProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	// Ask the AWS CLI/plugin to shut down cleanly so it can close the SSM
	// session instead of leaving it active until the service idle timeout.
	cmd.Cancel = func() error { return terminateProcessTree(cmd) }
	var stdout, stderr syncBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return 0, nil, nil, fmt.Errorf("start aws ssm: %w: %s", err, processOutput(&stdout, &stderr))
	}

	wait := &processWait{done: make(chan struct{})}
	go func() {
		wait.err = cmd.Wait()
		close(wait.done)
	}()

	var stopOnce sync.Once
	stop := func() error {
		if cmd.Process == nil {
			return nil
		}
		stopOnce.Do(func() {
			select {
			case <-wait.done:
			default:
				_ = terminateProcessTree(cmd)
				select {
				case <-wait.done:
				case <-time.After(3 * time.Second):
					_ = killProcessTree(cmd)
					select {
					case <-wait.done:
					case <-time.After(2 * time.Second):
					}
				}
			}
			// Killing the local CLI/plugin does not close the SSM session on
			// the service side; terminate it explicitly so repeated tests do
			// not accumulate stale Active sessions.
			if sessionID := parseSessionID(stdout.String() + "\n" + stderr.String()); sessionID != "" {
				terminateSession(sessionID, p.AWSProfile, p.AWSRegion)
			}
		})
		return nil
	}

	if err := waitForListen(ctx, localPort, readinessTimeout(), &stdout, &stderr, wait); err != nil {
		_ = stop()
		return 0, nil, nil, err
	}

	return localPort, stop, wait.done, nil
}

type processWait struct {
	done chan struct{}
	err  error
}

const maxCapturedOutput = 64 << 10

// syncBuffer lets exec.Cmd write while readiness polling reads process output.
// It retains only the most recent maxCapturedOutput bytes so long-lived
// tunnels cannot grow memory without bound.
type syncBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if n >= maxCapturedOutput {
		b.buf = append(b.buf[:0], p[n-maxCapturedOutput:]...)
		return n, nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > maxCapturedOutput {
		excess := len(b.buf) - maxCapturedOutput
		copy(b.buf, b.buf[excess:])
		b.buf = b.buf[:maxCapturedOutput]
	}
	return n, nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func readinessTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("QUERION_SSM_READY_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return 60 * time.Second
}

func waitForListen(ctx context.Context, port int, timeout time.Duration, stdout, stderr *syncBuffer, wait *processWait) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-wait.done:
			status := "exited"
			if wait.err != nil {
				status = wait.err.Error()
			}
			return fmt.Errorf("aws ssm %s before forwarding on port %d: %s", status, port, processOutput(stdout, stderr))
		default:
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("timeout waiting for SSM forward on port %d after %s: %s", port, timeout.Round(time.Second), processOutput(stdout, stderr))
}

func parseSessionID(output string) string {
	const marker = "SessionId:"
	for _, line := range strings.Split(output, "\n") {
		idx := strings.Index(line, marker)
		if idx < 0 {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(line[idx+len(marker):]))
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

func terminateSession(sessionID, profile, region string) {
	if sessionID == "" {
		return
	}
	args := []string{"ssm", "terminate-session", "--session-id", sessionID}
	if profile != "" {
		args = append(args, "--profile", profile)
	}
	if region != "" {
		args = append(args, "--region", region)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "aws", args...).Run()
}

func processOutput(stdout, stderr interface{ String() string }) string {
	out := strings.TrimSpace(stderr.String() + "\n" + stdout.String())
	if out == "" {
		return "no output from aws ssm/session-manager-plugin"
	}
	const max = 4000
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

func copyParameters(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type Manager struct {
	runner Runner
}

func NewManager(runner Runner) *Manager {
	if runner == nil {
		if resolved, err := nexus.Get(RunnerContract); err == nil && resolved != nil {
			runner = resolved
		} else {
			runner = AWSCLI{}
		}
	}
	return &Manager{runner: runner}
}

func (m *Manager) Ensure(ctx context.Context, p registry.TunnelProfile, fixedConnPort int) (int, func() error, error) {
	port, stop, _, err := m.EnsureWatch(ctx, p, fixedConnPort)
	return port, stop, err
}

// EnsureWatch starts a tunnel and returns a channel that closes when the
// tunnel process exits (when the runner supports liveness reporting).
func (m *Manager) EnsureWatch(ctx context.Context, p registry.TunnelProfile, fixedConnPort int) (int, func() error, <-chan struct{}, error) {
	params := copyParameters(p.Parameters)
	if fixedConnPort != 0 {
		ssmparams.SetScalar(params, ssmparams.LocalPortParameter, strconv.Itoa(fixedConnPort))
	}
	if ssmparams.Scalar(params, ssmparams.LocalPortParameter) == "" {
		ephemeral, err := AllocateLocalPort()
		if err != nil {
			return 0, nil, nil, err
		}
		ssmparams.SetScalar(params, ssmparams.LocalPortParameter, strconv.Itoa(ephemeral))
	}

	p.Parameters = params
	var port int
	var stop func() error
	var done <-chan struct{}
	var err error
	if watched, ok := m.runner.(registry.WatchedTunnelRunner); ok {
		port, stop, done, err = watched.StartWatch(ctx, p)
	} else {
		port, stop, err = m.runner.Start(ctx, p)
	}
	if err != nil {
		return 0, nil, nil, err
	}
	if fixedConnPort != 0 {
		port = fixedConnPort
	}
	return port, stop, done, nil
}
