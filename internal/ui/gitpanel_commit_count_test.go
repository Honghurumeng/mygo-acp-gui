package ui

import (
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/i18n"
)

func TestGitPanelGraphCommitCountLayoutAndLanguage(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, width := range []float32{rightPanelMinWidth, rightPanelDefaultWidth} {
			for _, scale := range []int{100, maxFontScale} {
				t.Run(fmt.Sprintf("%s/%.0f/%d", language, width, scale), func(t *testing.T) {
					i18n.Set(language)
					app := &App{Git: gitPanelState{HasCommits: true, BranchCommitCount: 12345}}
					app.Fonts.Git = scale
					tt := mui.NewTester(app.gitGraph, int(width), 400)
					tt.Frame()
					label := "12345 commits"
					if language == i18n.Chinese {
						label = "12345 个提交"
					}
					count, ok := tt.Find(label)
					if !ok {
						t.Fatalf("no branch count; texts: %q", tt.Texts())
					}
					if right := count.X + count.W; math.Abs(float64(right-(width-8))) > 0.5 {
						t.Errorf("count ends at %.1f, want the graph's right padding %.1f", right, width-8)
					}
					undo, ok := tt.Find(T("Undo"))
					if !ok {
						t.Fatalf("no Undo button; texts: %q", tt.Texts())
					}
					if count.X < undo.X+undo.W {
						t.Errorf("count at %.1f overlaps Undo ending at %.1f", count.X, undo.X+undo.W)
					}
					fetch, ok := tt.Find(T("Fetch"))
					if !ok {
						t.Fatalf("no Fetch button; texts: %q", tt.Texts())
					}
					if math.Abs(float64(count.Y+count.H/2-(fetch.Y+fetch.H/2))) > 0.5 {
						t.Errorf("count is not aligned with the first toolbar row: count %v, Fetch %v", count, fetch)
					}

					app.Git.BranchCommitCount = 1
					tt.Frame()
					if !tt.HasText(T("1 commit")) {
						t.Errorf("singular count missing; texts: %q", tt.Texts())
					}
					app.Git.BranchCommitCount = 0
					tt.Frame()
					if !tt.HasText(Tf("%d commits", 0)) {
						t.Errorf("empty branch count missing; texts: %q", tt.Texts())
					}
					app.Git.Loading = true
					tt.Frame()
					if tt.HasText(Tf("%d commits", 0)) {
						t.Error("old count remains visible during a refresh")
					}
					app.Git.Loading = false
					app.Git.BranchCommitCount = -1
					tt.Frame()
					if tt.HasText(Tf("%d commits", -1)) || tt.HasText(Tf("%d commits", 0)) {
						t.Error("unavailable count is shown as a number")
					}
				})
			}
		}
	}
}

func TestGitPanelGraphCommitCountTracksHEAD(t *testing.T) {
	workspace := initGitPanelRepo(t)
	runGitPanelCommand(t, workspace, "commit", "-q", "--allow-empty", "-m", "base")
	runGitPanelCommand(t, workspace, "branch", "short")
	runGitPanelCommand(t, workspace, "commit", "-q", "--allow-empty", "-m", "second")
	app, tt := newGitPanelApp(t, workspace)
	waitFor(t, app, tt, func() bool {
		return app.Git.Checked && !app.Git.Loading && app.Git.BranchCommitCount == 2
	})
	if !tt.HasText("2 commits") {
		t.Fatalf("initial count missing; texts: %q", tt.Texts())
	}

	if err := tt.Click("Switch Git branch"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Git.BranchPicker.Open && app.Git.BranchPicker.Busy == "" && len(app.Git.BranchPicker.Branches) == 2
	})
	if err := tt.Click("Switch to branch short"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !app.Git.BranchPicker.Open && !app.Git.Loading && app.Git.Busy == "" && app.Git.Branch == "short"
	})
	if app.Git.BranchCommitCount != 1 || len(app.Git.Commits) != 2 || !tt.HasText("1 commit") {
		t.Errorf("after checkout: branch count %d, graph rows %d; texts: %q",
			app.Git.BranchCommitCount, len(app.Git.Commits), tt.Texts())
	}

	if err := tt.Click("Undo"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !app.Git.Loading && app.Git.Busy == "" && !app.Git.HasCommits
	})
	if app.Git.BranchCommitCount != 0 || !tt.HasText("0 commits") {
		t.Errorf("after undo: branch count %d; texts: %q", app.Git.BranchCommitCount, tt.Texts())
	}

	other := t.TempDir()
	app.newChatTabIn(other)
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return app.Git.Workspace == other && app.Git.Checked && !app.Git.Loading
	})
	if app.Git.BranchCommitCount != -1 || tt.HasText("0 commits") {
		t.Errorf("previous workspace's count survived: %d; texts: %q", app.Git.BranchCommitCount, tt.Texts())
	}
}
