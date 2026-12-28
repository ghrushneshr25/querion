package ssm

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
)

type stubRunner struct {
	listeners []net.Listener
}

func (s *stubRunner) Start(_ context.Context, p registry.TunnelProfile) (int, func() error, error) {
	portStr := ssmparams.Scalar(p.Parameters, ssmparams.LocalPortParameter)
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return 0, nil, fmt.Errorf("invalid localPortNumber %q", portStr)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return 0, nil, err
	}
	s.listeners = append(s.listeners, ln)
	return port, ln.Close, nil
}

type watchStubRunner struct {
	stubRunner
	done chan struct{}
}

func (s *watchStubRunner) StartWatch(ctx context.Context, p registry.TunnelProfile) (int, func() error, <-chan struct{}, error) {
	port, stop, err := s.stubRunner.Start(ctx, p)
	if err != nil {
		return 0, nil, nil, err
	}
	s.done = make(chan struct{})
	return port, stop, s.done, nil
}

func TestManagerEnsureWatchReturnsLivenessChannel(t *testing.T) {
	run := &watchStubRunner{}
	port, stop, done, err := NewManager(run).EnsureWatch(context.Background(), registry.TunnelProfile{
		ProfileName: "profile-watch",
		AWSProfile:  "aws-profile",
		AWSRegion:   "us-east-1",
		Target:      "i-abc",
		Parameters: map[string]interface{}{
			"host":       []string{"db.example.com"},
			"portNumber": []string{"5432"},
		},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stop() }()
	if port <= 0 || done == nil {
		t.Fatalf("port=%d done=%v", port, done)
	}
	close(run.done)
	select {
	case <-done:
	default:
		t.Fatal("done channel was not closed")
	}
}

func TestManagerAllocatesDistinctPorts(t *testing.T) {
	run := &stubRunner{}
	mgr := NewManager(run)
	ctx := context.Background()
	var stops []func() error
	ports := make([]int, 0, 2)
	for i := 0; i < 2; i++ {
		port, stop, err := mgr.Ensure(ctx, registry.TunnelProfile{
			ProfileName: fmt.Sprintf("profile-%d", i),
			AWSProfile:  "aws-profile",
			AWSRegion:   "us-east-1",
			Target:      "i-abc",
			Parameters: map[string]interface{}{
				"host":       []string{"db.example.com"},
				"portNumber": []string{"5432"},
			},
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		stops = append(stops, stop)
		ports = append(ports, port)
	}
	defer func() {
		for _, stop := range stops {
			_ = stop()
		}
	}()
	for _, port := range ports {
		if port <= 0 || port > 65535 {
			t.Fatalf("invalid port: %v", ports)
		}
	}
	if ports[0] == ports[1] {
		t.Fatalf("expected distinct ports, got %d twice", ports[0])
	}
}

func TestReadinessTimeout(t *testing.T) {
	t.Setenv("QUERION_SSM_READY_TIMEOUT", "")
	if got := readinessTimeout(); got != 60*time.Second {
		t.Fatalf("default timeout = %s", got)
	}
	t.Setenv("QUERION_SSM_READY_TIMEOUT", "45s")
	if got := readinessTimeout(); got != 45*time.Second {
		t.Fatalf("configured timeout = %s", got)
	}
	t.Setenv("QUERION_SSM_READY_TIMEOUT", "not-a-duration")
	if got := readinessTimeout(); got != 60*time.Second {
		t.Fatalf("invalid timeout = %s", got)
	}
}

func TestParseSessionID(t *testing.T) {
	out := "Starting session with SessionId: grathod@ghrushneshr25.ai-abc123\nPort 54321 opened for sessionId grathod@ghrushneshr25.ai-abc123.\n"
	if got := parseSessionID(out); got != "grathod@ghrushneshr25.ai-abc123" {
		t.Fatalf("parseSessionID = %q", got)
	}
	if got := parseSessionID("Starting session...\nWaiting for connections...\n"); got != "" {
		t.Fatalf("parseSessionID without id = %q", got)
	}
}

func TestProcessOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if got := processOutput(&stdout, &stderr); !strings.Contains(got, "no output") {
		t.Fatalf("empty output = %q", got)
	}
	stderr.WriteString("plugin failed")
	if got := processOutput(&stdout, &stderr); got != "plugin failed" {
		t.Fatalf("stderr output = %q", got)
	}
}

func TestSyncBufferRetainsOnlyTail(t *testing.T) {
	var b syncBuffer
	chunk := strings.Repeat("a", maxCapturedOutput)
	_, _ = b.Write([]byte(chunk))
	_, _ = b.Write([]byte("marker"))
	got := b.String()
	if len(got) != maxCapturedOutput {
		t.Fatalf("captured length = %d, want %d", len(got), maxCapturedOutput)
	}
	if !strings.HasSuffix(got, "marker") {
		t.Fatalf("tail was not retained: suffix=%q", got[len(got)-20:])
	}
	// A single write larger than the cap keeps only its final bytes.
	var large syncBuffer
	huge := strings.Repeat("x", maxCapturedOutput*2) + "END"
	_, _ = large.Write([]byte(huge))
	if got := large.String(); len(got) != maxCapturedOutput || !strings.HasSuffix(got, "END") {
		t.Fatalf("large write captured len=%d suffix=%q", len(got), got[len(got)-5:])
	}
}

func TestWaitForListenReadsOutputSafelyWhileWriterRuns(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	var stdout, stderr syncBuffer
	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = stdout.Write([]byte("starting session-manager-plugin\n"))
				_, _ = stderr.Write([]byte("retrying forward\n"))
			}
		}
	}()
	err = waitForListen(context.Background(), port, 250*time.Millisecond, &stdout, &stderr, &processWait{done: make(chan struct{})})
	close(stop)
	<-writerDone
	if err == nil || !strings.Contains(err.Error(), "timeout waiting") {
		t.Fatalf("err = %v, want timeout", err)
	}
}

func TestAWSCLIStartRefusesBoundPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	_, _, err = AWSCLI{}.Start(context.Background(), registry.TunnelProfile{
		AWSProfile: "aws-profile",
		Target:     "i-abc",
		Parameters: map[string]interface{}{
			ssmparams.LocalPortParameter: []string{strconv.Itoa(port)},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("got %v, want already-in-use error", err)
	}
}
