package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The graph spans all refs, but its branch total only counts HEAD's full
// ancestry, including merged commits and commits beyond the loaded page.
func TestLoadHistoryCountsCurrentBranchCommits(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	check := func(want, graph int) {
		t.Helper()
		state, err := LoadHistory(ctx, dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		if state.BranchCommitCount != want {
			t.Errorf("branch commit count = %d, want %d", state.BranchCommitCount, want)
		}
		if len(state.Commits) != graph {
			t.Errorf("graph page = %d commits, want %d", len(state.Commits), graph)
		}
	}

	check(0, 0)
	runTestGit(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	check(1, 1)
	runTestGit(t, dir, "branch", "feature")
	runTestGit(t, dir, "commit", "-q", "--allow-empty", "-m", "main work")
	check(2, 1)

	runTestGit(t, dir, "checkout", "-q", "feature")
	runTestGit(t, dir, "commit", "-q", "--allow-empty", "-m", "feature work")
	check(2, 1) // main work is visible in --all, but is not in this branch.
	state, err := LoadHistory(ctx, dir, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Commits) != 3 || state.BranchCommitCount != 2 {
		t.Fatalf("all refs = %d commits, branch count = %d; want 3 and 2",
			len(state.Commits), state.BranchCommitCount)
	}

	runTestGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge main", "master")
	check(4, 1) // Both parents' histories and the merge itself count once.
	runTestGit(t, dir, "checkout", "-q", "--detach", "HEAD~1")
	check(2, 1) // A detached HEAD counts its own reachable history too.
	runTestGit(t, dir, "checkout", "-q", "--orphan", "empty")
	check(0, 0) // Other refs must not make an unborn branch look non-empty.

	// The Files panel's cheaper read does not request a graph count.
	state, err = LoadStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.BranchCommitCount != -1 {
		t.Errorf("status-only count = %d, want unavailable", state.BranchCommitCount)
	}
}

func TestLoadHistoryKeepsGraphWhenCommitCountFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs a POSIX shell")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	realGit, err = filepath.Abs(realGit)
	if err != nil {
		t.Fatal(err)
	}
	dir := initRepo(t)
	runTestGit(t, dir, "commit", "-q", "--allow-empty", "-m", "base")

	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = rev-list ] && [ \"$2\" = --count ]; then\n  echo 'count unavailable' >&2\n  exit 1\nfi\nexec %q \"$@\"\n", realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	state, err := LoadHistory(context.Background(), dir, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	if state.BranchCommitCount != -1 || len(state.Commits) != 1 || !state.HasCommits {
		t.Errorf("count failure lost the graph: count %d, commits %d, hasCommits %v",
			state.BranchCommitCount, len(state.Commits), state.HasCommits)
	}
}
