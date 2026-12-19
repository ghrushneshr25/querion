package main

import (
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/cli"
	"github.com/ghrushneshr25/querion/internal/edition"
	"github.com/ghrushneshr25/querion/internal/logbook"
)

func main() {
	// Personal edition keeps daemon/bridge tokens in a 0600 local file under
	// ~/.querion. Encryption keys are also stored in 0600 local files.
	if edition.Current() == edition.Personal && os.Getenv("QUERION_TOKEN_STORE") == "" && os.Getenv("QUERION_EDITION") == "" {
		_ = os.Setenv("QUERION_EDITION", string(edition.Personal))
	}
	var book *logbook.Logger
	if home, err := os.UserHomeDir(); err == nil {
		if opened, err := logbook.Open(filepath.Join(home, ".querion")); err == nil {
			book = opened
			defer book.Close()
		}
	}
	root := cli.NewRoot(os.Stdout, os.Stderr, os.Stdin)
	if err := root.Execute(); err != nil {
		if book != nil {
			book.Errorf("cli", "%v", err)
		}
		fmt.Fprintf(os.Stderr, "querion: %v\n", err)
		os.Exit(cli.ExitCode(err))
	}
}
