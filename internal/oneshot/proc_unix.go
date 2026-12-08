//go:build unix

package oneshot

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureProcess(cmd *exec.Cmd) {
	// Setpgid with Pgid == 0 creates a group whose ID is the child's PID.
	// Never signal the inherited group: that could include the GUI itself.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killProcessGroup(cmd.Process) }
}

func cleanupProcess(cmd *exec.Cmd) {
	// The group can outlive its leader. Signal it even after Wait has reaped
	// the parent, including when it exited successfully without cancellation.
	_ = killProcessGroup(cmd.Process)
}

func killProcessGroup(process *os.Process) error {
	if process == nil || process.Pid <= 0 {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(-process.Pid, syscall.SIGKILL); err != nil {
		// Keep CommandContext's direct-process fallback if the process moved
		// out of its original group, or the group has already disappeared.
		if errors.Is(err, syscall.ESRCH) {
			return process.Kill()
		}
		_ = process.Kill()
		return err
	}
	return nil
}
