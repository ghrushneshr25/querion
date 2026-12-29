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
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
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
			Endpoint           string `json:"endpoint,omitempty"`
			DeploymentType     string `json:"deployment_type,omitempty"`
			AuthType           string `json:"auth_type,omitempty"`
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
			out = append(out, row{
				ID: p.ID, Name: p.Name, Engine: p.EngineName(), Database: p.Connection.Database,
				Endpoint: p.Connection.Endpoint, DeploymentType: p.Connection.DeploymentType, AuthType: p.Connection.AuthType,
				AllowWrites: p.AllowWrites, MaxRows: p.MaxRows, SSLMode: p.Connection.SSLMode,
				CredentialProvider: p.Credentials.Provider, HasInlinePassword: store.HasInlineSecret(p), Fingerprint: fp,
			})
		}
		if r.json {
			return writeJSON(r.stdout, map[string]any{"connections": out, "state": snap.State, "revision": snap.Revision})
		}
		for _, x := range out {
			target := x.Database
			if x.Engine == config.EngineOpenSearch {
				target = x.Endpoint
			}
			fmt.Fprintf(r.stdout, "%-32s %-20s %-10s %-30s allow_writes=%-5v max_rows=%-5d ssl=%-10s inline_secret=%v\n", x.ID, x.Name, x.Engine, target, x.AllowWrites, x.MaxRows, x.SSLMode, x.HasInlinePassword)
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
		if p.IsOpenSearch() {
			out["endpoint"] = p.Connection.Endpoint
			out["deployment_type"] = p.Connection.DeploymentType
			out["auth_type"] = p.Connection.AuthType
			out["request_timeout_seconds"] = p.Connection.RequestTimeoutSeconds
			out["connection_timeout_seconds"] = p.Connection.ConnectionTimeoutSeconds
			out["tls_insecure_skip_verify"] = p.Connection.TLSInsecureSkipVerify
		}
		if r.json {
			return writeJSON(r.stdout, out)
		}
		return writeJSON(r.stdout, out)
	}}
}

func (r *root) connectionsAddCmd() *cobra.Command {
	var name, host, database, user, passwordEnv, sslmode, fromJSON string
	var engine, endpoint, deploymentType, authType, apiKeyEnv, awsProfile, awsRegion string
	var port, maxRows, requestTimeout, connectionTimeout int
	var allowWrites, skipTest, tlsInsecureSkipVerify bool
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
		} else if engine == config.EngineOpenSearch {
			if name == "" || endpoint == "" {
				return fmt.Errorf("--name and --endpoint are required for OpenSearch connections")
			}
			p = config.Profile{
				Name: name,
				Connection: config.Connection{
					Engine:                   config.EngineOpenSearch,
					Endpoint:                 endpoint,
					DeploymentType:           deploymentType,
					AuthType:                 authType,
					User:                     user,
					RequestTimeoutSeconds:    requestTimeout,
					ConnectionTimeoutSeconds: connectionTimeout,
					TLSInsecureSkipVerify:    tlsInsecureSkipVerify,
				},
				Credentials: config.Credentials{Provider: "inline"},
				AllowWrites: allowWrites,
				MaxRows:     maxRows,
			}
			switch authType {
			case config.AuthTypeBasic:
				if passwordEnv == "" {
					return fmt.Errorf("--password-env is required for OpenSearch basic authentication")
				}
				p.Credentials.Password = envRef(passwordEnv)
			case config.AuthTypeAPIKey:
				if apiKeyEnv == "" {
					return fmt.Errorf("--api-key-env is required for OpenSearch API key authentication")
				}
				p.Credentials.APIKey = envRef(apiKeyEnv)
			case config.AuthTypeSigV4:
				p.AWS = &config.AWSConfig{Profile: awsProfile, Region: awsRegion}
				p.Credentials.Region = awsRegion
				p.Credentials.Profile = awsProfile
			}
		} else {
			if name == "" || database == "" {
				return fmt.Errorf("--name and --database are required")
			}
			if engine == config.EngineClickHouse && !cmd.Flags().Changed("port") {
				port = 9000
			}
			if engine == config.EngineMySQL && !cmd.Flags().Changed("port") {
				port = 3306
			}
			p = config.Profile{
				Name:        name,
				Connection:  config.Connection{Engine: engine, Host: host, Port: port, Database: database, User: user, SSLMode: sslmode},
				Credentials: config.Credentials{Provider: "inline"},
				AllowWrites: allowWrites,
				MaxRows:     maxRows,
			}
			if passwordEnv != "" {
				p.Credentials.Password = envRef(passwordEnv)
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
	cmd.Flags().IntVar(&port, "port", 5432, "database port (default 5432; 3306 for mysql; 9000 for clickhouse)")
	cmd.Flags().StringVar(&database, "database", "", "database name")
	cmd.Flags().StringVar(&user, "user", "", "database user")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "environment variable containing the password")
	cmd.Flags().StringVar(&sslmode, "sslmode", "verify-full", "PostgreSQL/MySQL/ClickHouse sslmode; use require or disable to skip certificate validation")
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "allow DML")
	cmd.Flags().IntVar(&maxRows, "max-rows", 1000, "row cap")
	cmd.Flags().StringVar(&fromJSON, "from-json", "", "read a full profile JSON from a file or -")
	cmd.Flags().BoolVar(&skipTest, "skip-test", false, "save without validating the connection")
	cmd.Flags().StringVar(&engine, "engine", "postgres", "connection engine: postgres, mysql, clickhouse, or opensearch")
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "OpenSearch endpoint URL")
	cmd.Flags().StringVar(&deploymentType, "deployment-type", config.DeploymentSelfManaged, "OpenSearch deployment type: self_managed, aws_service, or aws_serverless")
	cmd.Flags().StringVar(&authType, "auth-type", config.AuthTypeNone, "OpenSearch authentication type: none, basic, api_key, or aws_sigv4")
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", "environment variable containing the OpenSearch API key")
	cmd.Flags().StringVar(&awsProfile, "aws-profile", "", "AWS shared profile for SigV4")
	cmd.Flags().StringVar(&awsRegion, "aws-region", "", "AWS region for SigV4")
	cmd.Flags().IntVar(&requestTimeout, "request-timeout", 30, "request timeout in seconds")
	cmd.Flags().IntVar(&connectionTimeout, "connection-timeout", 10, "connection timeout in seconds")
	cmd.Flags().BoolVar(&tlsInsecureSkipVerify, "tls-insecure-skip-verify", false, "skip OpenSearch TLS certificate verification")
	return cmd
}

func envRef(value string) string {
	if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
		return value
	}
	return "${" + value + "}"
}

func (r *root) connectionsEditCmd() *cobra.Command {
	var host, database, user, passwordEnv, sslmode, fromJSON string
	var endpoint, deploymentType, authType, apiKeyEnv, awsProfile, awsRegion string
	var port, maxRows, requestTimeout, connectionTimeout int
	var allowWrites, tlsInsecureSkipVerify bool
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
			if cmd.Flags().Changed("endpoint") {
				draft.Connection.Endpoint = endpoint
			}
			if cmd.Flags().Changed("deployment-type") {
				draft.Connection.DeploymentType = deploymentType
			}
			if cmd.Flags().Changed("auth-type") {
				draft.Connection.AuthType = authType
			}
			if cmd.Flags().Changed("api-key-env") {
				draft.Credentials.Provider = "inline"
				if apiKeyEnv == "" {
					draft.Credentials.APIKey = ""
				} else {
					draft.Credentials.APIKey = envRef(apiKeyEnv)
				}
			}
			if cmd.Flags().Changed("aws-profile") || cmd.Flags().Changed("aws-region") {
				if draft.AWS == nil {
					draft.AWS = &config.AWSConfig{}
				}
				if cmd.Flags().Changed("aws-profile") {
					draft.AWS.Profile = awsProfile
				}
				if cmd.Flags().Changed("aws-region") {
					draft.AWS.Region = awsRegion
				}
			}
			if cmd.Flags().Changed("request-timeout") {
				draft.Connection.RequestTimeoutSeconds = requestTimeout
			}
			if cmd.Flags().Changed("connection-timeout") {
				draft.Connection.ConnectionTimeoutSeconds = connectionTimeout
			}
			if cmd.Flags().Changed("tls-insecure-skip-verify") {
				draft.Connection.TLSInsecureSkipVerify = tlsInsecureSkipVerify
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
	cmd.Flags().StringVar(&sslmode, "sslmode", "", "PostgreSQL/MySQL/ClickHouse sslmode")
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "allow DML/mutations (same as OpenSearch read & write mode)")
	cmd.Flags().IntVar(&maxRows, "max-rows", 0, "row cap")
	cmd.Flags().StringVar(&fromJSON, "from-json", "", "read a full replacement profile JSON from a file or -")
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "OpenSearch endpoint URL")
	cmd.Flags().StringVar(&deploymentType, "deployment-type", "", "OpenSearch deployment type")
	cmd.Flags().StringVar(&authType, "auth-type", "", "OpenSearch authentication type")
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", "environment variable containing the OpenSearch API key")
	cmd.Flags().StringVar(&awsProfile, "aws-profile", "", "AWS shared profile for SigV4")
	cmd.Flags().StringVar(&awsRegion, "aws-region", "", "AWS region for SigV4")
	cmd.Flags().IntVar(&requestTimeout, "request-timeout", 0, "request timeout in seconds")
	cmd.Flags().IntVar(&connectionTimeout, "connection-timeout", 0, "connection timeout in seconds")
	cmd.Flags().BoolVar(&tlsInsecureSkipVerify, "tls-insecure-skip-verify", false, "skip OpenSearch TLS certificate verification")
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
	if p.IsOpenSearch() {
		result, err := opensearch.TestProfile(ctx, p)
		if err != nil {
			return nil, true, fmt.Errorf("local test (non-authoritative): %w", err)
		}
		return &control.TestResult{Name: p.Name, Draft: true, OK: true, LatencyMS: result.LatencyMS}, true, nil
	}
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
		if p.IsOpenSearch() {
			result, err := opensearch.TestProfile(ctx, *p)
			if err != nil {
				return fmt.Errorf("local test (non-authoritative): %w", err)
			}
			if r.json {
				return writeJSON(r.stdout, result)
			}
			fmt.Fprintf(r.stdout, "local test (non-authoritative): ok latency=%dms\n", result.LatencyMS)
			return nil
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
