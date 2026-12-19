package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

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
			st, closeStore, err := openStore()
			if err != nil {
				return err
			}
			defer closeStore()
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
		r.migrateCmd(),
		r.authCmd(),
		r.openSearchCmd(),
		&cobra.Command{Use: "version", Short: "Print the version", Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(r.stdout, version.Version)
		}},
	)
	return cmd
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
