package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
)

// Only a saved, visible session keeps its child-session directory: a deleted
// session has no row left, and a directory no archive record claims is a
// leftover. The TTL is what protects a session that is not archived yet.
func TestPruneSubagentSessions(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	root := app.piSubagentHomeDir()
	if root == "" {
		t.Fatal("app has no child-session root")
	}
	old := time.Now().Add(-2 * subagentDirTTL)
	for _, name := range []string{"live", "deleted", "orphan", "fresh"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if name == "fresh" {
			continue
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	app.Archived = []archive.Session{
		{AgentID: agent.PiID, SessionID: "live", Show: true},
		{AgentID: agent.PiID, SessionID: "deleted", Show: false},
	}

	app.pruneSubagentSessions()

	for name, want := range map[string]bool{"live": true, "deleted": false, "orphan": false, "fresh": true} {
		_, err := os.Stat(filepath.Join(root, name))
		if got := err == nil; got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
}

// An in-memory app has no root to walk, so the sweep must be a no-op rather
// than reading an empty path.
func TestPruneSubagentSessionsWithoutDataDir(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.Archived = []archive.Session{{AgentID: agent.PiID, SessionID: "live", Show: true}}
	app.pruneSubagentSessions()
}
