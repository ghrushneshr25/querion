package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/mcp"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
	"github.com/ghrushneshr25/querion/internal/tui"
	"github.com/ghrushneshr25/querion/internal/version"
	"github.com/spf13/cobra"
)

type root struct {
	stdout io.Writer
	stderr io.Writer
	stdin  io.Reader
	reader *bufio.Reader
	json   bool
}

func NewRoot(stdout, stderr io.Writer, stdin io.Reader) *cobra.Command {
	r := &root{stdout: stdout, stderr: stderr, stdin: stdin, reader: bufio.NewReader(stdin)}
	cmd := &cobra.Command{
		Use:           "querion",
		Short:         "PostgreSQL connection manager, TUI, and MCP server",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !isTerminal() {
				return fmt.Errorf("no terminal; use `querion connect` for MCP stdio or `querion serve --stdio`")
			}
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			st, err := openStore()
			if err != nil {
				return err
			}
			cl, daemonErr := ensureDaemon(ctx)
			return tui.Run(ctx, tui.Options{
				Store:     st,
				Backend:   cl,
				Version:   version.Version,
				DaemonErr: daemonErr,
			})
		},
	}
	cmd.PersistentFlags().BoolVar(&r.json, "json", false, "emit machine-readable JSON")
	cmd.AddCommand(
		r.serveCmd(),
		r.importCmd(),
		r.statusCmd(),
		r.endpointCmd(),
		r.connectionsCmd(),
		r.refreshCmd(),
		r.stopCmd(),
		r.tokenCmd(),
		r.storeCmd(),
		r.connectCmd(),
		r.uiCmd(),
		&cobra.Command{Use: "version", Short: "Print the version", Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(r.stdout, version.Version)
		}},
	)
	return cmd
}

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
		d, err := server.New(server.Options{Addr: addr, UI: uiMode})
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
	path, err := store.DefaultPath()
	if err != nil {
		return err
	}
	st := store.New(path, store.KeychainProvider{})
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
	return mcp.Run(ctx, manager)
}

func (r *root) statusCmd() *cobra.Command {
	return &cobra.Command{Use: "status", Short: "Show daemon and store status", RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cl, err := daemonClient(ctx)
		if err != nil {
			return err
		}
		st, err := cl.Status(ctx)
		if err != nil {
			return err
		}
		if r.json {
			return writeJSON(r.stdout, st)
		}
		fmt.Fprintf(r.stdout, "version: %s\ncontrol api: %d\nurl: %s\ngeneration: %d\nstore: %s (%s)\npid: %d\n", st.Version, st.ControlAPIVersion, st.URL, st.Generation, st.StoreState, st.Encryption, st.PID)
		if st.LastReloadError != "" {
			fmt.Fprintf(r.stdout, "last reload: %s\n", st.LastReloadError)
		}
		return nil
	}}
}

func (r *root) endpointCmd() *cobra.Command {
	return &cobra.Command{Use: "endpoint", Short: "Print the MCP endpoint", RunE: func(cmd *cobra.Command, args []string) error {
		d, err := readDescriptor()
		if err != nil {
			return err
		}
		out := map[string]any{"url": d.URL + "/mcp", "transport": "streamable-http", "auth": "bearer"}
		if r.json {
			return writeJSON(r.stdout, out)
		}
		fmt.Fprintf(r.stdout, "%s (streamable-http, bearer)\n", out["url"])
		return nil
	}}
}

func (r *root) connectionsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "connections", Short: "Manage connection profiles"}
	cmd.AddCommand(r.connectionsListCmd(), r.connectionsShowCmd(), r.connectionsAddCmd(), r.connectionsEditCmd(), r.connectionsRemoveCmd(), r.connectionsTestCmd())
	return cmd
}

func (r *root) connectionsListCmd() *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List connection profiles", RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Load()
		if err != nil {
			return err
		}
		type row struct {
			ID                 string `json:"id"`
			Name               string `json:"name"`
			Engine             string `json:"engine"`
			Database           string `json:"database"`
			AllowWrites        bool   `json:"allow_writes"`
			MaxRows            int    `json:"max_rows"`
			SSLMode            string `json:"sslmode"`
			CredentialProvider string `json:"credential_provider"`
			HasInlinePassword  bool   `json:"has_inline_password"`
			Fingerprint        string `json:"fingerprint"`
		}
		out := make([]row, 0, len(snap.Config.Profiles))
		for _, p := range snap.Config.Profiles {
			fp, _ := store.Fingerprint(&p)
			out = append(out, row{p.ID, p.Name, p.EngineName(), p.Connection.Database, p.AllowWrites, p.MaxRows, p.Connection.SSLMode, p.Credentials.Provider, store.HasInlineSecret(p), fp})
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"connections": out, "state": snap.State, "revision": snap.Revision})
		}
		for _, x := range out {
			fmt.Fprintf(r.stdout, "%-32s %-20s %-10s %-20s writes=%-5v max_rows=%-5d ssl=%-10s inline_password=%v\n", x.ID, x.Name, x.Engine, x.Database, x.AllowWrites, x.MaxRows, x.SSLMode, x.HasInlinePassword)
		}
		return nil
	}}
}

func (r *root) connectionsShowCmd() *cobra.Command {
	return &cobra.Command{Use: "show <name>", Short: "Show a connection", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Load()
		if err != nil {
			return err
		}
		p, ok := snap.Config.ProfileByName(args[0])
		if !ok {
			return fmt.Errorf("unknown profile %q", args[0])
		}
		out := map[string]any{
			"id": p.ID, "name": p.Name, "engine": p.EngineName(), "host": p.Connection.Host, "port": p.Connection.Port,
			"database": p.Connection.Database, "user": p.Connection.User, "sslmode": p.Connection.SSLMode,
			"allow_writes": p.AllowWrites, "max_rows": p.MaxRows,
			"credential_provider": p.Credentials.Provider, "has_inline_password": store.HasInlineSecret(*p),
			"aws": p.AWS != nil,
		}
		if r.json {
			return writeJSON(r.stdout, out)
		}
		return writeJSON(r.stdout, out)
	}}
}

func (r *root) connectionsAddCmd() *cobra.Command {
	var name, host, database, user, passwordEnv, sslmode, fromJSON string
	var port, maxRows int
	var allowWrites, skipTest bool
	cmd := &cobra.Command{Use: "add", Short: "Add a connection", RunE: func(cmd *cobra.Command, args []string) error {
		var p config.Profile
		if fromJSON != "" {
			raw, err := readFileOrStdin(fromJSON, r.stdin)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(raw, &p); err != nil {
				return err
			}
			if p.ID != "" {
				return fmt.Errorf("connection id is assigned by the store; omit it")
			}
			if store.HasInlineSecret(p) {
				ok, err := r.confirmInline(p.Name)
				if err != nil || !ok {
					return fmt.Errorf("inline plaintext requires an interactive per-profile confirmation")
				}
			}
		} else {
			if name == "" || database == "" {
				return fmt.Errorf("--name and --database are required")
			}
			p = config.Profile{
				Name:        name,
				Connection:  config.Connection{Host: host, Port: port, Database: database, User: user, SSLMode: sslmode},
				Credentials: config.Credentials{Provider: "inline"},
				AllowWrites: allowWrites,
				MaxRows:     maxRows,
			}
			if passwordEnv != "" {
				p.Credentials.Password = "${" + passwordEnv + "}"
			}
		}
		if skipTest {
			fmt.Fprintln(r.stderr, "connection validation skipped")
		} else if res, local, err := r.validateDraft(cmd.Context(), p); err != nil {
			return err
		} else if local {
			fmt.Fprintf(r.stderr, "connection validated locally (non-authoritative) (%dms)\n", res.LatencyMS)
		} else {
			fmt.Fprintf(r.stderr, "connection validated (%dms)\n", res.LatencyMS)
		}
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
			if _, exists := c.ProfileByName(p.Name); exists {
				return fmt.Errorf("connection %q already exists", p.Name)
			}
			c.Profiles = append(c.Profiles, p)
			return nil
		}})
		if err != nil {
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("saved, but daemon apply failed: %w", err)
		}
		return r.printSaved(snap)
	}}
	cmd.Flags().StringVar(&name, "name", "", "connection name")
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "database host")
	cmd.Flags().IntVar(&port, "port", 5432, "database port")
	cmd.Flags().StringVar(&database, "database", "", "database name")
	cmd.Flags().StringVar(&user, "user", "", "database user")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "environment variable containing the password")
	cmd.Flags().StringVar(&sslmode, "sslmode", "verify-full", "PostgreSQL sslmode; use require or disable to skip certificate validation")
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "allow DML")
	cmd.Flags().IntVar(&maxRows, "max-rows", 1000, "row cap")
	cmd.Flags().StringVar(&fromJSON, "from-json", "", "read a full profile JSON from a file or -")
	cmd.Flags().BoolVar(&skipTest, "skip-test", false, "save without validating the connection")
	return cmd
}

func (r *root) connectionsEditCmd() *cobra.Command {
	var host, database, user, passwordEnv, sslmode, fromJSON string
	var port, maxRows int
	var allowWrites bool
	cmd := &cobra.Command{Use: "edit <name>", Short: "Edit a connection", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Load()
		if err != nil {
			return err
		}
		base, ok := snap.Config.ProfileByName(args[0])
		if !ok {
			return fmt.Errorf("unknown profile %q", args[0])
		}
		fp, err := store.Fingerprint(base)
		if err != nil {
			return err
		}
		draft := *base
		if fromJSON != "" {
			raw, err := readFileOrStdin(fromJSON, r.stdin)
			if err != nil {
				return err
			}
			var next config.Profile
			if err := json.Unmarshal(raw, &next); err != nil {
				return err
			}
			if next.Name != "" && next.Name != args[0] {
				return fmt.Errorf("--from-json connection name %q does not match %q", next.Name, args[0])
			}
			if next.ID != "" && next.ID != base.ID {
				return fmt.Errorf("--from-json connection id is immutable; omit it or use %q", base.ID)
			}
			next.ID = base.ID
			next.Name = args[0]
			draft = next
		} else {
			if cmd.Flags().Changed("host") {
				draft.Connection.Host = host
			}
			if cmd.Flags().Changed("port") {
				draft.Connection.Port = port
			}
			if cmd.Flags().Changed("database") {
				draft.Connection.Database = database
			}
			if cmd.Flags().Changed("user") {
				draft.Connection.User = user
			}
			if cmd.Flags().Changed("sslmode") {
				draft.Connection.SSLMode = sslmode
			}
			if cmd.Flags().Changed("allow-writes") {
				draft.AllowWrites = allowWrites
			}
			if cmd.Flags().Changed("max-rows") {
				draft.MaxRows = maxRows
			}
			if cmd.Flags().Changed("password-env") {
				draft.Credentials.Provider = "inline"
				if passwordEnv == "" {
					draft.Credentials.Password = ""
				} else if strings.HasPrefix(passwordEnv, "${") {
					draft.Credentials.Password = passwordEnv
				} else {
					draft.Credentials.Password = "${" + passwordEnv + "}"
				}
			}
		}
		if store.HasInlineSecret(draft) {
			ok, err := r.confirmInline(draft.Name)
			if err != nil || !ok {
				return fmt.Errorf("inline plaintext requires an interactive per-profile confirmation")
			}
		}
		next, err := st.Save(store.Update{
			ExpectedRevision: snap.Revision,
			Profile:          args[0],
			BaseFingerprint:  fp,
			Base:             base,
			Draft:            &draft,
			Mutate: func(c *config.Config) error {
				for i := range c.Profiles {
					if c.Profiles[i].Name == args[0] {
						c.Profiles[i] = draft
						return nil
					}
				}
				return fmt.Errorf("unknown profile %q", args[0])
			},
		})
		if err != nil {
			if conflict := new(store.Conflict); errors.As(err, &conflict) {
				return describeConflict(conflict)
			}
			return err
		}
		if err := r.applySnapshot(cmd.Context(), next); err != nil {
			return fmt.Errorf("saved, but daemon apply failed: %w", err)
		}
		return r.printSaved(next)
	}}
	cmd.Flags().StringVar(&host, "host", "", "database host")
	cmd.Flags().IntVar(&port, "port", 0, "database port")
	cmd.Flags().StringVar(&database, "database", "", "database name")
	cmd.Flags().StringVar(&user, "user", "", "database user")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "environment variable containing the password; empty clears it")
	cmd.Flags().StringVar(&sslmode, "sslmode", "", "PostgreSQL sslmode")
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "allow DML")
	cmd.Flags().IntVar(&maxRows, "max-rows", 0, "row cap")
	cmd.Flags().StringVar(&fromJSON, "from-json", "", "read a full replacement profile JSON from a file or -")
	return cmd
}

func describeConflict(c *store.Conflict) error {
	var b strings.Builder
	fmt.Fprintf(&b, "conflict: %s changed since it was loaded", c.Profile)
	if len(c.Fields) > 0 {
		b.WriteString(" (")
		keys := make([]string, 0, len(c.Fields))
		for k := range c.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(k)
		}
		b.WriteString(")")
	}
	return &cliError{code: 7, err: errors.New(b.String())}
}

func (r *root) connectionsRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{Use: "remove <name>", Short: "Remove a connection", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !yes && !isTerminal() {
			return fmt.Errorf("refusing to remove without --yes in a non-interactive session")
		}
		if !yes {
			ok, err := r.confirm("Remove connection " + args[0] + "? [y/N] ")
			if err != nil || !ok {
				return err
			}
		}
		st, err := openStore()
		if err != nil {
			return err
		}
		current, err := st.Load()
		if err != nil {
			return err
		}
		base, ok := current.Config.ProfileByName(args[0])
		if !ok {
			return fmt.Errorf("unknown profile %q", args[0])
		}
		fp, err := store.Fingerprint(base)
		if err != nil {
			return err
		}
		snap, err := st.Save(store.Update{
			ExpectedRevision: current.Revision,
			Profile:          args[0],
			BaseFingerprint:  fp,
			Base:             base,
			Mutate: func(c *config.Config) error {
				var kept []config.Profile
				for _, p := range c.Profiles {
					if p.Name != args[0] {
						kept = append(kept, p)
					}
				}
				if len(kept) == len(c.Profiles) {
					return fmt.Errorf("unknown profile %q", args[0])
				}
				c.Profiles = kept
				return nil
			},
		})
		if err != nil {
			if conflict := new(store.Conflict); errors.As(err, &conflict) {
				return describeConflict(conflict)
			}
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("saved, but daemon apply failed: %w", err)
		}
		return r.printSaved(snap)
	}}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the removal prompt")
	return cmd
}

func (r *root) validateDraft(ctx context.Context, p config.Profile) (*control.TestResult, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	if cl, err := daemonClient(ctx); err == nil {
		res, err := cl.Test(ctx, control.TestRequest{Name: p.Name, Draft: &p})
		if err != nil {
			return nil, false, err
		}
		if !res.OK {
			return res, false, &cliError{code: exitCodeForKind(res.ErrorKind), err: fmt.Errorf("%s", res.Error)}
		}
		return res, false, nil
	}
	start := time.Now()
	if err := db.TestProfile(ctx, p, nil, nil); err != nil {
		return nil, true, fmt.Errorf("local test (non-authoritative): %w", err)
	}
	return &control.TestResult{Name: p.Name, Draft: true, OK: true, LatencyMS: time.Since(start).Milliseconds()}, true, nil
}

func (r *root) connectionsTestCmd() *cobra.Command {
	return &cobra.Command{Use: "test <name>", Short: "Test a connection", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		if cl, err := daemonClient(ctx); err == nil {
			res, err := cl.Test(ctx, control.TestRequest{Name: args[0]})
			if err != nil {
				return err
			}
			if r.json {
				return writeJSON(r.stdout, res)
			}
			fmt.Fprintf(r.stdout, "ok=%v latency=%dms\n", res.OK, res.LatencyMS)
			if !res.OK {
				return &cliError{code: exitCodeForKind(res.ErrorKind), err: fmt.Errorf("%s", res.Error)}
			}
			return nil
		}
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Load()
		if err != nil {
			return err
		}
		p, ok := snap.Config.ProfileByName(args[0])
		if !ok {
			return fmt.Errorf("unknown profile %q", args[0])
		}
		if err := db.TestProfile(ctx, *p, nil, nil); err != nil {
			return fmt.Errorf("local test (non-authoritative): %w", err)
		}
		fmt.Fprintln(r.stdout, "local test (non-authoritative): ok")
		return nil
	}}
}

func (r *root) importCmd() *cobra.Command {
	var merge, replace bool
	cmd := &cobra.Command{Use: "import <legacy-config>", Short: "Import a legacy profiles config", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if merge && replace {
			return &cliError{code: ExitUsage, err: fmt.Errorf("--merge and --replace are mutually exclusive")}
		}
		legacy, err := config.Load(args[0])
		if err != nil {
			return err
		}
		for _, p := range legacy.Profiles {
			if store.HasInlineSecret(p) {
				ok, err := r.confirmInline(p.Name)
				if err != nil || !ok {
					return fmt.Errorf("inline plaintext requires an interactive per-profile confirmation")
				}
			}
		}
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Import(args[0], merge, replace)
		if err != nil {
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("imported, but daemon apply failed: %w", err)
		}
		return r.printSaved(snap)
	}}
	cmd.Flags().BoolVar(&merge, "merge", false, "add only absent connections")
	cmd.Flags().BoolVar(&replace, "replace", false, "replace and back up the current store")
	return cmd
}

func (r *root) refreshCmd() *cobra.Command {
	var confirm bool
	cmd := &cobra.Command{Use: "refresh", Short: "Preview or apply the store to the daemon", RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cl, err := ensureDaemon(ctx)
		if err != nil {
			return err
		}
		preview, err := cl.Preview(ctx)
		if err != nil {
			return err
		}
		if r.json {
			if err := writeJSON(r.stdout, preview); err != nil {
				return err
			}
		} else {
			printDiff(r.stdout, preview)
		}
		if !confirm {
			return nil
		}
		if preview.Diff.SecurityRelevant && isTerminal() {
			fmt.Fprint(r.stderr, "Security-relevant change. Type apply to reload: ")
			line, err := r.reader.ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if strings.TrimSpace(line) != "apply" {
				return fmt.Errorf("reload cancelled")
			}
		}
		applied, err := cl.Apply(ctx, preview.StoreRevision, preview.ContentHash)
		if err != nil {
			return err
		}
		if r.json {
			return writeJSON(r.stdout, applied)
		}
		fmt.Fprintf(r.stdout, "applied generation=%d\n", applied.Generation)
		return nil
	}}
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the preview")
	return cmd
}

func printDiff(w io.Writer, preview *control.ReloadPreview) {
	d := preview.Diff
	if len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0 {
		fmt.Fprintf(w, "generation=%d revision=%s no changes\n", preview.Generation, preview.StoreRevision)
		return
	}
	fmt.Fprintf(w, "generation=%d revision=%s\n", preview.Generation, preview.StoreRevision)
	if len(d.Added) > 0 {
		fmt.Fprintf(w, "  added: %s\n", strings.Join(d.Added, ", "))
	}
	if len(d.Removed) > 0 {
		fmt.Fprintf(w, "  removed: %s\n", strings.Join(d.Removed, ", "))
	}
	if len(d.Changed) > 0 {
		fmt.Fprintf(w, "  changed: %s\n", strings.Join(d.Changed, ", "))
	}
	if d.SecurityRelevant {
		fmt.Fprintf(w, "  security-relevant: %s\n", strings.Join(d.SecurityDetail, ", "))
	}
}

func (r *root) stopCmd() *cobra.Command {
	return &cobra.Command{Use: "stop", Short: "Stop the daemon", RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return shutdownOldDaemon(ctx)
	}}
}

func (r *root) tokenCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Manage daemon tokens"}
	cmd.AddCommand(&cobra.Command{Use: "rotate", Short: "Rotate MCP and admin tokens", RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if cl, err := daemonClient(ctx); err == nil {
			res, err := cl.RotateTokens(ctx)
			if err != nil {
				return err
			}
			if r.json {
				return writeJSON(r.stdout, res)
			}
			fmt.Fprintf(r.stdout, "token generation %s\n", res.TokenGeneration)
			return nil
		}
		tk, err := tokens.Rotate()
		if err != nil {
			return err
		}
		fmt.Fprintf(r.stdout, "token generation %s\n", tk.Generation)
		return nil
	}})
	return cmd
}

func (r *root) storeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "store", Short: "Manage the connection store and encryption"}
	cmd.AddCommand(&cobra.Command{Use: "encrypt", Short: "Encrypt the store with a keychain key", RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.EnableEncryption()
		if err != nil {
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("store updated, but daemon apply failed: %w", err)
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"encrypted": snap.Encrypted, "revision": snap.Revision})
		}
		fmt.Fprintln(r.stdout, "store encrypted")
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "decrypt", Short: "Write the store as plaintext at 0600", RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.DisableEncryption()
		if err != nil {
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("store updated, but daemon apply failed: %w", err)
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"encrypted": snap.Encrypted, "revision": snap.Revision})
		}
		fmt.Fprintln(r.stdout, "store decrypted to 0600 plaintext")
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "rekey", Short: "Rotate the store key", RunE: func(cmd *cobra.Command, args []string) error {
		st, err := openStore()
		if err != nil {
			return err
		}
		snap, err := st.Rekey()
		if err != nil {
			return err
		}
		if err := r.applySnapshot(cmd.Context(), snap); err != nil {
			return fmt.Errorf("store updated, but daemon apply failed: %w", err)
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"key_id": snap.KeyID, "revision": snap.Revision, "state": snap.State})
		}
		fmt.Fprintf(r.stdout, "store rekeyed key_id=%s revision=%s\n", snap.KeyID, snap.Revision)
		return nil
	}})
	return cmd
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
		d, err := server.New(server.Options{Addr: addr, UI: true})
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

func (r *root) printUIBanner(d *server.Daemon) string {
	host := d.BindHost()
	switch host {
	case "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	base := "http://" + net.JoinHostPort(host, fmt.Sprint(d.Port()))
	loginURL := base + "/login?token=" + d.UILoginToken()
	fmt.Fprintf(r.stdout, "Listening on %s\n", d.ListenerAddr())
	fmt.Fprintf(r.stdout, "Web UI: %s\n", loginURL)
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

func (r *root) printSaved(snap *store.Snapshot) error {
	if r.json {
		return writeJSON(r.stdout, map[string]any{"state": snap.State, "revision": snap.Revision, "content_hash": snap.ContentHash, "encrypted": snap.Encrypted})
	}
	fmt.Fprintf(r.stdout, "saved state=%s revision=%s encrypted=%v\n", snap.State, snap.Revision, snap.Encrypted)
	return nil
}

func (r *root) confirmInline(name string) (bool, error) {
	if !isTerminal() {
		return false, fmt.Errorf("no terminal for inline plaintext confirmation")
	}
	return r.confirm(fmt.Sprintf("Connection %q contains an inline plaintext password. Store it? [y/N] ", name))
}

func (r *root) confirm(prompt string) (bool, error) {
	fmt.Fprint(r.stderr, prompt)
	line, err := r.reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes", nil
}

func openStore() (*store.Store, error) {
	path, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	return store.New(path, store.KeychainProvider{}), nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func readFileOrStdin(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func isTerminal() bool {
	in, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	out, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return in.Mode()&os.ModeCharDevice != 0 && out.Mode()&os.ModeCharDevice != 0
}

type descriptor struct {
	Version           string    `json:"version"`
	ControlAPIVersion int       `json:"control_api_version"`
	PID               int       `json:"pid"`
	Instance          string    `json:"instance"`
	Nonce             string    `json:"nonce"`
	URL               string    `json:"url"`
	Port              int       `json:"port"`
	TokenGeneration   string    `json:"token_generation"`
	StartedAt         time.Time `json:"started_at"`
}

func readDescriptor() (descriptor, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return descriptor{}, err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".querion", "server.json"))
	if err != nil {
		return descriptor{}, fmt.Errorf("daemon is not running: %w", err)
	}
	var d descriptor
	if err := json.Unmarshal(raw, &d); err != nil {
		return descriptor{}, err
	}
	if d.URL == "" || d.Nonce == "" {
		return descriptor{}, fmt.Errorf("invalid daemon descriptor")
	}
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "http" || u.Port() != fmt.Sprint(d.Port) || !isLoopbackHost(u.Hostname()) {
		return descriptor{}, fmt.Errorf("refusing a descriptor that does not point at loopback")
	}
	return d, nil
}

func isLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

func daemonClient(ctx context.Context) (*control.Client, error) {
	d, err := readDescriptor()
	if err != nil {
		return nil, err
	}
	tk, err := tokens.Load()
	if err != nil {
		return nil, err
	}
	cl := control.New(d.URL, tk.Admin)
	nonce, err := cl.Health(ctx)
	if err != nil {
		return nil, fmt.Errorf("daemon is not healthy: %w", err)
	}
	if nonce != d.Nonce {
		return nil, fmt.Errorf("daemon identity mismatch")
	}
	st, err := cl.Status(ctx)
	if err != nil {
		return nil, err
	}
	if st.ControlAPIVersion != control.APIVersion {
		return nil, &cliError{code: ExitVersion, err: fmt.Errorf("daemon control API version %d does not match %d; run `querion stop`", st.ControlAPIVersion, control.APIVersion)}
	}
	return cl, nil
}

func (r *root) applySnapshotIfDaemon(ctx context.Context, snap *store.Snapshot) (*control.ReloadApply, error) {
	if snap == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl, err := daemonClient(ctx)
	if err != nil {
		return nil, nil
	}
	applied, err := cl.Apply(ctx, snap.Revision, snap.ContentHash)
	if err != nil {
		return nil, err
	}
	return applied, nil
}

func (r *root) applySnapshot(ctx context.Context, snap *store.Snapshot) error {
	applied, err := r.applySnapshotIfDaemon(ctx, snap)
	if err != nil {
		return err
	}
	if applied != nil {
		fmt.Fprintf(r.stderr, "applied generation=%d\n", applied.Generation)
	}
	return nil
}

func ensureDaemon(ctx context.Context) (*control.Client, error) {
	if cl, err := daemonClient(ctx); err == nil {
		return cl, nil
	} else if ExitCode(err) == ExitVersion {
		_ = shutdownOldDaemon(ctx)
		time.Sleep(500 * time.Millisecond)
	}
	if st, err := openStore(); err == nil {
		if snap, err := st.Load(); err == nil {
			if err := server.PreflightEnv(snap.Config); err != nil {
				return nil, err
			}
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := spawnDetached(exe, "serve", "--http", "--port", "0"); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if cl, err := daemonClient(ctx); err == nil {
			return cl, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("daemon did not become ready; check ~/.querion/server.log and keychain access")
}

func spawnDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	return spawn(cmd)
}

func shutdownOldDaemon(ctx context.Context) error {
	d, err := readDescriptor()
	if err != nil {
		return err
	}
	tk, err := tokens.Load()
	if err != nil {
		return err
	}
	cl := control.New(d.URL, tk.Admin)
	if nonce, err := cl.Health(ctx); err != nil || nonce != d.Nonce {
		return fmt.Errorf("old daemon is not reachable")
	}
	return cl.Shutdown(ctx)
}
