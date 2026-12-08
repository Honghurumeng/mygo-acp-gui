package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// commitLine builds one line of the unit-separated log.
func commitLine(hash, parents, author, subject, refs string) string {
	return strings.Join([]string{hash, parents, author, subject, refs}, "\x1f")
}

// commitLineAt builds one line of the log with the committer's time.
func commitLineAt(hash, parents, author, subject, refs, when string) string {
	return strings.Join([]string{hash, parents, author, subject, refs, when}, "\x1f")
}

// fakeHash is a 40-character object id ending in n.
func fakeHash(n string) string {
	return strings.Repeat("a", 40-len(n)) + n
}

func TestParseCommitsSkipsNoiseAndFillsSubject(t *testing.T) {
	out := []byte(strings.Join([]string{
		"warning: something on stderr",
		commitLine(fakeHash("1"), fakeHash("2"), "Ana", "first", "HEAD -> main, tag: v1, origin/main"),
		"",
		commitLine(fakeHash("2"), "", "Kai", "", ""),
		commitLine("not-a-hash", "", "Ana", "ignored", ""),
	}, "\n"))

	commits := parseCommits(out)
	if len(commits) != 2 {
		t.Fatalf("commits = %+v", commits)
	}
	if commits[0].Message != "first" || commits[0].Author != "Ana" {
		t.Errorf("first = %+v", commits[0])
	}
	if got := commits[0].Refs; len(got) != 3 || got[0] != "main" || got[1] != "v1" || got[2] != "origin/main" {
		t.Errorf("refs = %q", got)
	}
	if commits[0].Parents[0] != fakeHash("2") {
		t.Errorf("parents = %q", commits[0].Parents)
	}
	if !commits[0].Head {
		t.Error("the decorated commit is not marked as HEAD")
	}
	if commits[1].Head {
		t.Error("a commit without a decoration is marked as HEAD")
	}
	if commits[1].Message != "(no subject)" {
		t.Errorf("empty subject = %q", commits[1].Message)
	}
}

func TestHasHeadRefIgnoresRemoteHead(t *testing.T) {
	for _, raw := range []string{"HEAD -> main", "HEAD", "origin/main, HEAD -> main"} {
		if !hasHeadRef(raw) {
			t.Errorf("hasHeadRef(%q) = false", raw)
		}
	}
	for _, raw := range []string{"", "origin/HEAD -> origin/main", "main, origin/main"} {
		if hasHeadRef(raw) {
			t.Errorf("hasHeadRef(%q) = true", raw)
		}
	}
}

func TestParseCommitsReadsCommitterTime(t *testing.T) {
	when := "2026-11-10T12:34:56+08:00"
	commits := parseCommits([]byte(commitLineAt(fakeHash("1"), "", "Ana", "first", "", when)))
	if len(commits) != 1 {
		t.Fatalf("commits = %+v", commits)
	}
	want, err := time.Parse(time.RFC3339, when)
	if err != nil {
		t.Fatal(err)
	}
	if !commits[0].Time.Equal(want) {
		t.Errorf("time = %v, want %v", commits[0].Time, want)
	}

	// A log without the time field stays usable, as one from an older
	// parser or a test fixture is.
	commits = parseCommits([]byte(commitLine(fakeHash("2"), "", "Kai", "second", "")))
	if len(commits) != 1 || !commits[0].Time.IsZero() {
		t.Errorf("commit without time = %+v", commits)
	}
}

func TestParseRefsDropsDuplicatesAndTargets(t *testing.T) {
	got := parseRefs("HEAD -> main, origin/HEAD -> origin/main, origin/main, main, tag: v1, v1")
	want := []string{"main", "origin/main", "v1"}
	if len(got) != len(want) {
		t.Fatalf("refs = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("refs = %q, want %q", got, want)
		}
	}
}

func TestAssignLanesFollowsMergesAndSortsParentsLast(t *testing.T) {
	a, b, c, d := fakeHash("a"), fakeHash("b"), fakeHash("c"), fakeHash("d")
	commits := []LogCommit{
		{Hash: a, Parents: []string{b, c}},
		{Hash: b, Parents: []string{d}},
		{Hash: c, Parents: []string{d}},
		{Hash: d},
	}
	assignLanes(commits)

	want := []int{0, 0, 1, 0}
	for i, lane := range want {
		if commits[i].Lane != lane {
			t.Fatalf("lane of %s = %d, want %d", commits[i].Hash, commits[i].Lane, lane)
		}
	}
	assertGraphOrder(t, commits)
}

func TestAssignLanesStaysInsideTheBand(t *testing.T) {
	var commits []LogCommit
	for i := 0; i < GraphLanes*2; i++ {
		commits = append(commits, LogCommit{Hash: fakeHash(string(rune('a' + i)))})
	}
	assignLanes(commits)
	for _, c := range commits {
		if c.Lane < 0 || c.Lane >= GraphLanes {
			t.Fatalf("lane of %s = %d", c.Hash, c.Lane)
		}
	}
}

// assertGraphOrder checks what a graph component requires of its input.
func assertGraphOrder(t *testing.T, commits []LogCommit) {
	t.Helper()
	row := map[string]int{}
	for i, c := range commits {
		row[c.Hash] = i
	}
	for i, c := range commits {
		for _, parent := range c.Parents {
			j, ok := row[parent]
			if ok && j <= i {
				t.Fatalf("%s is listed before its parent %s", c.Hash, parent)
			}
		}
	}
}

func TestReadCommitsOrdersMergesAndRefs(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	writeFile(t, dir, "base.txt", "base\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")
	runTestGit(t, dir, "tag", "v1")

	runTestGit(t, dir, "checkout", "-q", "-b", "feature")
	writeFile(t, dir, "feature.txt", "feature\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "feature work")

	runTestGit(t, dir, "checkout", "-q", "master")
	writeFile(t, dir, "main.txt", "main\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "main work")
	runTestGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge feature", "feature")

	commits, _, err := readCommits(ctx, dir, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 4 {
		t.Fatalf("commits = %+v", commits)
	}
	if commits[0].Message != "merge feature" || len(commits[0].Parents) != 2 {
		t.Fatalf("head = %+v", commits[0])
	}
	if !hasRef(commits[0].Refs, "master") {
		t.Errorf("head refs = %q", commits[0].Refs)
	}
	for _, c := range commits {
		if c.Hash == "" || c.Message == "" || c.Time.IsZero() || c.Lane < 0 || c.Lane >= GraphLanes {
			t.Fatalf("commit = %+v", c)
		}
	}
	assertGraphOrder(t, commits)
}

// TestReadCommitsReadsPages keeps one page from standing for the whole
// history: a page says older commits exist, a deeper read returns them, and
// the first page keeps its order and lanes.
func TestReadCommitsReadsPages(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	const total = 5
	for i := 1; i <= total; i++ {
		runTestGit(t, dir, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("commit %d", i))
	}

	first, more, err := readCommits(ctx, dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].Message != "commit 5" || first[1].Message != "commit 4" {
		t.Fatalf("first page = %+v", first)
	}
	if !more {
		t.Fatal("first page does not report older commits")
	}

	all, more, err := readCommits(ctx, dir, total)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != total || more {
		t.Fatalf("full read = %d commits, more = %v", len(all), more)
	}
	for i := range first {
		if all[i].Hash != first[i].Hash || all[i].Lane != first[i].Lane {
			t.Errorf("deeper read changed commit %d: %+v, first page %+v", i, all[i], first[i])
		}
	}
	assertGraphOrder(t, all)

	// LoadHistory carries the same page and its answer into the panel state.
	state, err := LoadHistory(ctx, dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Commits) != 2 || !state.HistoryMore {
		t.Errorf("LoadHistory page = %d commits, more = %v", len(state.Commits), state.HistoryMore)
	}
	if state.BranchCommitCount != total {
		t.Errorf("first page's branch total = %d, want %d", state.BranchCommitCount, total)
	}
	state, err = LoadHistory(ctx, dir, total)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Commits) != total || state.HistoryMore {
		t.Errorf("LoadHistory full = %d commits, more = %v", len(state.Commits), state.HistoryMore)
	}
	if state.BranchCommitCount != total {
		t.Errorf("full history's branch total = %d, want %d", state.BranchCommitCount, total)
	}
}

func hasRef(refs []string, want string) bool {
	for _, ref := range refs {
		if ref == want {
			return true
		}
	}
	return false
}

// TestReadCommitsMarksFetchedNotPulled keeps what a fetch alone brought
// apart from the branch: only a pull makes those commits HEAD's own.
func TestReadCommitsMarksFetchedNotPulled(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	origin := initRepo(t)
	writeFile(t, origin, "a.txt", "one\n")
	runTestGit(t, origin, "add", ".")
	runTestGit(t, origin, "commit", "-q", "-m", "base")
	base := headHash(t, origin)

	clone := filepath.Join(t.TempDir(), "clone")
	runTestGit(t, origin, "clone", "-q", origin, clone)

	writeFile(t, origin, "b.txt", "two\n")
	runTestGit(t, origin, "add", ".")
	runTestGit(t, origin, "commit", "-q", "-m", "remote work")
	tip := headHash(t, origin)
	runTestGit(t, clone, "fetch", "-q", "origin")

	commits, _, err := readCommits(ctx, clone, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	byHash := map[string]LogCommit{}
	for _, commit := range commits {
		byHash[commit.Hash] = commit
	}
	if got := byHash[tip]; !got.Incoming || got.Head {
		t.Errorf("fetched tip = %+v, want incoming and not HEAD", got)
	}
	if got := byHash[base]; got.Incoming || !got.Head {
		t.Errorf("branch tip = %+v, want HEAD and not incoming", got)
	}

	runTestGit(t, clone, "pull", "-q", "--ff-only")
	commits, _, err = readCommits(ctx, clone, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range commits {
		if commit.Incoming {
			t.Errorf("pulled commit %s still marked incoming", commit.Hash)
		}
		if commit.Hash == tip && !commit.Head {
			t.Errorf("pulled tip = %+v, want HEAD", commit)
		}
	}
}

// TestReadCommitsMarksUnpushedCommits keeps what a push would send apart
// from what the upstream has: a commit ahead of the upstream is unpushed
// until the push sends it; a branch with no upstream is measured against the
// remote-tracking refs, and a repository with no remote marks none.
func TestReadCommitsMarksUnpushedCommits(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	origin := initBareRemote(t)
	work := t.TempDir()
	runTestGit(t, work, "init", "-q", "-b", "master")
	runTestGit(t, work, "config", "user.email", "test@example.com")
	runTestGit(t, work, "config", "user.name", "Test User")
	writeFile(t, work, "a.txt", "one\n")
	runTestGit(t, work, "add", ".")
	runTestGit(t, work, "commit", "-q", "-m", "base")
	base := headHash(t, work)
	runTestGit(t, work, "remote", "add", "origin", origin)
	runTestGit(t, work, "push", "-q", "-u", "origin", "master")

	writeFile(t, work, "b.txt", "two\n")
	runTestGit(t, work, "add", ".")
	runTestGit(t, work, "commit", "-q", "-m", "local work")
	tip := headHash(t, work)

	commits, _, err := readCommits(ctx, work, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	byHash := map[string]LogCommit{}
	for _, commit := range commits {
		byHash[commit.Hash] = commit
	}
	if got := byHash[tip]; !got.Unpushed || !got.Head {
		t.Errorf("ahead tip = %+v, want unpushed and HEAD", got)
	}
	if got := byHash[base]; got.Unpushed {
		t.Errorf("pushed base = %+v, want pushed", got)
	}

	runTestGit(t, work, "push", "-q", "origin", "master")
	commits, _, err = readCommits(ctx, work, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range commits {
		if commit.Unpushed {
			t.Errorf("pushed commit %s still marked unpushed", commit.Hash)
		}
	}

	// A branch that was never pushed has no upstream; the remote-tracking
	// refs still tell which of its commits a push would send.
	runTestGit(t, work, "checkout", "-q", "-b", "feature")
	writeFile(t, work, "c.txt", "three\n")
	runTestGit(t, work, "add", ".")
	runTestGit(t, work, "commit", "-q", "-m", "branch work")
	branchTip := headHash(t, work)
	commits, _, err = readCommits(ctx, work, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range commits {
		if want := commit.Hash == branchTip; commit.Unpushed != want {
			t.Errorf("commit %s unpushed = %v, want %v", commit.Hash, commit.Unpushed, want)
		}
	}

	// Nothing to measure against without a remote: a local repository
	// keeps every dot in its lane's ink.
	local := initRepo(t)
	writeFile(t, local, "a.txt", "one\n")
	runTestGit(t, local, "add", ".")
	runTestGit(t, local, "commit", "-q", "-m", "local only")
	commits, _, err = readCommits(ctx, local, CommitPageSize)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range commits {
		if commit.Unpushed {
			t.Errorf("local-only commit %s marked unpushed", commit.Hash)
		}
	}
}

func TestCommitFilesListsChangesAgainstFirstParent(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "a\n")
	writeFile(t, dir, "keep.txt", "k\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")
	base := headHash(t, dir)

	writeFile(t, dir, "b.txt", "b\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "add b")
	second := headHash(t, dir)

	runTestGit(t, dir, "mv", "a.txt", "renamed.txt")
	runTestGit(t, dir, "commit", "-q", "-m", "rename")
	renamed := headHash(t, dir)

	files, err := CommitFiles(ctx, dir, second)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "b.txt" || files[0].Status != 'A' {
		t.Fatalf("second commit = %+v", files)
	}

	files, err = CommitFiles(ctx, dir, renamed)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Status != 'R' || files[0].Path != "renamed.txt" || files[0].OrigPath != "a.txt" {
		t.Fatalf("rename commit = %+v", files)
	}

	files, err = CommitFiles(ctx, dir, base)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]byte{}
	for _, f := range files {
		got[f.Path] = f.Status
	}
	if len(got) != 2 || got["a.txt"] != 'A' || got["keep.txt"] != 'A' {
		t.Fatalf("root commit = %+v", files)
	}

	if _, err := CommitFiles(ctx, dir, "not-a-hash"); err == nil {
		t.Error("CommitFiles accepted a short hash")
	}
}

func TestCommitStatCountsFilesAndLines(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	writeFile(t, dir, "b.txt", "gone\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")

	writeFile(t, dir, "a.txt", "two\nthree\n")
	writeFile(t, dir, "c.txt", "new\nfile\n")
	runTestGit(t, dir, "rm", "-q", "b.txt")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "change")

	stat, err := CommitStat(ctx, dir, headHash(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if stat.Files != 3 || stat.Added != 4 || stat.Removed != 2 {
		t.Fatalf("stat = %+v; want 3 files, 4 added, 2 removed", stat)
	}

	if _, err := CommitStat(ctx, dir, "not-a-hash"); err == nil {
		t.Error("CommitStat accepted a short hash")
	}
}

// headHash is the full hash of HEAD, for CommitFiles.
func headHash(t *testing.T, dir string) string {
	t.Helper()
	out, err := run(context.Background(), dir, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitDiffReadsBothSides(t *testing.T) {
	if !Available() {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")

	writeFile(t, dir, "a.txt", "two\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "change")
	changed := headHash(t, dir)
	files, err := CommitFiles(ctx, dir, changed)
	if err != nil {
		t.Fatal(err)
	}
	old, new, err := CommitDiff(ctx, dir, changed, files[0])
	if err != nil {
		t.Fatal(err)
	}
	if old != "one\n" || new != "two\n" {
		t.Fatalf("modified file sides = %q → %q", old, new)
	}

	runTestGit(t, dir, "mv", "a.txt", "b.txt")
	runTestGit(t, dir, "commit", "-q", "-m", "rename")
	renamed := headHash(t, dir)
	files, err = CommitFiles(ctx, dir, renamed)
	if err != nil {
		t.Fatal(err)
	}
	old, new, err = CommitDiff(ctx, dir, renamed, files[0])
	if err != nil {
		t.Fatal(err)
	}
	if old != "two\n" || new != "two\n" {
		t.Fatalf("renamed file sides = %q → %q", old, new)
	}

	runTestGit(t, dir, "rm", "-q", "b.txt")
	runTestGit(t, dir, "commit", "-q", "-m", "delete")
	deleted := headHash(t, dir)
	files, err = CommitFiles(ctx, dir, deleted)
	if err != nil {
		t.Fatal(err)
	}
	old, new, err = CommitDiff(ctx, dir, deleted, files[0])
	if err != nil {
		t.Fatal(err)
	}
	if old != "two\n" || new != "" {
		t.Fatalf("deleted file sides = %q → %q", old, new)
	}
}
