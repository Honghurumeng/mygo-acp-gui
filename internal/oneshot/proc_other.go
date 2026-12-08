//go:build !unix && !windows

package oneshot

import "os/exec"

// Retain CommandContext's direct-process Kill on other platforms. WaitDelay
// still bounds the exec-managed I/O pipes, without process-tree guarantees.
func configureProcess(cmd *exec.Cmd) {}

func cleanupProcess(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
