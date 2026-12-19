package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/edition"
	"github.com/ghrushneshr25/querion/internal/personal"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
	"github.com/spf13/cobra"
)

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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		} else if edition.IsCommercial() {
			return err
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
	cmd.AddCommand(&cobra.Command{Use: "encrypt", Short: "Encrypt the store with a local key file", RunE: func(cmd *cobra.Command, args []string) error {
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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

func (r *root) migrateCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "migrate", Short: "Manage PostgreSQL schema migrations"}
	cmd.AddCommand(&cobra.Command{Use: "up", Short: "Apply pending platform schema migrations", RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := platform.LoadConfig()
		if err != nil {
			return err
		}
		pool, err := platform.OpenPool(cmd.Context(), cfg)
		if err != nil {
			return err
		}
		defer pool.Close()
		n, err := platform.Migrate(cmd.Context(), pool, true)
		if err != nil {
			return err
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"applied": n})
		}
		fmt.Fprintf(r.stdout, "applied %d migration(s)\n", n)
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "status", Short: "Show platform schema migration status", RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := platform.LoadConfig()
		if err != nil {
			return err
		}
		pool, err := platform.OpenPool(cmd.Context(), cfg)
		if err != nil {
			return err
		}
		defer pool.Close()
		applied, pending, err := platform.MigrationStatus(cmd.Context(), pool)
		if err != nil {
			return err
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"applied": applied, "pending": pending})
		}
		fmt.Fprintf(r.stdout, "applied: %v\npending: %v\n", applied, pending)
		return nil
	}})
	return cmd
}

func (r *root) authCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage authentication credentials"}
	var username, password, email string
	setup := &cobra.Command{Use: "setup", Short: "Create the first admin user (commercial) or personal credentials (personal)", RunE: func(cmd *cobra.Command, args []string) error {
		if username == "" {
			return fmt.Errorf("--username is required")
		}
		if password == "" {
			password = os.Getenv("QUERION_BOOTSTRAP_PASSWORD")
		}
		if password == "" {
			return fmt.Errorf("--password or QUERION_BOOTSTRAP_PASSWORD is required")
		}
		if edition.IsCommercial() {
			cfg, err := platform.LoadConfig()
			if err != nil {
				return err
			}
			app, err := platform.NewApp(cmd.Context(), cfg, nil)
			if err != nil {
				return err
			}
			defer app.Close()
			if _, err := app.BootstrapAdmin(cmd.Context(), username, email, password); err != nil {
				return err
			}
			fmt.Fprintf(r.stdout, "commercial admin %q created\n", username)
			return nil
		}
		file := edition.PersonalAuthFile()
		if err := personal.SetCredentials(file, username, password); err != nil {
			return err
		}
		fmt.Fprintf(r.stdout, "personal credentials stored for %q at %s\n", username, file)
		return nil
	}}
	setup.Flags().StringVar(&username, "username", "", "username")
	setup.Flags().StringVar(&email, "email", "", "email (commercial admin)")
	setup.Flags().StringVar(&password, "password", "", "password (or QUERION_BOOTSTRAP_PASSWORD)")
	cmd.AddCommand(setup)
	return cmd
}

func (r *root) printSaved(snap *store.Snapshot) error {
	if r.json {
		return writeJSON(r.stdout, map[string]any{"state": snap.State, "revision": snap.Revision, "content_hash": snap.ContentHash, "encrypted": snap.Encrypted})
	}
	fmt.Fprintf(r.stdout, "saved state=%s revision=%s encrypted=%v\n", snap.State, snap.Revision, snap.Encrypted)
	return nil
}

func openStore() (store.ConfigStore, func(), error) {
	if edition.IsCommercial() {
		cfg, err := platform.LoadConfig()
		if err != nil {
			return nil, nil, err
		}
		app, err := platform.NewApp(context.Background(), cfg, nil)
		if err != nil {
			return nil, nil, err
		}
		return app.Connections, func() { app.Close() }, nil
	}
	path, err := store.DefaultPath()
	if err != nil {
		return nil, nil, err
	}
	return store.New(path, store.FileKeyProvider{}), func() {}, nil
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
