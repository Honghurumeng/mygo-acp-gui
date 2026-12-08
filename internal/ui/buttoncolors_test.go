package ui

import (
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
)

// Pin the migration API, including the decorator's no-new-element signature.
var (
	_ func(*mui.Context, mui.Element, mui.Color) mui.Element = styleQuietButton
	_ func(*mui.Context, string, bool) mui.Element           = choiceButton
	_ func(mui.Color, mui.Color) mui.Color                   = controlTextColor
)

// Independent WCAG oracle: compose straight alpha in encoded sRGB before
// converting channels to linear light. Do not reuse the production table or
// contrast function, and check byte-rounded composition separately too.
func buttonTestContrast(ink, fill mui.Color) float64 {
	linear := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	a := float64(ink.A) / 255
	channel := func(fg, bg uint8) float64 { return float64(fg)*a + float64(bg)*(1-a) }
	r, g, b := channel(ink.R, fill.R), channel(ink.G, fill.G), channel(ink.B, fill.B)
	background := 0.2126*linear(float64(fill.R)) + 0.7152*linear(float64(fill.G)) + 0.0722*linear(float64(fill.B))
	contrast := func(r, g, b float64) float64 {
		foreground := 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
		return (math.Max(foreground, background) + 0.05) / (math.Min(foreground, background) + 0.05)
	}
	return math.Min(contrast(r, g, b), contrast(math.Round(r), math.Round(g), math.Round(b)))
}

func buttonTestRequireContrast(t *testing.T, label string, ink, fill mui.Color, minimum float64) {
	t.Helper()
	if fill.A != 255 {
		t.Fatalf("%s: test backdrop is not opaque: %v", label, fill)
	}
	if got := buttonTestContrast(ink, fill); got+1e-9 < minimum {
		t.Errorf("%s: contrast %.6f < %.1f (ink %v, fill %v)", label, got, minimum, ink, fill)
	}
}

func TestButtonColorsContrast(t *testing.T) {
	palettes, repairedInk, repairedFocus := 0, 0, 0
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			palettes++
			for _, highContrast := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/dark=%v/high-contrast=%v", family.id, dark, highContrast), func(t *testing.T) {
					theme := themePreview(family, dark)
					applyPreferences(theme, mui.Preferences{HighContrast: highContrast}, false)
					hosts := []struct {
						name          string
						input, actual mui.Color
					}{
						{"background", theme.Background, theme.Background},
						{"surface", theme.Surface, theme.Surface},
						{"surface-hover", theme.SurfaceHover, theme.SurfaceHover},
						{"selection-composed", theme.Selection.Over(theme.Surface), theme.Selection.Over(theme.Surface)},
						{"success-composed", theme.Success.Alpha(0.2).Over(theme.SurfaceHover), theme.Success.Alpha(0.2).Over(theme.SurfaceHover)},
						{"selection-fallback", theme.Selection, theme.Selection.Over(theme.Surface)},
						{"transparent-fallback", mui.Transparent, theme.Surface},
					}
					for _, host := range hosts {
						for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
							variants := []struct {
								name      string
								colors    buttonColors
								preferred mui.Color
							}{
								{"quiet/chip/menu/sign/copy/inactive", quietButtonColors(theme, host.input, state, highContrast), theme.Text},
								{"danger", dangerButtonColors(theme, host.input, state, highContrast), theme.Danger},
								{"primary/selected-choice", accentButtonColors(theme, host.input, state, highContrast), theme.AccentText},
							}
							for _, variant := range variants {
								label := fmt.Sprintf("%s/%s/state=%d", host.name, variant.name, state)
								colors := variant.colors
								if colors.fill.A != 255 {
									t.Errorf("%s: fill must be opaque, got %v", label, colors.fill)
								}
								buttonTestRequireContrast(t, label+"/text and inherited icons", colors.ink, colors.fill, 4.5)
								buttonTestRequireContrast(t, label+"/outline-host", colors.outline, host.actual, 3)
								buttonTestRequireContrast(t, label+"/focus-host", colors.focus, host.actual, 3)
								if variant.name != "primary/selected-choice" {
									buttonTestRequireContrast(t, label+"/outline-fill", colors.outline, colors.fill, 3)
								} else {
									want := []mui.Color{theme.Accent, theme.AccentHover, theme.AccentPressed}[state].Over(host.actual)
									if colors.fill != want {
										t.Errorf("%s: accent fill changed: %v, want %v", label, colors.fill, want)
									}
								}
								if buttonTestContrast(variant.preferred, colors.fill) >= 4.5 && colors.ink != variant.preferred {
									t.Errorf("%s: already-readable preferred ink changed: %v -> %v", label, variant.preferred, colors.ink)
								}
								if colors.ink != variant.preferred {
									repairedInk++
								}
								if colors.focus != theme.Focus {
									repairedFocus++
								}
								if highContrast && colors.focus.A != 255 {
									t.Errorf("%s: high-contrast focus lost its opaque alpha: %v", label, colors.focus)
								}
							}
						}
					}
				})
			}
		}
	}
	if palettes != 22 {
		t.Fatalf("covered %d palettes, want all 22", palettes)
	}
	if repairedInk == 0 || repairedFocus == 0 {
		t.Fatalf("repair paths not exercised: ink=%d, focus=%d", repairedInk, repairedFocus)
	}
}

func TestButtonColorsDefaultHostsAndStates(t *testing.T) {
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			theme := themePreview(family, dark)
			highContrast := *theme
			applyPreferences(&highContrast, mui.Preferences{HighContrast: true}, false)
			var previous mui.Color
			for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
				label := fmt.Sprintf("%s/dark=%v/state=%d", family.id, dark, state)
				quiet := quietButtonColors(theme, theme.Background, state, false)
				hc := quietButtonColors(&highContrast, highContrast.Background, state, true)
				for _, host := range []mui.Color{theme.Background, theme.Surface, theme.SurfaceHover} {
					for _, colors := range []buttonColors{quiet, dangerButtonColors(theme, theme.Background, state, false), accentButtonColors(theme, theme.Background, state, false)} {
						buttonTestRequireContrast(t, label+"/default boundary on neutral container", colors.outline, host, 3)
						buttonTestRequireContrast(t, label+"/default focus on neutral container", colors.focus, host, 3)
					}
					if buttonTestContrast(hc.outline, host)+1e-9 < buttonTestContrast(quiet.outline, host) {
						t.Errorf("%s: high-contrast outline became weaker on %v (%.6f < %.6f)", label, host, buttonTestContrast(hc.outline, host), buttonTestContrast(quiet.outline, host))
					}
				}
				if state != buttonNormal {
					delta := max(absButtonByte(quiet.fill.R, previous.R), absButtonByte(quiet.fill.G, previous.G), absButtonByte(quiet.fill.B, previous.B))
					if delta < 4 {
						t.Errorf("%s: state fill changed by only %d levels: %v -> %v", label, delta, previous, quiet.fill)
					}
				}
				previous = quiet.fill
			}
		}
	}
}

func TestButtonColorsExplicitAndSystemAccentHosts(t *testing.T) {
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			for _, hc := range []bool{false, true} {
				theme := themePreview(family, dark)
				applyPreferences(theme, mui.Preferences{HighContrast: hc}, false)
				for _, host := range []mui.Color{mui.RGB(0, 0, 0), mui.RGB(255, 255, 255), mui.Hex("#777777"), mui.Hex("#999999"), theme.Accent, theme.Success} {
					for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
						colors := quietButtonColors(theme, host, state, hc)
						label := fmt.Sprintf("%s/dark=%v/hc=%v/host=%v/state=%d", family.id, dark, hc, host, state)
						buttonTestRequireContrast(t, label+"/text", colors.ink, colors.fill, 4.5)
						buttonTestRequireContrast(t, label+"/outline-host", colors.outline, host, 3)
						buttonTestRequireContrast(t, label+"/outline-fill", colors.outline, colors.fill, 3)
						buttonTestRequireContrast(t, label+"/focus", colors.focus, host, 3)
					}
				}
			}
		}
	}
	for _, dark := range []bool{false, true} {
		for _, accent := range []mui.Color{mui.RGB(0, 0, 0), mui.RGB(255, 255, 255), mui.Hex("#808080"), mui.Hex("#ef4444"), mui.Hex("#facc15"), mui.RGBA(0, 200, 220, 0.5)} {
			for _, hc := range []bool{false, true} {
				theme := mui.LightTheme()
				if dark {
					theme = mui.DarkTheme()
				}
				applyPreferences(theme, mui.Preferences{Accent: accent, HighContrast: hc}, true)
				for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
					colors := accentButtonColors(theme, theme.Background, state, hc)
					label := fmt.Sprintf("system accent=%v/dark=%v/hc=%v/state=%d", accent, dark, hc, state)
					buttonTestRequireContrast(t, label+"/text", colors.ink, colors.fill, 4.5)
					buttonTestRequireContrast(t, label+"/outline", colors.outline, theme.Background, 3)
					buttonTestRequireContrast(t, label+"/focus", colors.focus, theme.Background, 3)
				}
			}
		}
	}
}

func absButtonByte(a, b uint8) int { return absButtonInt(int(a) - int(b)) }
func absButtonInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestControlTextColorMinimalRepair(t *testing.T) {
	white := mui.RGB(255, 255, 255)
	grey := mui.RGB(119, 119, 119)
	if got := buttonTestContrast(grey, white); math.Abs(got-4.478089) > 0.000001 {
		t.Fatalf("WCAG linear-sRGB oracle: #777 on white = %.6f, want 4.478089", got)
	}
	if got := controlTextColor(grey, white); got != mui.RGB(118, 118, 118) {
		t.Errorf("minimal grey repair = %v, want #767676 (not black)", got)
	}

	for _, test := range []struct {
		name            string
		preferred, fill mui.Color
	}{
		{"readable-colored", mui.Hex("#912b22"), white},
		{"readable-alpha", mui.RGBA(0, 0, 0, 0.7), white},
		{"raise-alpha-first", mui.RGBA(0, 0, 0, 0.2), white},
		{"darken-danger", mui.Hex("#ef4444"), white},
		{"lighten-colored", mui.Hex("#1e1e2e"), mui.Hex("#005fb8")},
		{"bright-accent", white, mui.Hex("#88c0d0")},
		{"colored-translucent", mui.RGBA(240, 50, 25, 0.1), mui.Hex("#faf9f5")},
		{"fill-fallback", grey, mui.RGBA(0, 0, 0, 0.2)},
	} {
		t.Run(test.name, func(t *testing.T) {
			preferred, fill := test.preferred, test.fill
			actualFill := fill.Over(white)
			got := controlTextColor(preferred, fill)
			if test.preferred != preferred || test.fill != fill {
				t.Fatal("pure helper mutated inputs")
			}
			buttonTestRequireContrast(t, test.name, got, actualFill, 4.5)
			if buttonTestContrast(preferred, actualFill) >= 4.5 {
				if got != preferred {
					t.Fatalf("readable preferred changed: %v -> %v", preferred, got)
				}
				return
			}
			opaque := preferred
			opaque.A = 255
			if preferred.A != 255 && buttonTestContrast(opaque, actualFill) >= 4.5 {
				if got.R != preferred.R || got.G != preferred.G || got.B != preferred.B || got.A <= preferred.A {
					t.Fatalf("alpha-only repair changed RGB or did not raise alpha: %v -> %v", preferred, got)
				}
				oneLess := got
				oneLess.A--
				if buttonTestContrast(oneLess, actualFill) >= 4.5 {
					t.Errorf("alpha repair was not minimal: %v", got)
				}
			}
			if before, after := buttonTestHue(preferred), buttonTestHue(got); before >= 0 && after >= 0 {
				delta := math.Abs(before - after)
				delta = math.Min(delta, 360-delta)
				if delta > 2 {
					t.Errorf("preferred hue changed %.2f degrees: %v -> %v", delta, preferred, got)
				}
			}
		})
	}
}

func buttonTestHue(c mui.Color) float64 {
	r, g, b := float64(c.R), float64(c.G), float64(c.B)
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	if hi == lo {
		return -1
	}
	var h float64
	switch hi {
	case r:
		h = (g - b) / (hi - lo)
	case g:
		h = 2 + (b-r)/(hi-lo)
	case b:
		h = 4 + (r-g)/(hi-lo)
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h
}

func TestButtonColorsTintedSidebarHosts(t *testing.T) {
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			for _, hc := range []bool{false, true} {
				theme := themePreview(family, dark)
				applyPreferences(theme, mui.Preferences{HighContrast: hc}, false)
				for _, row := range []chatRowState{chatRowSelected, chatRowFinished} {
					base := chatRowBackground(theme, row).Over(theme.Surface)
					for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
						label := fmt.Sprintf("%s/dark=%v/hc=%v/row=%d/state=%d", family.id, dark, hc, row, state)
						colors := quietButtonColorsOn(theme, base, theme.Surface, state, hc)
						if old := quietButtonColors(theme, base, state, hc); colors.fill != old.fill || colors.ink != old.ink {
							t.Errorf("%s: correcting the exterior changed the row tint or ink", label)
						}
						minimum := 3.0
						if hc {
							minimum = 3.5
						}
						buttonTestRequireContrast(t, label+"/text", colors.ink, colors.fill, 4.5)
						for _, host := range []mui.Color{theme.Surface, colors.fill} {
							buttonTestRequireContrast(t, label+"/boundary", colors.outline, host, minimum)
						}
						for _, host := range []mui.Color{theme.Surface, base} {
							buttonTestRequireContrast(t, label+"/focus", colors.focus, host, 3)
						}
					}
				}
			}
		}
	}
}

func TestButtonColorsLinearSRGBAndAlphaRounding(t *testing.T) {
	// Include both sides of the sRGB 0.04045 breakpoint (bytes 10/11),
	// saturated channels and alpha endpoints/intermediate quantization.
	colors := []mui.Color{mui.RGB(0, 0, 0), mui.RGB(255, 255, 255), mui.RGB(10, 11, 40),
		mui.RGB(255, 115, 90), mui.RGB(30, 200, 255), mui.RGB(119, 119, 119)}
	for _, fill := range colors {
		for _, preferred := range colors {
			for _, alpha := range []uint8{0, 1, 17, 64, 127, 128, 200, 254, 255} {
				ink := preferred
				ink.A = alpha
				want := buttonTestContrast(ink, fill)
				if got := controlContrastRatio(ink, fill); math.Abs(got-want) > 1e-10 {
					t.Errorf("linear/alpha oracle: %v on %v = %.12f, want %.12f", ink, fill, got, want)
				}
				buttonTestRequireContrast(t, "repaired alpha/rounded text", controlTextColor(ink, fill), fill, 4.5)
			}
		}
	}
}

func BenchmarkButtonColors(b *testing.B) {
	var themes []*mui.Theme
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			themes = append(themes, themePreview(family, dark))
		}
	}
	for _, variant := range []string{"quiet", "danger", "primary", "tinted-menu"} {
		b.Run(variant, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				theme, state := themes[i%len(themes)], buttonState(i%3)
				switch variant {
				case "quiet":
					quietButtonColors(theme, theme.Background, state, false)
				case "danger":
					dangerButtonColors(theme, theme.Background, state, false)
				case "primary":
					accentButtonColors(theme, theme.Background, state, false)
				default:
					quietButtonColorsOn(theme, theme.Selection.Over(theme.Surface), theme.Surface, state, false)
				}
			}
		})
	}
}
