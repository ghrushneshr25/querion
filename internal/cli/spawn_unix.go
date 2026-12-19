//go:build unix

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func spawn(cmd *exec.Cmd) error {
	home, _ := os.UserHomeDir()
	logPath := filepath.Join(home, ".querion", "server.log")
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600); err == nil {
		cmd.Stdout = f
		cmd.Stderr = f
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
