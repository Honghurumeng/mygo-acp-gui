//go:build unix

package oneshot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type descendantRun struct {
	result Result
	err    error
}

func TestRunResultStdoutOnlyDescendantBoundsDeadline(t *testing.T) {
	result, err := runWithStdoutDescendant(t, time.Second, true, false)
	if err == nil || !strings.Contains(err.Error(), "timed out after 1s") {
		t.Fatalf("result = %+v, err = %v, want timeout", result, err)
	}
	if result != (Result{}) {
		t.Fatalf("failed run returned a bookable result: %+v", result)
	}
}

func TestRunResultStdoutOnlyDescendantBoundsCancel(t *testing.T) {
	for _, exitParent := range []bool{false, true} {
		name := "running_parent"
		if exitParent {
			name = "exited_parent"
		}
		t.Run(name, func(t *testing.T) {
			result, err := runWithStdoutDescendant(t, 30*time.Second, exitParent, true)
			if err == nil {
				t.Fatalf("canceled run succeeded: %+v", result)
			}
			if result != (Result{}) {
				t.Fatalf("canceled run returned a bookable result: %+v", result)
			}
		})
	}
}

func TestRunResultStdoutOnlyDescendantBoundsWaitDelay(t *testing.T) {
	result, err := runWithStdoutDescendant(t, 30*time.Second, true, false)
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("result = %+v, err = %v, want ErrWaitDelay", result, err)
	}
	if result != (Result{}) {
		t.Fatalf("incomplete drain returned a bookable result: %+v", result)
	}
}

// runWithStdoutDescendant leaves a child holding only stdout, not stdin or
// stderr. A watchdog and independent PID cleanup make even the broken reader
// fail promptly without leaving a runner goroutine or sleep process behind.
func runWithStdoutDescendant(t *testing.T, timeout time.Duration, exitParent, cancelRun bool) (Result, error) {
	t.Helper()
	dir := t.TempDir()
	parentFile := filepath.Join(dir, "parent.pid")
	childFile := filepath.Join(dir, "child.pid")
	ending := "wait"
	if exitParent {
		ending = "exit 0"
	}
	path := writePI(t, `printf '%s\n' "$$" > "$PARENT_PID_FILE"
cat > /dev/null
sleep 60 </dev/null 2>/dev/null &
printf '%s\n' "$!" > "$CHILD_PID_FILE"
`+jsonl(`{"type":"message_end","message":{"role":"assistant","content":"ok","usage":{"totalTokens":12}}}`)+"\n"+ending)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan descendantRun, 1)
	received := false
	parent, child := 0, 0
	t.Cleanup(func() {
		cancel()
		// Read the files again in case setup failed before recording the PIDs
		// in this test. Never use the GUI/test process's inherited group.
		if parent == 0 {
			parent = readTestPID(parentFile)
		}
		if child == 0 {
			child = readTestPID(childFile)
		}
		if testProcessRunning(child) {
			if pgid, err := syscall.Getpgid(child); err == nil && pgid == parent && pgid != syscall.Getpgrp() {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
		if testProcessRunning(parent) {
			_ = syscall.Kill(parent, syscall.SIGKILL)
		}
		if !received {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("RunResult did not exit after test process cleanup")
			}
		}
		requireTestProcessStopped(t, child)
		requireTestProcessStopped(t, parent)
	})
	start := time.Now()
	go func() {
		result, err := RunResult(ctx, Request{
			Path: path, Prompt: "hi", Timeout: timeout,
			Env: append(os.Environ(), "PARENT_PID_FILE="+parentFile, "CHILD_PID_FILE="+childFile),
		})
		done <- descendantRun{result: result, err: err}
	}()
	parent = waitTestPID(t, parentFile)
	child = waitTestPID(t, childFile)
	if pgid, err := syscall.Getpgid(child); err != nil || pgid != parent || pgid == syscall.Getpgrp() {
		t.Fatalf("descendant group = %d, parent = %d, test group = %d, err = %v", pgid, parent, syscall.Getpgrp(), err)
	}
	if !testProcessRunning(child) {
		t.Fatal("descendant was not alive to hold stdout")
	}
	if exitParent {
		// In the cancel case, explicitly exercise cancellation after the direct
		// parent has exited, not just cancellation while it is still running.
		requireTestProcessStopped(t, parent)
	}
	if cancelRun {
		cancel()
		start = time.Now()
	}
	var run descendantRun
	select {
	case run = <-done:
		received = true
	case <-time.After(waitDelay + 2*time.Second):
		t.Fatal("stdout-only descendant kept RunResult blocked beyond the drain bound")
	}
	t.Logf("RunResult returned in %s: %v", time.Since(start), run.err)
	// Verify production cleanup before the test's fallback cleanup can mask a
	// leaked descendant. Linux zombies are stopped, even if PID 1 reaps slowly.
	requireTestProcessStopped(t, child)
	requireTestProcessStopped(t, parent)
	return run.result, run.err
}

func readTestPID(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if pid <= 0 {
		return 0
	}
	return pid
}

func waitTestPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if pid := readTestPID(path); pid > 0 {
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no PID in %s", path)
	return 0
}

func testProcessRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if runtime.GOOS == "linux" {
		// In containers, PID 1 may not promptly reap orphaned descendants.
		// A zombie has exited and holds no descriptors; it is not a leaked job.
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err == nil {
			end := bytes.LastIndexByte(stat, ')')
			if end >= 0 && len(stat) > end+2 && (stat[end+2] == 'Z' || stat[end+2] == 'X') {
				return false
			}
		}
	}
	return true
}

func requireTestProcessStopped(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !testProcessRunning(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %d is still running", pid)
}
