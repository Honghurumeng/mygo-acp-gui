package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// subagentDirTTL is how long an unclaimed child-session directory survives. It
// has to outlive a session the archive does not know about yet (a crash between
// the first prompt and the save), so an orphan is only removed once it is a
// week old.
const subagentDirTTL = 7 * 24 * time.Hour

// pruneSubagentSessions removes children's pi sessions that no saved session
// claims: sessions the user deleted, and leftovers from another data directory
// or an earlier install. The archive is the app's session list, so a directory
// it no longer shows has no row left to open; the TTL keeps a session that has
// not been archived yet (crash, still connecting) out of the sweep.
//
// It runs once on startup, before any agent process starts. Errors are ignored
// on purpose: a missing root means there is nothing to prune, and a failed
// removal is retried on the next launch.
func (a *App) pruneSubagentSessions() {
	root := a.piSubagentHomeDir()
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	keep := make(map[string]bool, len(a.Archived))
	for _, record := range a.Archived {
		if id := strings.TrimSpace(record.SessionID); id != "" && record.Show {
			keep[id] = true
		}
	}
	now := time.Now()
	for _, entry := range entries {
		if !entry.IsDir() || keep[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < subagentDirTTL {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
}
