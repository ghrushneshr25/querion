package db

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
)

// watchRunner simulates an SSM tunnel runner whose started tunnel can exit on
// demand. It implements registry.WatchedTunnelRunner.
type watchRunner struct {
	mu    sync.Mutex
	calls int
	stops int
	dones []chan struct{}
	port  int
}

func (r *watchRunner) Start(ctx context.Context, p registry.TunnelProfile) (int, func() error, error) {
	port, stop, _, err := r.StartWatch(ctx, p)
	return port, stop, err
}

func (r *watchRunner) StartWatch(_ context.Context, _ registry.TunnelProfile) (int, func() error, <-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	done := make(chan struct{})
	r.dones = append(r.dones, done)
	port := r.port
	if port == 0 {
		port = 15432
	}
	stop := func() error {
		r.mu.Lock()
		r.stops++
		r.mu.Unlock()
		return nil
	}
	return port, stop, done, nil
}

func (r *watchRunner) closeLatestTunnel() {
	r.mu.Lock()
	ch := r.dones[len(r.dones)-1]
	r.mu.Unlock()
	close(ch)
}

func (r *watchRunner) snapshot() (calls, stops int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, r.stops
}

func ssmFakeConfig(dbname string) *config.Config {
	cfg := fakeConfig(dbname)
	cfg.Profiles[0].AWS = &config.AWSConfig{
		Profile: "aws-profile",
		Region:  "us-east-1",
		SSMTunnel: &config.SSMTunnel{
			Target: "i-test",
			Parameters: map[string]interface{}{
				"host":       []string{"db.internal"},
				"portNumber": []string{"5432"},
			},
		},
	}
	return cfg
}

type contextWatchRunner struct {
	mu    sync.Mutex
	ctx   context.Context
	stops int
	done  chan struct{}
}

func (r *contextWatchRunner) Start(ctx context.Context, p registry.TunnelProfile) (int, func() error, error) {
	port, stop, _, err := r.StartWatch(ctx, p)
	return port, stop, err
}

func (r *contextWatchRunner) StartWatch(ctx context.Context, _ registry.TunnelProfile) (int, func() error, <-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctx = ctx
	r.done = make(chan struct{})
	stop := func() error {
		r.mu.Lock()
		r.stops++
		r.mu.Unlock()
		return nil
	}
	return 15433, stop, r.done, nil
}

func (r *contextWatchRunner) context() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ctx
}

func (r *contextWatchRunner) stopCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stops
}

func TestSSMTunnelContextOutlivesConnectionAttempt(t *testing.T) {
	registerFake()
	run := &contextWatchRunner{}
	m := NewManagerFromConfig(ssmFakeConfig("one"), nil, run)

	reqCtx, cancelReq := context.WithCancel(context.Background())
	sess, release, err := m.Acquire(reqCtx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	if sess == nil {
		t.Fatal("nil session")
	}
	release()
	runCtx := run.context()
	select {
	case <-runCtx.Done():
		t.Fatal("tunnel context canceled when connect attempt returned")
	default:
	}

	// Finishing or canceling the request that established the session must
	// not tear down the long-lived SSM tunnel.
	cancelReq()
	select {
	case <-runCtx.Done():
		t.Fatal("tunnel context canceled when request context ended")
	default:
	}
	if _, release2, err := m.Acquire(context.Background(), "fake"); err != nil {
		t.Fatal(err)
	} else {
		release2()
	}

	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("tunnel context not canceled after manager close")
	}
	if got := run.stopCount(); got == 0 {
		t.Fatal("tunnel stop was not called during manager close")
	}
}

func TestSSMSavedTestReusesExistingSession(t *testing.T) {
	registerFake()
	run := &watchRunner{port: 15434}
	m := NewManagerFromConfig(ssmFakeConfig("one"), nil, run)
	defer m.Close()
	for i := 0; i < 3; i++ {
		if err := m.Test(context.Background(), "fake"); err != nil {
			t.Fatalf("test %d: %v", i, err)
		}
	}
	if calls, _ := run.snapshot(); calls != 1 {
		t.Fatalf("tunnel starts for repeated saved-profile tests = %d, want 1", calls)
	}
}

func TestSSMSingleFlightAndAutomaticRestart(t *testing.T) {
	registerFake()
	run := &watchRunner{}
	m := NewManagerFromConfig(ssmFakeConfig("one"), nil, run)
	defer m.Close()
	ctx := context.Background()
	const workers = 8

	acquireAll := func() ([]*Session, []func()) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		sessions := make([]*Session, workers)
		releases := make([]func(), workers)
		errs := make([]error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				sessions[i], releases[i], errs[i] = m.Acquire(ctx, "fake")
			}(i)
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("worker %d: %v", i, err)
			}
		}
		for i := 1; i < len(sessions); i++ {
			if sessions[i] != sessions[0] {
				t.Fatalf("worker %d got a different session pointer", i)
			}
		}
		return sessions, releases
	}

	sessions, releases := acquireAll()
	for _, release := range releases {
		release()
	}
	if calls, _ := run.snapshot(); calls != 1 {
		t.Fatalf("tunnel starts for %d concurrent requests = %d, want 1", workers, calls)
	}
	original := sessions[0]
	originalDB := original.DB.(*fakeDB)

	// The first SSM tunnel exits while the session is idle. Concurrent
	// requests must create exactly one replacement session.
	run.closeLatestTunnel()
	next, nextReleases := acquireAll()
	for _, release := range nextReleases {
		release()
	}
	if calls, _ := run.snapshot(); calls != 2 {
		t.Fatalf("tunnel starts after exit = %d, want 2", calls)
	}
	if next[0] == original {
		t.Fatal("stale session was reused after the SSM tunnel exited")
	}
	if originalDB.closed.Load() != 1 {
		t.Fatalf("stale database session close count = %d, want 1", originalDB.closed.Load())
	}
}

func TestSSMTunnelExitWhileLeaseHeldWaitsThenReconnects(t *testing.T) {
	registerFake()
	run := &watchRunner{}
	m := NewManagerFromConfig(ssmFakeConfig("one"), nil, run)
	defer m.Close()
	ctx := context.Background()

	first, releaseFirst, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	run.closeLatestTunnel()

	type result struct {
		sess *Session
		err  error
	}
	resultCh := make(chan result, 1)
	go func() {
		sess, release, err := m.Acquire(ctx, "fake")
		if release != nil {
			release()
		}
		resultCh <- result{sess: sess, err: err}
	}()

	select {
	case <-resultCh:
		t.Fatal("Acquire returned before the stale session lease was released")
	case <-time.After(100 * time.Millisecond):
	}
	releaseFirst()

	select {
	case res := <-resultCh:
		if res.err != nil {
			t.Fatalf("reconnect: %v", res.err)
		}
		if res.sess == first {
			t.Fatal("expected a fresh session after release")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Acquire did not return after stale lease release")
	}
	if calls, _ := run.snapshot(); calls != 2 {
		t.Fatalf("tunnel starts = %d, want 2", calls)
	}
}

func TestInvalidateSessionRecreatesOnNextAcquire(t *testing.T) {
	registerFake()
	run := &watchRunner{}
	m := NewManagerFromConfig(ssmFakeConfig("one"), nil, run)
	defer m.Close()
	ctx := context.Background()

	first, release, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	release()
	firstDB := first.DB.(*fakeDB)
	m.Invalidate(first)
	if firstDB.closed.Load() != 1 {
		t.Fatalf("invalidated session close count = %d, want 1", firstDB.closed.Load())
	}
	second, releaseSecond, err := m.Acquire(ctx, "fake")
	if err != nil {
		t.Fatal(err)
	}
	releaseSecond()
	if second == first {
		t.Fatal("invalidated session was reused")
	}
	if calls, _ := run.snapshot(); calls != 2 {
		t.Fatalf("tunnel starts = %d, want 2", calls)
	}
}
