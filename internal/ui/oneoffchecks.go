package ui

import (
	"context"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/settings"
)

// An endpoint's catalog does not depend on the selected (or manually typed)
// model. Keep its snapshot comparable without exposing credentials in a key.
func oneOffModelsSource(config settings.OneOff) settings.OneOff {
	config = config.Normalize()
	config.Protocol = config.EffectiveProtocol()
	config.Model = ""
	return config
}

// Editing the endpoint invalidates its catalog; editing only the model keeps
// the catalog. Both invalidate the test. Requests belong to a draft generation
// so reopening or clearing settings cannot be undone by an old response.
func (a *App) oneOffDraftChanged(endpointChanged bool) {
	a.OneOffNotice = ""
	if endpointChanged {
		a.oneOffModelsVersion++
		if a.oneOffModelsCancel != nil {
			a.oneOffModelsCancel()
			a.oneOffModelsCancel = nil
		}
		a.OneOffModels = nil
		a.OneOffModelsBusy = false
		a.OneOffModelsNotice = ""
	}
	a.oneOffTestVersion++
	if a.oneOffTestCancel != nil {
		a.oneOffTestCancel()
		a.oneOffTestCancel = nil
	}
	a.OneOffTestBusy = false
	a.OneOffTestNotice = ""
	a.OneOffTestResult = ""
}

func (a *App) fetchOneOffModels() {
	if a == nil || a.closed.Load() || a.OneOffModelsBusy {
		return
	}
	if err := a.OneOffDraft.ValidateModelList(); err != nil {
		a.OneOffModelsNotice = "⚠ " + oneOffError(err)
		return
	}
	config := a.OneOffDraft.Normalize()
	source := oneOffModelsSource(config)
	a.oneOffModelsVersion++
	version := a.oneOffModelsVersion
	a.OneOffModelsBusy = true
	a.OneOffModelsNotice = ""
	ctx, cancel := context.WithTimeout(a.lifeCtx, oneshot.DefaultModelsTimeout)
	a.oneOffModelsCancel = cancel
	list := a.oneOffListModels
	if list == nil {
		list = oneshot.ListModels
	}
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		models, err := list(ctx, config)
		a.Post(func() {
			if a.closed.Load() || version != a.oneOffModelsVersion {
				return
			}
			a.OneOffModelsBusy = false
			a.oneOffModelsCancel = nil
			if source != oneOffModelsSource(a.OneOffDraft) {
				return
			}
			switch {
			case err != nil:
				a.OneOffModelsNotice = "⚠ " + Tf("Could not fetch models: %s. You can still type a model id.", oneOffError(err))
			case len(models) == 0:
				a.OneOffModels = nil
				a.OneOffModelsNotice = T("The endpoint returned no models. Type a model id to use it.")
			default:
				a.OneOffModels = models
				a.OneOffModelsNotice = Tf("Loaded %d models. Select one below or type a model id.", len(models))
			}
		})
	}()
}

func (a *App) oneOffModelSettings(c *mui.Context) {
	mui.Column(c).Gap(4).Children(func() {
		settingsHeading(c, T("Model"), T("Fetch the endpoint's model list and select one, or type the exact model id. Manual input works even when the endpoint has no model-list API. No provider prefix is added to the request."))
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			fetch := quietButton(c, T("Fetch models"))
			fetch.Disabled(a.OneOffModelsBusy)
			if fetch.Clicked() {
				a.fetchOneOffModels()
			}
			if a.OneOffModelsBusy {
				mui.Spinner(c)
				mutedText(c, T("Fetching models…"), 10)
			}
		})
		a.oneOffModelSelect(c)
		if mui.TextInput(c, &a.OneOffDraft.Model).Label(T("Model")).
			Placeholder(a.oneOffModelPlaceholder()).Changed() {
			a.oneOffDraftChanged(false)
		}
		mutedText(c, T("You can always enter or edit the model id manually."), 9)
		oneOffSettingsNotice(c, a.OneOffModelsNotice)
	})
}

func (a *App) oneOffModelSelect(c *mui.Context) {
	t := c.Theme()
	sel := mui.SelectBase(c, &a.OneOffDraft.Model)
	sel.Trigger.FillWidth().Gap(8).Padding(5, 8).Radius(6).
		Label(T("Fetched models")).Disabled(len(a.OneOffModels) == 0)
	styleQuietButton(c, sel.Trigger, t.Background).Children(func() {
		label := strings.TrimSpace(a.OneOffDraft.Model)
		if label == "" {
			label = T("Select a model")
		}
		mui.Text(c, label).FontSize(11).Grow(1).MinWidth(0).SingleLine()
		expandArrow(c, true, 10)
	})
	if len(a.OneOffModels) == 0 {
		sel.SetOpen(false)
	}
	sel.Popup(func(panel mui.Element) {
		panel.Width(max(sel.Trigger.Bounds().W, 220)).Padding(4).Radius(8).
			Background(t.Background).Border(1, t.Border)
		mui.Scroll(c).MaxHeight(220).Children(func() {
			mui.Column(c).FillWidth().Gap(1).Children(func() {
				for _, id := range a.OneOffModels {
					c.Key(id)
					item := sel.Item(id).FillWidth().Gap(8).Padding(6, 8).Radius(5).Label(id)
					if item.Highlighted() {
						item.Background(t.SurfaceHover)
					}
					item.Children(func() {
						mui.Text(c, id).FontSize(11).Grow(1).MinWidth(0).SingleLine().Tooltip(id)
						if id == a.OneOffDraft.Model {
							mui.Icon(c, checkIcon).Size(12, 12)
						}
					})
				}
			})
		})
	})
	if sel.Trigger.Changed() {
		a.oneOffDraftChanged(false)
	}
}

func oneOffAPITestPrompt() string {
	return T("What is 2 + 3? Answer in one short sentence.")
}

// A real, small generation request checks the native API and selected model,
// not just reachability or whether an endpoint accepts a greeting. Use the
// unsaved draft, never mutate saved settings, and account for consumed usage.
func (a *App) testOneOffAPI() {
	if a == nil || a.closed.Load() || a.OneOffTestBusy {
		return
	}
	if err := a.OneOffDraft.Validate(); err != nil {
		a.OneOffTestNotice = "⚠ " + oneOffError(err)
		a.OneOffTestResult = ""
		return
	}
	startedAt := time.Now()
	request := oneshot.Request{
		Config:  a.OneOffDraft.Normalize(),
		Prompt:  oneOffAPITestPrompt(),
		Timeout: oneshot.DefaultTimeout,
		Job:     oneshot.JobAPITest,
	}
	a.oneOffTestVersion++
	version := a.oneOffTestVersion
	a.OneOffTestBusy = true
	a.OneOffTestNotice = ""
	a.OneOffTestResult = ""
	ctx, cancel := context.WithTimeout(a.lifeCtx, request.Timeout)
	a.oneOffTestCancel = cancel
	run := a.oneOffRun
	if run == nil {
		run = oneshot.RunResult
	}
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		result, err := run(ctx, request)
		a.Post(func() {
			if a.closed.Load() {
				return
			}
			text := strings.TrimSpace(result.Text)
			// A completed call still consumed usage even if a subsequent edit
			// has made its reply irrelevant to the current settings draft.
			if err == nil && text != "" {
				a.recordOneOff(request.Kind(), result, startedAt)
			}
			if version != a.oneOffTestVersion {
				return
			}
			a.OneOffTestBusy = false
			a.oneOffTestCancel = nil
			if request.Config != a.OneOffDraft.Normalize() {
				return
			}
			if err != nil {
				a.OneOffTestNotice = "⚠ " + Tf("API test failed: %s", oneOffError(err))
				return
			}
			if text == "" {
				a.OneOffTestNotice = "⚠ " + T("The one-off API returned no text.")
				return
			}
			duration := result.DurationMs
			if duration <= 0 {
				duration = time.Since(startedAt).Milliseconds()
			}
			a.OneOffTestNotice = Tf("Test succeeded (%d ms).", duration)
			a.OneOffTestResult = truncate(text, 2000)
		})
	}()
}

func (a *App) oneOffTestSettings(c *mui.Context) {
	mui.Column(c).Gap(4).Children(func() {
		settingsHeading(c, T("API test"), T("Send a short question to check the API URL, key and model, then show the actual response."))
		mutedText(c, T("Test uses the current unsaved settings and may consume tokens. It does not save configuration."), 9)
		mutedText(c, Tf("Test question: %s", oneOffAPITestPrompt()), 9)
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			test := quietButton(c, T("Test API"))
			test.Disabled(a.OneOffTestBusy)
			if test.Clicked() {
				a.testOneOffAPI()
			}
			if a.OneOffTestBusy {
				mui.Spinner(c)
				mutedText(c, T("Testing API…"), 10)
			}
		})
		oneOffSettingsNotice(c, a.OneOffTestNotice)
		if a.OneOffTestResult != "" {
			surfaceCard(c, mui.Column(c).Gap(2).FillWidth().Padding(6, 8)).Children(func() {
				mutedText(c, T("Test response"), 9)
				mui.Text(c, a.OneOffTestResult).FontSize(11).Selectable()
			})
		}
	})
}

func oneOffSettingsNotice(c *mui.Context, notice string) {
	if notice = strings.TrimSpace(notice); notice != "" {
		text := mutedText(c, notice, 10).Selectable()
		if strings.HasPrefix(notice, "⚠") {
			text.TextColor(c.Theme().Danger)
		}
	}
}
