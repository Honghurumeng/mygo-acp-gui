package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
)

func buttonTestRect(t *testing.T, tt *mui.Tester, label string) mui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("button %q missing; texts: %q", label, tt.Texts())
	}
	return r
}

func buttonTestPixelColor(c color.RGBA) mui.Color { return mui.RGB(c.R, c.G, c.B) }

func buttonTestPixel(t *testing.T, got color.RGBA, want mui.Color, label string) {
	t.Helper()
	if got.A != 255 || absButtonByte(got.R, want.R) > 1 || absButtonByte(got.G, want.G) > 1 || absButtonByte(got.B, want.B) > 1 {
		t.Errorf("%s: pixel %v, want %v (±1 rounding)", label, got, want)
	}
}

func buttonTestFillPixel(tt *mui.Tester, r mui.Rect) color.RGBA {
	return tt.Image().RGBAAt(int(r.X+r.W/2), int(r.Y+2))
}

func buttonTestPeakInk(img *image.RGBA, r mui.Rect, fill mui.Color) float64 {
	peak := 1.0
	// Exclude the outline, including its rounded corners. A glyph's fully
	// covered pixels, not antialiased edges, are the relevant ink sample.
	for y := int(r.Y + 8); y < int(r.Y+r.H-8); y++ {
		for x := int(r.X + 8); x < int(r.X+r.W-8); x++ {
			peak = max(peak, buttonTestContrast(buttonTestPixelColor(img.RGBAAt(x, y)), fill))
		}
	}
	return peak
}

func TestButtonStylesPixelsAndStates(t *testing.T) {
	for _, test := range []struct {
		family string
		dark   bool
	}{{ThemeDefault, false}, {ThemeNord, true}} {
		t.Run(fmt.Sprintf("%s/dark=%v", test.family, test.dark), func(t *testing.T) {
			family, _ := themeFamilyByID(test.family)
			theme := themePreview(family, test.dark)
			background := func(t *mui.Theme) mui.Color { return t.Background }
			surface := func(t *mui.Theme) mui.Color { return t.Surface }
			hover := func(t *mui.Theme) mui.Color { return t.SurfaceHover }
			selected := func(t *mui.Theme) mui.Color { return t.Selection.Over(t.Surface) }
			quiet := func(t *mui.Theme, _ mui.Color, state buttonState) buttonColors {
				return quietButtonColors(t, t.Background, state, false)
			}
			accent := func(t *mui.Theme, _ mui.Color, state buttonState) buttonColors {
				return accentButtonColors(t, t.Background, state, false)
			}
			fixtures := []struct {
				label  string
				host   func(*mui.Theme) mui.Color
				build  func(*mui.Context, mui.Color) mui.Element
				colors func(*mui.Theme, mui.Color, buttonState) buttonColors
			}{
				{"Quiet", background, func(c *mui.Context, _ mui.Color) mui.Element { return quietButton(c, "Quiet") }, quiet},
				{"Danger", surface, func(c *mui.Context, _ mui.Color) mui.Element { return dangerButton(c, "Danger") },
					func(t *mui.Theme, _ mui.Color, s buttonState) buttonColors {
						return dangerButtonColors(t, t.Background, s, false)
					}},
				{"Primary", surface, func(c *mui.Context, _ mui.Color) mui.Element { return primaryButton(c, "Primary") }, accent},
				{"Choice off", hover, func(c *mui.Context, _ mui.Color) mui.Element {
					return choiceButton(c, "Choice off", false).Role(mui.RoleTab).AccessSelected(false)
				}, quiet},
				{"Choice on", background, func(c *mui.Context, _ mui.Color) mui.Element {
					return choiceButton(c, "Choice on", true).Role(mui.RoleTab).AccessSelected(true)
				}, accent},
				{"Chip", surface, func(c *mui.Context, _ mui.Color) mui.Element {
					return chipBase(c).Label("Chip").Children(func() { mui.Text(c, "Chip") })
				}, quiet},
				{"Menu", selected, func(c *mui.Context, host mui.Color) mui.Element { return menuTrigger(c, "Menu", host, 12) },
					func(t *mui.Theme, host mui.Color, s buttonState) buttonColors {
						return quietButtonColors(t, host, s, false)
					}},
				{"Sign", hover, func(c *mui.Context, _ mui.Color) mui.Element { return signButton(c, "Sign", true, 14) }, quiet},
				{"Copy", hover, func(c *mui.Context, _ mui.Color) mui.Element { return copyButton(c, "copy fixture") },
					func(t *mui.Theme, host mui.Color, s buttonState) buttonColors {
						return quietButtonColors(t, host, s, false)
					}},
				{"Host quiet", selected, func(c *mui.Context, host mui.Color) mui.Element {
					b := buttonBase(c, "Host quiet").Padding(3, 5)
					b.Children(func() { mui.Text(c, "Host quiet") })
					return styleQuietButton(c, b, host) // decorate after children too
				}, func(t *mui.Theme, host mui.Color, s buttonState) buttonColors {
					return quietButtonColors(t, host, s, false)
				}},
			}
			tt := mui.NewTester(func(c *mui.Context) {
				c.SetTheme(theme)
				mui.Column(c).Padding(16).Gap(8).AlignItems(mui.Start).Children(func() {
					for _, fixture := range fixtures {
						host := fixture.host(theme)
						mui.Row(c).Padding(6).Background(host).Children(func() {
							fixture.build(c, host).Width(128).Height(28).FontSize(12)
						})
					}
				})
			}, 220, 540)
			for _, fixture := range fixtures {
				r := buttonTestRect(t, tt, fixture.label)
				host := fixture.host(theme)
				for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
					switch state {
					case buttonNormal:
						tt.Move(0, 0)
					case buttonHover:
						tt.Move(r.X+r.W/2, r.Y+r.H/2)
					case buttonPressed:
						tt.Press(r.X+r.W/2, r.Y+r.H/2)
					}
					tt.Frame()
					if got := buttonTestRect(t, tt, fixture.label); got != r {
						t.Fatalf("%s/state=%d: size or position jumped: %v -> %v", fixture.label, state, r, got)
					}
					colors := fixture.colors(theme, host, state)
					img := tt.Image()
					label := fmt.Sprintf("%s/state=%d", fixture.label, state)
					buttonTestPixel(t, img.RGBAAt(int(r.X+r.W/2), int(r.Y+2)), colors.fill, label+"/fill")
					border := img.RGBAAt(int(r.X+r.W/2), int(r.Y))
					buttonTestPixel(t, border, colors.outline, label+"/1 DIP outline")
					buttonTestRequireContrast(t, label+"/rendered boundary", buttonTestPixelColor(border), host, 3)
					buttonTestPixel(t, img.RGBAAt(int(r.X-3), int(r.Y+r.H/2)), host, label+"/host unchanged")
					minimum := 4.5
					if fixture.label == "Sign" || fixture.label == "Menu" {
						minimum = 3 // drawn glyphs, not a text label
					}
					if peak := buttonTestPeakInk(img, r, colors.fill); peak+1e-9 < minimum {
						t.Errorf("%s: peak content contrast %.4f < %.1f", label, peak, minimum)
					}
				}
				tt.CancelPress()
				tt.Move(0, 0)
				tt.Frame()
			}
			for label, want := range map[string]bool{"Choice off": false, "Choice on": true} {
				info, ok := tt.AccessByRole(mui.RoleTab, label)
				if !ok || info.Selected != want {
					t.Errorf("caller choice semantics for %q: %+v, found=%v", label, info, ok)
				}
			}
		})
	}
}

func TestButtonStyleDecoratorIdentityAndFootprint(t *testing.T) {
	var identityOK bool
	tt := mui.NewTester(func(c *mui.Context) {
		mui.Column(c).Padding(16).Gap(8).AlignItems(mui.Start).Children(func() {
			buttonBase(c, "Base").Children(func() { mui.Text(c, "Action") })
			quietButton(c, "Action").Label("Quiet footprint")
			primaryButton(c, "Action").Label("Primary footprint")
			dangerButton(c, "Action").Label("Danger footprint")
			choiceButton(c, "Action", true).Label("Choice footprint")
			buttonBase(c, "Old chip").Padding(3, 8).Gap(3).Children(func() { mui.Text(c, "Action") })
			chipBase(c).Label("Chip footprint").Children(func() { mui.Text(c, "Action") })
			buttonBase(c, "Old sign").Children(func() { mui.Box(c).Size(14, 14) })
			signButton(c, "Sign footprint", true, 14)
			b := buttonBase(c, "Decorated").Width(120).Height(28).Key("owned-button")
			before := mui.Local(b, "identity", func() int { return 42 })
			b.Children(func() { mui.Text(c, "Existing face") })
			styled := styleQuietButton(c, b, c.Theme().Surface)
			after := mui.Local(styled, "identity", func() int { return 99 })
			identityOK = before == after && *after == 42
		})
	}, 260, 430)
	base := buttonTestRect(t, tt, "Base")
	for _, label := range []string{"Quiet footprint", "Primary footprint", "Danger footprint", "Choice footprint"} {
		r := buttonTestRect(t, tt, label)
		if r.W != base.W || r.H != base.H {
			t.Errorf("%s: footprint %v differs from original base %v", label, r, base)
		}
	}
	for _, pair := range [][2]string{{"Old chip", "Chip footprint"}, {"Old sign", "Sign footprint"}} {
		a, b := buttonTestRect(t, tt, pair[0]), buttonTestRect(t, tt, pair[1])
		if a.W != b.W || a.H != b.H {
			t.Errorf("%s footprint %v, original %v", pair[1], b, a)
		}
	}
	if !identityOK {
		t.Fatal("styleQuietButton changed the element/Local identity")
	}
	faces := 0
	for _, text := range tt.Texts() {
		if text == "Existing face" {
			faces++
		}
	}
	if faces != 1 {
		t.Errorf("decorator changed children: %d existing faces", faces)
	}
	decorated := buttonTestRect(t, tt, "Decorated")
	if decorated.W != 120 || decorated.H != 28 {
		t.Errorf("decorator changed explicit dimensions: %v", decorated)
	}
	// The base stays unfilled/unoutlined: list and rail callers are unaffected.
	buttonTestPixel(t, buttonTestFillPixel(tt, base), mui.LightTheme().Background, "undecorated base")
}

func TestButtonStyleKeyboardDisabledAndInactive(t *testing.T) {
	disabled, pressed, clicks := false, false, 0
	theme := mui.LightTheme()
	tt := mui.NewTester(func(c *mui.Context) {
		c.SetTheme(theme)
		mui.Column(c).Padding(16).Gap(8).AlignItems(mui.Start).Children(func() {
			b := quietButton(c, "Action").Disabled(disabled)
			pressed = b.Pressed()
			if b.Clicked() {
				clicks++
			}
			primaryButton(c, "Primary")
			choiceButton(c, "Selected", true).Role(mui.RoleTab).AccessSelected(true)
		})
	}, 240, 170)
	action := buttonTestRect(t, tt, "Action")
	primary, selected := buttonTestRect(t, tt, "Primary"), buttonTestRect(t, tt, "Selected")
	tt.Key(0, mui.KeyTab)
	if !tt.Focused("Action") {
		t.Fatal("Tab did not focus the quiet button")
	}
	tt.KeyDown(mui.KeySpace)
	tt.Frame()
	if !pressed || clicks != 0 {
		t.Fatalf("Space down: pressed=%v, clicks=%d", pressed, clicks)
	}
	buttonTestPixel(t, buttonTestFillPixel(tt, action), quietButtonColors(theme, theme.Background, buttonPressed, false).fill, "keyboard pressed fill")
	tt.KeyRepeat(0, mui.KeySpace)
	tt.KeyUp(mui.KeySpace)
	tt.Frame()
	if pressed || clicks != 1 {
		t.Fatalf("Space up: pressed=%v, clicks=%d", pressed, clicks)
	}
	tt.Key(0, mui.KeyEnter)
	if clicks != 2 {
		t.Fatalf("Enter made %d clicks, want total 2", clicks)
	}
	tt.SetWindowActive(false)
	for _, target := range []struct {
		label string
		rect  mui.Rect
	}{{"Primary", primary}, {"Selected", selected}} {
		for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
			switch state {
			case buttonNormal:
				tt.Move(0, 0)
			case buttonHover:
				tt.Move(target.rect.X+target.rect.W/2, target.rect.Y+target.rect.H/2)
			case buttonPressed:
				tt.Press(target.rect.X+target.rect.W/2, target.rect.Y+target.rect.H/2)
			}
			tt.Frame()
			colors := quietButtonColors(theme, theme.Background, state, false)
			if target.label == "Selected" {
				colors = accentButtonColors(theme, theme.Background, state, false)
			}
			buttonTestPixel(t, buttonTestFillPixel(tt, target.rect), colors.fill, fmt.Sprintf("inactive %s/state=%d", target.label, state))
			if got := buttonTestRect(t, tt, target.label); got != target.rect {
				t.Errorf("inactive %s/state=%d resized: %v -> %v", target.label, state, target.rect, got)
			}
		}
		tt.CancelPress()
		tt.Move(0, 0)
		tt.Frame()
	}
	if info, ok := tt.AccessByRole(mui.RoleTab, "Selected"); !ok || !info.Selected {
		t.Fatal("inactive choice lost caller's selected semantics")
	}
	for label, want := range map[string]mui.Rect{"Action": action, "Primary": primary, "Selected": selected} {
		if got := buttonTestRect(t, tt, label); got != want {
			t.Errorf("%s moved or resized across keyboard/inactive states: %v -> %v", label, want, got)
		}
	}
	disabled = true
	tt.Move(0, 0)
	tt.Frame()
	colors := quietButtonColors(theme, theme.Background, buttonNormal, false)
	img := tt.Image()
	buttonTestPixel(t, img.RGBAAt(int(action.X+action.W/2), int(action.Y+2)), colors.fill.Alpha(0.5).Over(theme.Background), "one MyGo disabled dim/fill")
	// MyGo paints the half-opacity stroke over its half-opacity fill; it
	// does not first isolate the whole button as one composited bitmap.
	dimmedFill := colors.fill.Alpha(0.5).Over(theme.Background)
	buttonTestPixel(t, img.RGBAAt(int(action.X+action.W/2), int(action.Y)), colors.outline.Alpha(0.5).Over(dimmedFill), "one MyGo disabled dim/outline")
	_ = tt.Click("Action")
	tt.Key(0, mui.KeyEnter)
	if clicks != 2 || tt.Focused("Action") {
		t.Fatalf("disabled button accepted input: clicks=%d focused=%v", clicks, tt.Focused("Action"))
	}
	if info, ok := tt.Access("Action"); !ok || !info.Disabled {
		t.Fatal("disabled accessibility state missing")
	}
	tt.Key(0, mui.KeyTab)
	if !tt.Focused("Primary") {
		t.Fatal("Tab did not skip disabled button")
	}
	if got := buttonTestRect(t, tt, "Action"); got != action {
		t.Errorf("disabled dimensions changed: %v -> %v", action, got)
	}
}

func TestButtonStyleFocusAlphaAndHighContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, hc := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/high-contrast=%v", dark, hc), func(t *testing.T) {
				family, _ := themeFamilyByID(ThemeNord)
				theme := themePreview(family, dark)
				applyPreferences(theme, mui.Preferences{HighContrast: hc}, false)
				host := theme.Selection.Over(theme.Surface)
				tt := mui.NewTesterWith(func(c *mui.Context) {
					c.SetTheme(theme)
					mui.Column(c).Padding(20).Gap(8).AlignItems(mui.Start).Children(func() {
						for _, label := range []string{"Focus", "Next"} {
							mui.Row(c).Padding(8).Background(host).Children(func() {
								b := buttonBase(c, label).Padding(3, 5).Width(120).Height(28)
								styleQuietButton(c, b, host).Children(func() { mui.Text(c, label) })
							})
						}
					})
				}, 240, 150, mui.TesterOptions{Preferences: mui.Preferences{HighContrast: hc}})
				r := buttonTestRect(t, tt, "Focus")
				x, y := int(r.X+r.W/2), int(r.Y-2) // inside the automatic 2 DIP ring, outside the border
				buttonTestPixel(t, tt.Image().RGBAAt(x, y), host, "no initial focus ring")
				if err := tt.Click("Focus"); err != nil {
					t.Fatal(err)
				}
				buttonTestPixel(t, tt.Image().RGBAAt(x, y), host, "mouse focus does not force a ring")
				tt.Move(0, 0)
				tt.Key(0, mui.KeyTab)
				tt.Key(mui.Shift, mui.KeyTab)
				if !tt.Focused("Focus") {
					t.Fatal("keyboard did not return focus to button")
				}
				colors := quietButtonColors(theme, host, buttonNormal, hc)
				img := tt.Image()
				border := img.RGBAAt(int(r.X+r.W/2), int(r.Y))
				buttonTestPixel(t, border, colors.outline, "normal/high-contrast boundary")
				minimum := 3.0
				if hc {
					minimum = 3.5
				}
				buttonTestRequireContrast(t, "rendered normal/high-contrast boundary", buttonTestPixelColor(border), host, minimum)
				pixel := img.RGBAAt(x, y)
				buttonTestPixel(t, pixel, colors.focus.Over(host), "automatic focus ring composite")
				buttonTestRequireContrast(t, "rendered keyboard focus ring", buttonTestPixelColor(pixel), host, 3)
				if hc && colors.focus.A != 255 {
					t.Errorf("high-contrast focus not opaque: %v", colors.focus)
				}
				tt.KeyDown(mui.KeySpace)
				tt.Frame()
				buttonTestPixel(t, tt.Image().RGBAAt(x, y), colors.focus.Over(host), "focus persists while pressed")
				if got := buttonTestRect(t, tt, "Focus"); got != r {
					t.Errorf("focus/press changed dimensions: %v -> %v", r, got)
				}
				tt.KeyUp(mui.KeySpace)
			})
		}
	}
}

func TestButtonStyleSignInheritsLateHostInk(t *testing.T) {
	family, _ := themeFamilyByID(ThemeNord)
	theme := themePreview(family, true)
	host := theme.Accent // pale, unlike this dark theme's normal button host
	for _, size := range []float32{14, 8} {
		t.Run(fmt.Sprintf("size=%g", size), func(t *testing.T) {
			tt := mui.NewTester(func(c *mui.Context) {
				c.SetTheme(theme)
				mui.Row(c).Padding(16).Background(host).Children(func() {
					b := signButton(c, "Sign", true, size).Width(80).Height(28)
					styleQuietButton(c, b, host) // after the SVG face already exists
				})
			}, 120, 70)
			r := buttonTestRect(t, tt, "Sign")
			colors := quietButtonColors(theme, host, buttonNormal, false)
			if colors.ink == theme.Text {
				t.Fatal("test host did not exercise inherited ink repair")
			}
			if peak := buttonTestPeakInk(tt.Image(), r, colors.fill); peak < 3 {
				t.Errorf("late-styled plus still uses pale theme ink: peak contrast %.4f", peak)
			}
		})
	}
}

func buttonTestIconBytes(tt *mui.Tester, r mui.Rect) []byte {
	img := tt.Image()
	x, y := int(r.X+7), int(r.Y+(r.H-14)/2)
	var pixels []byte
	for row := y; row < y+14; row++ {
		start := img.PixOffset(x, row)
		pixels = append(pixels, img.Pix[start:start+14*4]...)
	}
	return pixels
}

func TestButtonStyleCopyFeedback(t *testing.T) {
	const code = "first line\nsecond line\n"
	disabled := false
	theme := mui.LightTheme()
	tt := mui.NewTesterWith(func(c *mui.Context) {
		c.SetTheme(theme)
		mui.Row(c).Padding(16).Background(theme.SurfaceHover).Children(func() {
			copyButton(c, code).Disabled(disabled)
		})
	}, 180, 70, mui.TesterOptions{Now: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)})
	r := buttonTestRect(t, tt, "Copy")
	original := buttonTestIconBytes(tt, r)
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	tt.Move(0, 0)
	tt.Frame()
	if got := tt.Clipboard(); got != code {
		t.Fatalf("clipboard = %q, want %q", got, code)
	}
	checked := buttonTestIconBytes(tt, r)
	if bytes.Equal(checked, original) {
		t.Fatal("copy icon did not change to check")
	}
	tt.SetWindowActive(false)
	tt.Advance(1999 * time.Millisecond)
	if !bytes.Equal(buttonTestIconBytes(tt, r), checked) {
		t.Fatal("check feedback/Local state did not survive frames for two seconds")
	}
	tt.Advance(time.Millisecond)
	if !bytes.Equal(buttonTestIconBytes(tt, r), original) {
		t.Fatal("copy icon did not return at the two-second deadline")
	}
	if got := buttonTestRect(t, tt, "Copy"); got != r {
		t.Errorf("feedback changed copy dimensions: %v -> %v", r, got)
	}
	if info, ok := tt.AccessByRole(mui.RoleButton, "Copy"); !ok || info.Name != "Copy" {
		t.Errorf("Copy label/role changed: %+v, found=%v", info, ok)
	}
	disabled = true
	tt.Frame()
	tt.SetClipboard("sentinel")
	_ = tt.Click("Copy")
	if tt.Clipboard() != "sentinel" {
		t.Fatal("disabled Copy wrote the clipboard")
	}
}
