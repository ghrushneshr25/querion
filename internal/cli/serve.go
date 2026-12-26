package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/edition"
	"github.com/ghrushneshr25/querion/internal/hostutil"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/ghrushneshr25/querion/internal/mcp"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func (r *root) serveCmd() *cobra.Command {
	var httpMode, stdioMode, uiMode bool
	var host string
	var port int
	cmd := &cobra.Command{Use: "serve", Short: "Run the MCP server", RunE: func(cmd *cobra.Command, args []string) error {
		if stdioMode && (httpMode || uiMode) {
			return fmt.Errorf("--stdio cannot be combined with --http or --ui")
		}
		if uiMode {
			httpMode = true
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if stdioMode {
			return runStdio(ctx)
		}
		if !httpMode {
			return fmt.Errorf("choose --http or --stdio (use --ui to enable the web dashboard)")
		}
		addr := net.JoinHostPort(host, fmt.Sprint(port))
		opts, cleanup, err := buildServerOptions(ctx, addr, uiMode)
		if err != nil {
			return err
		}
		defer cleanup()
		d, err := server.New(opts)
		if err != nil {
			return describeStartError(err, addr)
		}
		if uiMode {
			r.printUIBanner(d)
		}
		return d.Run(ctx)
	}}
	cmd.Flags().BoolVar(&httpMode, "http", false, "run the loopback HTTP daemon")
	cmd.Flags().BoolVar(&stdioMode, "stdio", false, "run the standalone stdio server")
	cmd.Flags().BoolVar(&uiMode, "ui", false, "serve the embedded web dashboard on the HTTP listener")
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "HTTP bind host (localhost, loopback, 0.0.0.0, or ::)")
	cmd.Flags().IntVar(&port, "port", 7777, "HTTP port; 0 chooses an ephemeral port")
	return cmd
}

func runStdio(ctx context.Context) error {
	if edition.IsCommercial() {
		cfg, err := platform.LoadConfig()
		if err != nil {
			return err
		}
		app, err := platform.NewApp(ctx, cfg, nil)
		if err != nil {
			return err
		}
		defer app.Close()
		raw, err := resolveMCPCredential("serve --stdio")
		if err != nil {
			return err
		}
		actor, err := app.AuthenticateBearer(ctx, raw)
		if err != nil {
			return fmt.Errorf("invalid credentials: %w", err)
		}
		snap, err := app.Connections.Load()
		if err != nil {
			return err
		}
		if err := server.PreflightEnv(snap.Config); err != nil {
			return err
		}
		ctx = app.EnrichContext(ctx, actor, uuid.Nil)
		ctx = platform.WithProtocol(ctx, "mcp")
		manager := db.NewManagerFromConfig(snap.Config, nil, nil)
		defer manager.Close()
		osManager := opensearch.NewManager(app.Connections)
		defer osManager.Close()
		return mcp.Run(ctx, manager, osManager)
	}
	st, closeStore, err := store.OpenPersonal(store.FileKeyProvider{})
	if err != nil {
		return err
	}
	defer closeStore()
	snap, err := st.Load()
	if err != nil {
		return err
	}
	if snap.State == "absent" {
		snap, err = st.Save(store.Update{Mutate: func(c *config.Config) error { return nil }})
		if err != nil {
			return err
		}
	}
	if err := server.PreflightEnv(snap.Config); err != nil {
		return err
	}
	manager := db.NewManagerFromConfig(snap.Config, nil, nil)
	defer manager.Close()
	osManager := opensearch.NewManager(st)
	defer osManager.Close()
	return mcp.Run(ctx, manager, osManager)
}

func (r *root) uiCmd() *cobra.Command {
	var host string
	var port int
	var noOpen bool
	cmd := &cobra.Command{Use: "ui", Short: "Run the daemon with the local web UI", RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if _, err := daemonClient(ctx); err == nil {
			return fmt.Errorf("a querion daemon is already running; stop it with `querion stop` before starting the web UI")
		}
		addr := net.JoinHostPort(host, fmt.Sprint(port))
		opts, cleanup, err := buildServerOptions(ctx, addr, true)
		if err != nil {
			return err
		}
		defer cleanup()
		d, err := server.New(opts)
		if err != nil {
			return describeStartError(err, addr)
		}
		url := r.printUIBanner(d)
		if !noOpen {
			openBrowser(url)
		}
		return d.Run(ctx)
	}}
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "bind host (localhost, loopback, 0.0.0.0, or ::)")
	cmd.Flags().IntVar(&port, "port", 8080, "HTTP port; 0 chooses an ephemeral port")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open the browser")
	return cmd
}

func buildServerOptions(ctx context.Context, addr string, ui bool) (server.Options, func(), error) {
	if edition.IsCommercial() {
		cfg, err := platform.LoadConfig()
		if err != nil {
			return server.Options{}, nil, err
		}
		app, err := platform.NewApp(ctx, cfg, nil)
		if err != nil {
			return server.Options{}, nil, err
		}
		return server.Options{Addr: addr, UI: ui, Platform: app, Store: app.Connections}, func() { app.Close() }, nil
	}
	st, closeStore, err := store.OpenPersonal(store.FileKeyProvider{})
	if err != nil {
		return server.Options{}, nil, err
	}
	return server.Options{
		Addr: addr, UI: ui, Store: st, PersonalAuth: edition.PersonalAuthMode(), PersonalAuthFile: edition.PersonalAuthFile(),
	}, closeStore, nil
}

func (r *root) printUIBanner(d *server.Daemon) string {
	base := d.UIBaseURL()
	if base == "" {
		base = "http://" + net.JoinHostPort(hostutil.PublicHost(d.BindHost()), fmt.Sprint(d.Port()))
	}
	loginURL := base + "/login"
	if token := d.UILoginToken(); token != "" && !d.PersonalUI() {
		loginURL = base + "/login?token=" + token
	}
	fmt.Fprintf(r.stdout, "Listening on %s\nWeb UI: %s\n", d.ListenerAddr(), loginURL)
	if d.BindHost() == "0.0.0.0" || d.BindHost() == "::" {
		fmt.Fprintln(r.stderr, "warning: the web UI and control API are exposed on all interfaces; keep the login URL private")
	}
	return loginURL
}

func describeStartError(err error, addr string) error {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "address already in use") || strings.Contains(msg, "only one usage of each socket address") {
		return fmt.Errorf("cannot listen on %s: address already in use; choose another port with --port or stop the process using it", addr)
	}
	if strings.Contains(msg, "another querion daemon is running") {
		return fmt.Errorf("cannot start querion on %s: %w (stop it with `querion stop` or inspect it with `querion status`)", addr, err)
	}
	return fmt.Errorf("cannot start querion on %s: %w", addr, err)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func (r *root) connectCmd() *cobra.Command {
	return &cobra.Command{Use: "connect", Short: "Bridge stdio MCP to the running daemon", RunE: func(cmd *cobra.Command, args []string) error {
		return runBridge(cmd.Context())
	}}
}
