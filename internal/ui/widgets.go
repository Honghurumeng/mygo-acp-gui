// Shared looks for views built by hand. MyGo has no style sheets: a widget is
// a function that styles its elements once and is called wherever it shows, so
// the helpers here keep the repeated paddings, colors and sizes in one place.
// Layout and content stay with the caller; these only encode the project's
// small visual vocabulary.

package ui

import (
	"fmt"
	"sync"

	mui "github.com/egoist/mygo/ui"
)

// mutedText is secondary text in the theme's muted color. It returns the
// element so callers add their own size, Selectable, Grow or Tooltip.
func mutedText(c *mui.Context, text string, size float32) mui.Element {
	return mui.Text(c, text).FontSize(size).TextColor(c.Theme().TextMuted)
}

// caption is a one-line 9px muted label: counts, statuses and micro hints.
func caption(c *mui.Context, text string) mui.Element {
	return mutedText(c, text, 9).SingleLine()
}

// sectionLabel is the bold 9px heading of a group of rows or options.
// Callers add padding, Grow or a count beside it.
func sectionLabel(c *mui.Context, text string) mui.Element {
	return mui.Text(c, text).FontSize(9).Bold().TextColor(c.Theme().TextMuted)
}

// expandArrow is the disclosure marker: two round-capped strokes meeting at
// a point, aimed right while closed and down while open. It is painted into
// a square box instead of a glyph, so the rows that use it keep their indent,
// gap and height when the arrow turns: ▸ and ▾ advance and center differently
// across fonts, and the solid triangles read heavier than the text beside
// them. size is the box's side, matched to the area's scaled font size.
func expandArrow(c *mui.Context, open bool, size float32) mui.Element {
	ink := c.Theme().TextMuted
	// The chevron opens to 110° at its tip, an obtuse angle: the arms reach
	// 0.35 as far along the pointing direction as they do across it. Its
	// drawing spans 90% of the box, so the marker sits a touch lighter in
	// the row than the square it reserves. The stroke stays visible at the
	// smallest sizes.
	across := size * 0.27
	along := across * 0.35
	stroke := max(float32(1.2), size*0.12)
	return mui.Box(c).Size(size, size).Shrink(0).AlignSelf(mui.Center).AccessHidden(true).
		Draw(func(p *mui.Painter, r mui.Rect) {
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			var pts [][2]float32
			if open {
				pts = [][2]float32{{cx - across, cy - along}, {cx, cy + along}, {cx + across, cy - along}}
			} else {
				pts = [][2]float32{{cx - along, cy - across}, {cx + along, cy}, {cx - along, cy + across}}
			}
			p.StrokePolyline(pts, stroke, ink)
		})
}

// surfaceCard applies the panel look shared by chat cards and attachment
// rows: rounded corners on the theme's surface, no border. Callers keep their
// own layout (gap, padding, direction) and add children afterwards.
func surfaceCard(c *mui.Context, e mui.Element) mui.Element {
	return e.Radius(8).Background(c.Theme().Surface)
}

// sunkenSurface is the icon rail's background: the panel surface one step
// deeper, so the rail reads as a groove beside the right column instead of
// continuing it. It is derived rather than stored in every palette: mixing
// toward black deepens all theme families in both appearances, where a
// palette's own background can sit on either side of its surface. Dark
// surfaces have a smaller range below them, so they take a larger share to
// stay visible next to the panel.
func sunkenSurface(t *mui.Theme) mui.Color {
	amount := float32(0.07)
	if t.Dark {
		amount = 0.18
	}
	return t.Surface.Mix(mui.Color{A: 255}, amount)
}

// buttonBase only supplies compact geometry and the accessible label. Lists
// and the icon rail also use it, so outlines/fills belong to the decorators,
// never this base. Standalone variants subtract their 1 DIP border from the
// padding to keep the original footprint and 8 DIP corners.
func buttonBase(c *mui.Context, label string) mui.Element {
	b := mui.ButtonBase(c).Padding(4, 6).Radius(8)
	if label != "" {
		b.Label(label)
	}
	return b
}

func styleButtonColors(b mui.Element, colors buttonColors) mui.Element {
	// Keep the border width in every state, including inactive windows.
	// MyGo owns focus visibility and disabled dimming; do not dim here.
	return b.Background(colors.fill).Border(1, colors.outline).
		TextColor(colors.ink).FocusRingColor(colors.focus)
}

// styleQuietButton decorates an already-created buttonBase, without making
// an element or adding children. host is the actual opaque container color;
// unknown translucent hosts fall back to composition over Surface. Explicit
// child TextColor/Draw inks still override the inherited, corrected ink.
func styleQuietButton(c *mui.Context, b mui.Element, host mui.Color) mui.Element {
	return styleButtonColors(b, quietButtonColors(c.Theme(), host, buttonStateOf(b), c.Preferences().HighContrast))
}

// quietButton is a compact, lightly filled pill with a thin readable outline
// and distinct hover/pressed states. Use styleQuietButton for a special host.
func quietButton(c *mui.Context, label string) mui.Element {
	b := quietButtonBase(c, label)
	b.Children(func() { mui.Text(c, label) })
	return b
}

// quietButtonBase leaves the face to the caller; text and currentColor icons
// inherit its state-corrected ink. The label still names the action.
func quietButtonBase(c *mui.Context, label string) mui.Element {
	b := buttonBase(c, label).Padding(3, 5)
	return styleQuietButton(c, b, c.Theme().Background)
}

// iconButtonInset is the room a square icon button keeps on each side of its
// glyph: quietButtonBase's 3 DIP vertical padding plus the 1 DIP outline.
const iconButtonInset float32 = 4

// squareIconButton is quietButtonBase for a face that is one icon. The text
// padding gives way to one inset on every side, so the box keeps the height
// it had and stops being four DIP wider than tall. The box follows the glyph,
// which keeps it square at every chat font scale.
func squareIconButton(c *mui.Context, label string, glyph float32) mui.Element {
	box := glyph + 2*iconButtonInset
	return quietButtonBase(c, label).Size(box, box).Padding(0).Shrink(0).Center()
}

// signButton is a quiet button whose face is a drawn + or −, for the font
// size steppers, the preview's zoom controls and the add/remove actions.
// plus picks the shape; size follows the area's scaled font size, as
// expandArrow's box does.
func signButton(c *mui.Context, label string, plus bool, size float32) mui.Element {
	b := quietButtonBase(c, label)
	b.Children(func() { signGlyph(c, size, plus) })
	return b
}

var signGlyphIcons = parseSignGlyphIcons(12)
var smallSignGlyphIcons sync.Map // float32 size -> [2]*mui.SVG

func parseSignGlyphIcons(stroke float32) [2]*mui.SVG {
	var icons [2]*mui.SVG
	for i, path := range []string{"M23 50H77", "M23 50H77M50 23V77"} {
		icons[i] = mui.MustParseSVG([]byte(fmt.Sprintf(
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="%s" fill="none" stroke="currentColor" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/></svg>`, path, stroke)))
	}
	return icons
}

// signGlyph preserves the two round-capped strokes spanning 54% of a square,
// with max(1.2, size*0.12) weight. SVG currentColor, unlike a captured Draw
// color, inherits the button's corrected ink and any later host decoration.
func signGlyph(c *mui.Context, size float32, plus bool) mui.Element {
	icons := signGlyphIcons
	if size > 0 && size < 10 {
		// Only unusually small glyphs need another stroke ratio. Parse once
		// per size, not each frame, while retaining the minimum 1.2 DIP line.
		cached, ok := smallSignGlyphIcons.Load(size)
		if !ok {
			cached, _ = smallSignGlyphIcons.LoadOrStore(size, parseSignGlyphIcons(120/size))
		}
		icons = cached.([2]*mui.SVG)
	}
	index := 0
	if plus {
		index = 1
	}
	return mui.Icon(c, icons[index]).Size(size, size).Shrink(0).
		AlignSelf(mui.Center).AccessHidden(true)
}

// primaryButton preserves the accent fills and minimally corrects each
// state's ink. An inactive window uses the outlined neutral variant instead
// of a Surface fill that can disappear into its container.
func primaryButton(c *mui.Context, label string) mui.Element {
	t := c.Theme()
	if !c.WindowActive() && t.InactiveAccent != t.Accent {
		return quietButton(c, label)
	}
	b := buttonBase(c, label).Padding(3, 5)
	styleButtonColors(b, accentButtonColors(t, t.Background, buttonStateOf(b), c.Preferences().HighContrast))
	b.Children(func() { mui.Text(c, label) })
	return b
}

// choiceButton is a complete text button for a persistent choice, not a main
// action. Selection keeps its accent even in an inactive window. The caller
// adds Role/AccessSelected (tab, radio, etc.) appropriate to its semantics.
func choiceButton(c *mui.Context, label string, selected bool) mui.Element {
	if !selected {
		return quietButton(c, label)
	}
	b := buttonBase(c, label).Padding(3, 5)
	styleButtonColors(b, accentButtonColors(c.Theme(), c.Theme().Background, buttonStateOf(b), c.Preferences().HighContrast))
	b.Children(func() { mui.Text(c, label) })
	return b
}

// dangerButton uses the quiet fill with hue-preserving, contrast-corrected
// danger ink and outline, rather than the palette's untested raw red.
func dangerButton(c *mui.Context, label string) mui.Element {
	b := buttonBase(c, label).Padding(3, 5)
	styleButtonColors(b, dangerButtonColors(c.Theme(), c.Theme().Background, buttonStateOf(b), c.Preferences().HighContrast))
	b.Children(func() { mui.Text(c, label) })
	return b
}

// chipBase is the clickable composer pill: the same outlined states, with
// tighter padding (including the border) and inherited readable ink.
func chipBase(c *mui.Context) mui.Element {
	chip := buttonBase(c, "").Padding(2, 7).Gap(3)
	return styleQuietButton(c, chip, c.Theme().Background)
}

// composerControlHeight is the base height of every control in the
// composer's action row. The row mixes an icon, chips and text buttons at
// different font sizes; one scaled height keeps their edges lined up.
const composerControlHeight = 22

// menuTrigger is the "⋯" row action that opens a popover. background is its
// actual host (compose selected/tinted row colors over their backdrop first).
// The dots inherit the corrected ink instead of overriding it with TextMuted.
func menuTrigger(c *mui.Context, label string, background mui.Color, size float32) mui.Element {
	return tintedMenuTrigger(c, label, background, background, size)
}

// tintedMenuTrigger retains a row's tint without mistaking it for the menu's
// exterior. In the sidebar the tinted row button and menu are siblings; Surface
// is still what touches the menu outline and keyboard focus ring.
func tintedMenuTrigger(c *mui.Context, label string, tint, host mui.Color, size float32) mui.Element {
	menu := buttonBase(c, label).Padding(3, 5)
	styleButtonColors(menu, quietButtonColorsOn(c.Theme(), tint, host, buttonStateOf(menu), c.Preferences().HighContrast))
	menu.Children(func() { mui.Text(c, "⋯").FontSize(size) })
	return menu
}
