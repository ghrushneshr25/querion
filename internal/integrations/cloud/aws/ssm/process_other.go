//go:build !unix

package ssm

import "os/exec"

func configureProcess(*exec.Cmd) {}

func killProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func terminateProcessTree(cmd *exec.Cmd) error {
	return killProcessTree(cmd)
}
