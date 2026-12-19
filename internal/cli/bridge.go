package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/version"
)

func timeAfter() <-chan time.Time { return time.After(200 * time.Millisecond) }

func executable() (string, error) { return os.Executable() }

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func ensureDaemonHealth(ctx context.Context) error {
	if d, err := readDescriptor(); err == nil {
		cl := control.New(d.URL, "")
		if nonce, err := cl.Health(ctx); err == nil && nonce == d.Nonce {
			return nil
		}
	}
	if st, closeStore, err := openStore(); err == nil {
		if snap, loadErr := st.Load(); loadErr == nil {
			if err := server.PreflightEnv(snap.Config); err != nil {
				closeStore()
				return err
			}
		}
		closeStore()
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := spawnDetached(exe, "serve", "--http", "--port", "0"); err != nil {
		return err
	}
	for i := 0; i < 75; i++ {
		if d, err := readDescriptor(); err == nil {
			cl := control.New(d.URL, "")
			if nonce, err := cl.Health(ctx); err == nil && nonce == d.Nonce {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeAfter():
		}
	}
	return fmt.Errorf("daemon did not become ready")
}

// bridge owns one upstream MCP session. A failed call invalidates the session
// and is returned to the caller unchanged; the next call reconnects. Writes are
// never replayed.
type bridge struct {
	ctx       context.Context
	endpoint  string
	connectMu sync.Mutex
	mu        sync.Mutex
	sess      *sdkmcp.ClientSession
}

func newBridge(ctx context.Context, endpoint string) *bridge {
	return &bridge{ctx: ctx, endpoint: endpoint}
}

func (b *bridge) session() (*sdkmcp.ClientSession, error) {
	b.mu.Lock()
	if b.sess != nil {
		s := b.sess
		b.mu.Unlock()
		return s, nil
	}
	b.mu.Unlock()

	b.connectMu.Lock()
	defer b.connectMu.Unlock()
	b.mu.Lock()
	if b.sess != nil {
		s := b.sess
		b.mu.Unlock()
		return s, nil
	}
	b.mu.Unlock()
	return b.connect()
}

func (b *bridge) connect() (*sdkmcp.ClientSession, error) {
	if err := ensureDaemonHealth(b.ctx); err != nil {
		return nil, err
	}
	d, err := readDescriptor()
	if err != nil {
		return nil, err
	}
	token, err := resolveMCPCredential("querion connect")
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: nil}
	httpClient := &http.Client{
		Transport: bearerTransport{base: transport, token: token},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "querion-bridge", Version: version.Version}, nil)
	sess, err := client.Connect(b.ctx, &sdkmcp.StreamableClientTransport{
		Endpoint: d.URL + "/mcp", HTTPClient: httpClient, MaxRetries: -1,
	}, &sdkmcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		return nil, fmt.Errorf("connect to daemon: %w", err)
	}
	b.mu.Lock()
	old := b.sess
	b.sess = sess
	b.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return sess, nil
}

func (b *bridge) invalidate(sess *sdkmcp.ClientSession) {
	b.mu.Lock()
	if b.sess == sess {
		b.sess = nil
	}
	b.mu.Unlock()
	_ = sess.Close()
}

func (b *bridge) call(ctx context.Context, name string, args any) (*sdkmcp.CallToolResult, error) {
	sess, err := b.session()
	if err != nil {
		return nil, err
	}
	res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		b.invalidate(sess)
		return nil, fmt.Errorf("backend call %q failed; it was not retried: %w", name, err)
	}
	return res, nil
}

func runBridge(ctx context.Context) error {
	if err := ensureDaemonHealth(ctx); err != nil {
		return err
	}
	d, err := readDescriptor()
	if err != nil {
		return err
	}
	b := newBridge(ctx, d.URL)
	sess, err := b.session()
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	// Prove the upstream tool list before publishing the stdio surface.
	if _, err := sess.ListTools(ctx, nil); err != nil {
		return fmt.Errorf("list backend tools: %w", err)
	}

	local := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "querion", Version: version.Version}, nil)
	for tool, err := range sess.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		name := tool.Name
		local.AddTool(tool, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return b.call(ctx, name, req.Params.Arguments)
		})
	}
	return local.Run(ctx, &sdkmcp.StdioTransport{})
}
