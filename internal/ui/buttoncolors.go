package ui

import (
	"math"

	mui "github.com/egoist/mygo/ui"
)

const (
	controlTextContrast    = 4.5
	controlOutlineContrast = 3.0
)

type buttonState uint8

const (
	buttonNormal buttonState = iota
	buttonHover
	buttonPressed
)

type buttonColors struct {
	fill, outline, ink, focus mui.Color
}

func buttonStateOf(b mui.Element) buttonState {
	switch {
	case b.Pressed():
		return buttonPressed
	case b.Hovered():
		return buttonHover
	default:
		return buttonNormal
	}
}

// controlTextColor keeps preferred if its rendered contrast is already 4.5:1.
// Otherwise it first raises alpha, then makes the smallest sRGB mix toward
// black or white that passes, preserving the preferred hue rather than
// unconditionally replacing colored text with black/white. fill must be the
// actual opaque background; a translucent fill has a deterministic white
// fallback, not knowledge of the caller's containers.
func controlTextColor(preferred, fill mui.Color) mui.Color {
	if fill.A != 255 {
		fill = fill.Over(mui.RGB(255, 255, 255))
	}
	return controlContrastColor(preferred, controlTextContrast, fill)
}

// controlHost flattens an unknown translucent host over Surface. Callers that
// know the real backdrop should composite it themselves before styling.
func controlHost(t *mui.Theme, host mui.Color) mui.Color {
	if host.A == 255 {
		return host
	}
	background := t.Background.Over(mui.RGB(255, 255, 255))
	return host.Over(t.Surface.Over(background))
}

// A default button can appear on any of these adjacent neutral containers.
// A special, explicit host (selected/tinted rows, for example) instead uses
// only its real backdrop, not unrelated colors elsewhere in the window.
func controlHostColors(t *mui.Theme, host mui.Color) [4]mui.Color {
	background := t.Background.Over(mui.RGB(255, 255, 255))
	surface := t.Surface.Over(background)
	hover := t.SurfaceHover.Over(surface)
	if host == background || host == surface || host == hover {
		return [4]mui.Color{host, background, surface, hover}
	}
	return [4]mui.Color{host, host, host, host}
}

func controlBoundaryContrast(highContrast bool) float64 {
	if highContrast {
		// Keep high-contrast boundaries meaningfully stronger than a normal
		// 3:1 repair, not merely a differently rounded threshold color.
		return controlOutlineContrast + 0.5
	}
	return controlOutlineContrast
}

func quietButtonColors(t *mui.Theme, host mui.Color, state buttonState, highContrast bool) buttonColors {
	return quietButtonColorsOn(t, host, host, state, highContrast)
}

// quietButtonColorsOn separates a tinted fill's base from its actual exterior.
// A sidebar row's menu is a sibling of the tinted conversation button, not its
// child: it keeps the row tint but its outline/focus must contrast with Surface.
func quietButtonColorsOn(t *mui.Theme, base, host mui.Color, state buttonState, highContrast bool) buttonColors {
	base, host = controlHost(t, base), controlHost(t, host)
	hosts := controlHostColors(t, host)
	// Derive the states from the base, not SurfaceHover/Pressed: those may
	// already be the container's fill, or be almost equal to Background.
	amount := float32(0.04)
	switch state {
	case buttonHover:
		amount = 0.09
	case buttonPressed:
		amount = 0.15
	}
	direction := controlTextColor(t.Text, base)
	direction.A = 255
	fill := base.Mix(direction, amount)
	return buttonColors{
		fill: fill,
		ink:  controlTextColor(t.Text, fill),
		outline: controlContrastColor(t.Border, controlBoundaryContrast(highContrast),
			fill, hosts[0], hosts[1], hosts[2], hosts[3]),
		focus: controlContrastColor(t.Focus, controlOutlineContrast, base, hosts[0], hosts[1], hosts[2], hosts[3]),
	}
}

func dangerButtonColors(t *mui.Theme, host mui.Color, state buttonState, highContrast bool) buttonColors {
	colors := quietButtonColors(t, host, state, highContrast)
	hosts := controlHostColors(t, controlHost(t, host))
	colors.ink = controlTextColor(t.Danger, colors.fill)
	colors.outline = controlContrastColor(t.Danger, controlBoundaryContrast(highContrast),
		colors.fill, hosts[0], hosts[1], hosts[2], hosts[3])
	return colors
}

func accentButtonColors(t *mui.Theme, host mui.Color, state buttonState, highContrast bool) buttonColors {
	host = controlHost(t, host)
	hosts := controlHostColors(t, host)
	fill := t.Accent
	switch state {
	case buttonHover:
		fill = t.AccentHover
	case buttonPressed:
		fill = t.AccentPressed
	}
	fill = fill.Over(host)
	return buttonColors{
		fill:    fill,
		ink:     controlTextColor(t.AccentText, fill),
		outline: controlContrastColor(fill, controlBoundaryContrast(highContrast), hosts[:]...),
		focus:   controlContrastColor(t.Focus, controlOutlineContrast, hosts[:]...),
	}
}

var controlLinearSRGB = func() [256]float64 {
	var values [256]float64
	for i := range values {
		values[i] = linearControlChannel(float64(i) / 255)
	}
	return values
}()

func linearControlChannel(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func controlLuminance(c mui.Color) float64 {
	return 0.2126*controlLinearSRGB[c.R] + 0.7152*controlLinearSRGB[c.G] + 0.0722*controlLinearSRGB[c.B]
}

func controlLuminanceContrast(a, b float64) float64 {
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}

// Contrast is measured after straight-alpha composition in encoded sRGB,
// then linearization. Check both continuous and byte-rounded composition so
// a threshold repair does not fail when the renderer quantizes the result.
func controlContrastRatio(ink, fill mui.Color) float64 {
	background := controlLuminance(fill)
	ratio := controlLuminanceContrast(controlLuminance(ink.Over(fill)), background)
	if ink.A == 255 {
		return ratio
	}
	a := float64(ink.A) / 255
	channel := func(fg, bg uint8) float64 {
		return linearControlChannel((float64(fg)*a + float64(bg)*(1-a)) / 255)
	}
	luminance := 0.2126*channel(ink.R, fill.R) + 0.7152*channel(ink.G, fill.G) + 0.0722*channel(ink.B, fill.B)
	return min(ratio, controlLuminanceContrast(luminance, background))
}

func controlContrastColor(preferred mui.Color, ratio float64, fills ...mui.Color) mui.Color {
	passes := func(ink mui.Color) bool {
		for _, fill := range fills {
			if controlContrastRatio(ink, fill) < ratio {
				return false
			}
		}
		return true
	}
	if passes(preferred) {
		return preferred
	}
	opaque := preferred
	opaque.A = 255
	if preferred.A != 255 && passes(opaque) {
		lo, hi := int(preferred.A), 255
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			candidate := opaque
			candidate.A = uint8(mid)
			if passes(candidate) {
				hi = mid
			} else {
				lo = mid
			}
		}
		opaque.A = uint8(hi)
		return opaque
	}

	best, distance := opaque, math.Inf(1)
	for _, target := range []mui.Color{mui.RGB(0, 0, 0), mui.RGB(255, 255, 255)} {
		lo, hi := float32(0), float32(1)
		if !passes(target) {
			// Several different backgrounds can have an intermediate valid
			// interval even though an endpoint fails (e.g. black and white).
			found := false
			for step := 1; step <= 255; step++ {
				hi = float32(step) / 255
				if passes(opaque.Mix(target, hi)) {
					lo = float32(step-1) / 255
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		candidate := opaque.Mix(target, hi)
		for i := 0; i < 16; i++ {
			mid := (lo + hi) / 2
			next := opaque.Mix(target, mid)
			if passes(next) {
				hi, candidate = mid, next
			} else {
				lo = mid
			}
		}
		dr, dg, db := float64(candidate.R)-float64(opaque.R), float64(candidate.G)-float64(opaque.G), float64(candidate.B)-float64(opaque.B)
		if d := dr*dr + dg*dg + db*db; d < distance {
			best, distance = candidate, d
		}
	}
	// Text has one background, which always admits black or white at 4.5.
	// Button boundaries have nearby host/fill colors, which admit 3:1 too.
	return best
}
