package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/spf13/cobra"
)

func (r *root) connectionsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "connections", Short: "Manage connection profiles"}
	cmd.AddCommand(r.connectionsListCmd(), r.connectionsShowCmd(), r.connectionsAddCmd(), r.connectionsEditCmd(), r.connectionsRemoveCmd(), r.connectionsTestCmd())
	return cmd
}

func (r *root) connectionsListCmd() *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List connection profiles", RunE: func(cmd *cobra.Command, args []string) error {
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
	} else if !isDaemonAbsent(err) {
		return nil, false, err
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
		} else if !isDaemonAbsent(err) {
			return err
		}
		st, closeStore, err := openStore()
		if err != nil {
			return err
		}
		defer closeStore()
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
