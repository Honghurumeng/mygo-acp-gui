package ui

import (
	"fmt"
	"image"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
)

func TestHeaderSidebarToggleSquareAndCentered(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{180, 600} {
				t.Run(fmt.Sprintf("%s/dark=%v/width=%d", language, dark, width), func(t *testing.T) {
					i18n.Set(language)
					app := &App{
						SidebarOpen: true,
						Chats:       []*Chat{{Title: "A long conversation title", Agent: agent.LaunchSpec{ID: agent.PiID}}},
						Env:         agent.Environment{NodePath: "/usr/local/bin/node", NodeVersion: "v24.16.0"},
					}
					theme := mui.LightTheme()
					if dark {
						theme = mui.DarkTheme()
					}
					tt := mui.NewTester(func(c *mui.Context) {
						c.SetTheme(theme)
						mui.Column(c).Fill().Children(func() { app.header(c) })
					}, width, 80)
					var first mui.Rect
					for _, open := range []bool{true, false} {
						app.SidebarOpen = open
						tt.Frame()
						label := T("Show sidebar")
						if open {
							label = T("Hide sidebar")
						}
						r := buttonTestRect(t, tt, label)
						if r.W != 26 || r.H != 26 {
							t.Fatalf("%q bounds = %v, want 26 × 26", label, r)
						}
						if open {
							first = r
						} else if r != first {
							t.Errorf("changing the icon moved the button: %v -> %v", first, r)
						}
						for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
							switch state {
							case buttonNormal:
								tt.Move(0, 75)
							case buttonHover:
								tt.Move(r.X+r.W/2, r.Y+r.H/2)
							case buttonPressed:
								tt.Press(r.X+r.W/2, r.Y+r.H/2)
							}
							tt.Frame()
							if got := buttonTestRect(t, tt, label); got != r {
								t.Fatalf("state %d moved the button: %v -> %v", state, r, got)
							}
							fill := quietButtonColors(theme, theme.Background, state, false).fill
							requireHeaderIconCentered(t, tt, r, fill)
						}
						tt.CancelPress()
						tt.Move(0, 75)
						tt.Frame()
					}
				})
			}
		}
	}
}

// Inspect the visible strokes, not just the icon's box: a font glyph can
// reserve a centered box while its advance and baseline offset the ink.
func requireHeaderIconCentered(t *testing.T, tt *mui.Tester, r mui.Rect, fill mui.Color) {
	t.Helper()
	var ink image.Rectangle
	img := tt.Image()
	for y := int(r.Y + 5); y < int(r.Y+r.H-5); y++ {
		for x := int(r.X + 5); x < int(r.X+r.W-5); x++ {
			if buttonTestContrast(buttonTestPixelColor(img.RGBAAt(x, y)), fill) > 1.5 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if ink.Empty() {
		t.Fatal("sidebar toggle has no visible icon")
	}
	cx, cy := float64(ink.Min.X+ink.Max.X)/2, float64(ink.Min.Y+ink.Max.Y)/2
	if math.Abs(cx-float64(r.X+r.W/2)) > 0.75 || math.Abs(cy-float64(r.Y+r.H/2)) > 0.75 {
		t.Errorf("icon ink %v is not centered in button %v", ink, r)
	}
}

func TestHeaderSidebarToggleTranslatedActions(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, test := range []struct {
		language, hide, show string
	}{
		{i18n.English, "Hide sidebar", "Show sidebar"},
		{i18n.Chinese, "收起侧栏", "展开侧栏"},
	} {
		t.Run(test.language, func(t *testing.T) {
			i18n.Set(test.language)
			app := &App{SidebarOpen: true}
			tt := mui.NewTester(app.header, 400, 80)
			check := func(open bool, label string) {
				t.Helper()
				tt.Frame()
				if app.SidebarOpen != open {
					t.Fatalf("sidebar open = %v, want %v", app.SidebarOpen, open)
				}
				if info, ok := tt.AccessByRole(mui.RoleButton, label); !ok || info.Name != label {
					t.Fatalf("translated toggle %q missing: %+v, found=%v", label, info, ok)
				}
			}
			check(true, test.hide)
			tt.Key(0, mui.KeyTab)
			if !tt.Focused(test.hide) {
				t.Fatal("Tab did not focus the sidebar toggle")
			}
			tt.Key(0, mui.KeySpace)
			check(false, test.show)
			tt.Key(0, mui.KeyEnter)
			check(true, test.hide)
			if err := tt.Click(test.hide); err != nil {
				t.Fatal(err)
			}
			check(false, test.show)
			if err := tt.Click(test.show); err != nil {
				t.Fatal(err)
			}
			check(true, test.hide)
		})
	}
}
