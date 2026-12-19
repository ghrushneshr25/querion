package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/edition"
	"github.com/ghrushneshr25/querion/internal/hostutil"
	"github.com/ghrushneshr25/querion/internal/server"
	"github.com/ghrushneshr25/querion/internal/store"
)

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
		return descriptor{}, fmt.Errorf("%w: %w", errDaemonNotRunning, err)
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

var errDaemonNotRunning = errors.New("daemon is not running")

func isLoopbackHost(host string) bool { return hostutil.IsLoopbackHost(host) }

func isDaemonAbsent(err error) bool { return errors.Is(err, errDaemonNotRunning) }

func daemonClient(ctx context.Context) (*control.Client, error) {
	d, err := readDescriptor()
	if err != nil {
		return nil, err
	}
	token, err := resolveDaemonAdminToken()
	if err != nil {
		return nil, err
	}
	cl := control.New(d.URL, token)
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
		if isDaemonAbsent(err) {
			return nil, nil
		}
		return nil, err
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
	if edition.IsCommercial() {
		if _, err := resolveDaemonAdminToken(); err != nil {
			return nil, err
		}
	}
	if cl, err := daemonClient(ctx); err == nil {
		return cl, nil
	} else if ExitCode(err) == ExitVersion {
		_ = shutdownOldDaemon(ctx)
		time.Sleep(500 * time.Millisecond)
	}
	if st, closeStore, err := openStore(); err == nil {
		if snap, loadErr := st.Load(); loadErr == nil {
			if err := server.PreflightEnv(snap.Config); err != nil {
				closeStore()
				return nil, err
			}
		}
		closeStore()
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
	return nil, fmt.Errorf("daemon did not become ready; check ~/.querion/server.log and key file permissions")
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
	token, err := resolveDaemonAdminToken()
	if err != nil {
		return err
	}
	cl := control.New(d.URL, token)
	if nonce, err := cl.Health(ctx); err != nil || nonce != d.Nonce {
		return fmt.Errorf("old daemon is not reachable")
	}
	return cl.Shutdown(ctx)
}
