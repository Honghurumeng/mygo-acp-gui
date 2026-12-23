package ui

import (
	"fmt"
	"log"
	"strconv"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// protolabTab is the rail entry of the full-width Protolab panel. It is not a
// right-column tab: when open, Protolab takes the whole width beside the rail.
const protolabTab = "protolab"

// attachProtolab creates the window's embedded web view once. The view loads
// the embedded Protolab web UI as the app's frontend and calls Go through the
// bound Protolab service (no HTTP server, no port). It lives as long as the
// window; a reopened window gets a fresh one while the store stays in memory.
func (a *App) attachProtolab(win *mygo.Window) {
	if win == nil {
		return
	}
	if a.protolabView != nil && !a.protolabView.IsDestroyed() {
		return
	}
	theme := normalizeAppearance(a.Appearance)
	if theme == "" {
		theme = AppearanceSystem
	}
	view, err := win.NewWebView(mygo.WebViewOptions{
		URL: "/?hostTheme=" + theme,
	})
	if err != nil {
		log.Printf("protolab web view: %v", err)
		return
	}
	a.protolabView = view
	a.protolabHostTheme = theme
	// The view shows the web view once it lays out; ask for a frame in case
	// the window already drew before the view existed.
	win.Invalidate()
}

// toggleProtolab switches the full-width Protolab panel. Opening it closes
// the Git/Files overlays so no floating card sits over the web page.
func (a *App) toggleProtolab() {
	if a.ProtolabOpen {
		a.ProtolabOpen = false
		return
	}
	a.ProtolabOpen = true
	a.closeGitOverlays()
	a.closeFileDialogs()
	a.closeFileViewer()
}

// leaveProtolabTo switches from Protolab to a right-column tab.
func (a *App) leaveProtolabTo(tab string) {
	a.ProtolabOpen = false
	a.GitPanelOpen = true
	a.setRightTab(tab)
}

// protolabPanel draws the full-width panel: a native title bar with a back
// button, then the embedded web view. It is absolutely positioned over the
// conversation column (stopping at the rail) so the chat underneath keeps
// its state; without a window (tests) it shows a placeholder instead of the
// page.
func (a *App) protolabPanel(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Absolute().Left(0).Top(0).Right(rightRailWidth).Bottom(0).
		Background(t.Background).Children(func() {
		mui.Row(c).Height(60).Gap(8).Padding(0, 16).AlignItems(mui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			back := quietButtonBase(c, T("Back to chat")).Size(26, 26).Padding(0).Shrink(0).Center().
				Tooltip(T("Back to chat"))
			back.Children(func() {
				mui.Icon(c, chevronLeftIcon).Size(16, 16).Shrink(0).AccessHidden(true)
			})
			if back.Clicked() {
				a.ProtolabOpen = false
			}
			mui.Text(c, "Protolab").FontSize(15).Bold().Grow(1)
		})
		if a.protolabView == nil || a.protolabView.IsDestroyed() {
			mui.Column(c).Grow(1).Center().Children(func() {
				mutedText(c, T("Protolab is unavailable in this window."), 12)
			})
			return
		}
		a.syncProtolabTheme(c)
		mui.WebView(c, a.protolabView).Grow(1)
	})
}

// syncProtolabTheme hands the resolved appearance to the page when it
// changes while the panel is open. The initial value travels in the URL.
func (a *App) syncProtolabTheme(c *mui.Context) {
	theme := "light"
	if a.effectiveDark(c) {
		theme = "dark"
	}
	if theme == a.protolabHostTheme {
		return
	}
	a.protolabHostTheme = theme
	js := fmt.Sprintf(`window.__protolabHost && window.__protolabHost({theme:%s})`, strconv.Quote(theme))
	if _, err := a.protolabView.Page().Eval(js); err != nil {
		log.Printf("protolab theme: %v", err)
	}
}
