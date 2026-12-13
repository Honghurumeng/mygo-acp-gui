package ui

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/agent"
)

// TestMarkdownImagePath covers how an agent's image address is read: a relative
// path sits in the conversation's workspace, and absolute paths, ~, file: and
// escaped spaces name files on this computer.
func TestMarkdownImagePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(string(filepath.Separator), "work", "game")
	abs := filepath.Join(string(filepath.Separator), "tmp", "shot.png")
	cases := []struct {
		name    string
		address string
		want    string
		wantErr bool
	}{
		{name: "relative", address: "docs/pc/pc_menu.png", want: filepath.Join(root, "docs", "pc", "pc_menu.png")},
		{name: "dot relative", address: "./shot.png", want: filepath.Join(root, "shot.png")},
		{name: "absolute", address: abs, want: abs},
		{name: "home", address: "~/Pictures/shot.png", want: filepath.Join(home, "Pictures", "shot.png")},
		{name: "file url", address: "file://" + abs, want: abs},
		{name: "file scheme", address: "file:" + abs, want: abs},
		{name: "escaped space", address: "docs/my%20shot.png", want: filepath.Join(root, "docs", "my shot.png")},
		{name: "empty", address: "   ", wantErr: true},
		{name: "http", address: "https://example.com/shot.png", wantErr: true},
		{name: "data", address: "data:image/png;base64,AAAA", wantErr: true},
	}
	for _, tc := range cases {
		got, err := markdownImagePath(root, tc.address)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: path(%q) = %q, want an error", tc.name, tc.address, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: path(%q): %v", tc.name, tc.address, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: path(%q) = %q, want %q", tc.name, tc.address, got, tc.want)
		}
	}
	// A relative address with no workspace has nothing to be relative to.
	if _, err := markdownImagePath("", "shot.png"); err == nil {
		t.Error("a relative image with no workspace was accepted")
	}
}

// TestMarkdownImageLoader reads a picture relative to its workspace and reports
// the files it must not open instead of drawing a broken image.
func TestMarkdownImageLoader(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeViewerPNG(t, filepath.Join(root, "docs", "shot.png"), 40, 20, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	load := markdownImageLoader(root)
	src, err := load("docs/shot.png")
	if err != nil {
		t.Fatalf("load a workspace picture: %v", err)
	}
	bitmap, ok := src.(*mui.Bitmap)
	if !ok {
		t.Fatalf("picture is %T, want a bitmap", src)
	}
	if w, h := bitmap.Size(); w != 40 || h != 20 {
		t.Errorf("picture is %dx%d, want 40x20", w, h)
	}
	if _, err := load("docs/missing.png"); err == nil {
		t.Error("a missing picture loaded")
	}
	if _, err := load("https://example.com/shot.png"); err == nil {
		t.Error("a remote picture loaded")
	}
}

// TestChatMarkdownKeepsPicturesPerChat checks that two workspaces with the same
// relative path draw their own picture: Options caches decoded images by
// address, so one shared set would show the first project's shot everywhere.
func TestChatMarkdownKeepsPicturesPerChat(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	first := app.activeChat()
	writeShot := func(workspace string, w, h int, fill color.RGBA) {
		if err := os.MkdirAll(filepath.Join(workspace, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeViewerPNG(t, filepath.Join(workspace, "docs", "shot.png"), w, h, fill)
	}
	writeShot(first.Workspace, 40, 20, color.RGBA{R: 200, A: 255})
	second := app.newChatTabIn(t.TempDir())
	writeShot(second.Workspace, 60, 30, color.RGBA{G: 200, A: 255})

	optsA := app.chatMarkdown(first)
	optsB := app.chatMarkdown(second)
	if optsA == nil || optsB == nil {
		t.Fatal("a chat has no Markdown options")
	}
	if optsA == optsB {
		t.Fatal("two chats share one Markdown image cache")
	}
	if again := app.chatMarkdown(first); again != optsA {
		t.Error("asking again rebuilt the chat's options")
	}
	for _, tc := range []struct {
		name string
		opts *markdown.Options
		w    int
	}{{"first", optsA, 40}, {"second", optsB, 60}} {
		src, err := tc.opts.LoadImage("docs/shot.png")
		if err != nil {
			t.Fatalf("%s workspace: %v", tc.name, err)
		}
		bitmap, ok := src.(*mui.Bitmap)
		if !ok {
			t.Fatalf("%s workspace: picture is %T", tc.name, src)
		}
		if w, _ := bitmap.Size(); w != tc.w {
			t.Errorf("%s workspace drew a %dpx wide picture, want %d", tc.name, w, tc.w)
		}
	}
}

// TestAssistantMarkdownImageRenders draws a picture a reply links to with a
// relative path, waits for the background load, and keeps a remote one as its
// description.
func TestAssistantMarkdownImageRenders(t *testing.T) {
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "docs", "pc"), 0o755); err != nil {
		t.Fatal(err)
	}
	fill := color.RGBA{R: 210, G: 40, B: 40, A: 255}
	writeViewerPNG(t, filepath.Join(workspace, "docs", "pc", "pc_menu.png"), 40, 20, fill)
	app := New(Options{
		Version:   "test",
		Workspace: workspace,
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	app.MD.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})

	chat := app.activeChat()
	chat.Messages = append(chat.Messages, &Message{
		ID:   app.nextID(),
		Role: RoleAssistant,
		Done: true,
		Text: "### 实际游戏画面\n\n![shot](docs/pc/pc_menu.png)",
	})

	deadline := time.Now().Add(10 * time.Second)
	for {
		tt.Frame()
		if rect, ok := tt.Find("shot"); ok && rect.W > 0 {
			if r, g, b, _ := tt.Image().At(int(rect.X+rect.W/2), int(rect.Y+rect.H/2)).RGBA(); uint8(r>>8) == fill.R && uint8(g>>8) == fill.G && uint8(b>>8) == fill.B {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the reply's picture never loaded; texts: %q", tt.Texts())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
