//go:build windows

package oneshot

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
	cmd.Cancel = func() error {
		// Best-effort tree cleanup while the parent still exists. Do not let
		// taskkill itself make cancellation unbounded; fall back to Kill.
		ctx, cancel := context.WithTimeout(context.Background(), waitDelay)
		defer cancel()
		kill := exec.CommandContext(ctx, "taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		kill.WaitDelay = waitDelay
		if err := kill.Run(); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}

func cleanupProcess(cmd *exec.Cmd) {
	// Wait has already reaped the parent. taskkill cannot reliably find its
	// orphans now, and targeting that PID could hit a reused process ID.
	// WaitDelay still bounds inherited pipes; a Windows Job Object would be
	// needed to guarantee cleanup of descendants after a normal parent exit.
	_ = cmd.Process.Kill()
}
