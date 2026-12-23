package ui

import (
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
)

// TestProtolabPanelTogglesFullWidth covers the rail entry for the Protolab
// web UI: it replaces the conversation and side panels, can be closed, and
// switching to Git/Files leaves it.
func TestProtolabPanelTogglesFullWidth(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir(), Agents: []agent.LaunchSpec{}})
	tt := mui.NewTester(app.View, 1200, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt.Frame()

	if !tt.HasText("Show Protolab panel") {
		t.Fatalf("rail misses the Protolab entry; texts: %q", tt.Texts())
	}
	if err := tt.Click("Show Protolab panel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.ProtolabOpen {
		t.Fatal("Protolab panel did not open")
	}
	if !tt.HasText("Protolab") || !tt.HasText("Back to chat") {
		t.Fatalf("Protolab panel chrome missing; texts: %q", tt.Texts())
	}
	// The conversation stays mounted under the overlay so returning does not
	// rebuild the message list and restart its follow animation.
	if !tt.HasText("Hide sidebar") {
		t.Fatalf("conversation was unmounted under Protolab; texts: %q", tt.Texts())
	}
	if !tt.HasText("Hide Protolab panel") {
		t.Fatalf("rail did not mark Protolab active; texts: %q", tt.Texts())
	}

	// Switching to Files while Protolab is open closes it and shows Files.
	if err := tt.Click("Show Files panel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.ProtolabOpen || !app.GitPanelOpen || app.RightTab != rightTabFiles {
		t.Fatalf("switching from Protolab failed: open=%v gitPanel=%v tab=%q", app.ProtolabOpen, app.GitPanelOpen, app.RightTab)
	}

	if err := tt.Click("Show Protolab panel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.ProtolabOpen {
		t.Fatal("Protolab panel did not reopen")
	}
	if err := tt.Click("Back to chat"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.ProtolabOpen {
		t.Fatal("Back to chat did not close Protolab")
	}
	if !tt.HasText("Hide sidebar") || !tt.HasText("Message") {
		t.Fatalf("conversation did not come back; texts: %q", tt.Texts())
	}
}
