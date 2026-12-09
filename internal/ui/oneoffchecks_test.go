package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/settings"
)

// Exercise the real modal's scrollable pane, not only the API helpers.
func oneOffClickControl(t *testing.T, tt *mui.Tester, label string) {
	t.Helper()
	info, ok := tt.Access(label)
	for step := 0; ok && (info.Offscreen || info.Bounds.H < 16) && step < 40; step++ {
		tt.Scroll(650, 400, 0, 40)
		tt.Frame()
		info, ok = tt.Access(label)
	}
	if !ok || info.Offscreen || info.Bounds.H < 16 {
		t.Fatalf("control %q is not reachable: %+v; texts: %q", label, info, tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func oneOffChecksTester(app *App) *mui.Tester {
	return mui.NewTester(func(c *mui.Context) {
		mui.Column(c).Fill().Padding(16).Background(c.Theme().Background).Children(func() {
			app.oneOffSettings(c)
		})
	}, 700, 900)
}

func oneOffNativeTestAnswer(protocol oneshot.Protocol, text string) string {
	switch protocol {
	case oneshot.ProtocolAnthropic:
		return fmt.Sprintf(`{"model":"actual-api-model","content":[{"type":"text","text":%q}],"usage":{"input_tokens":10,"output_tokens":2}}`, text)
	case oneshot.ProtocolGemini:
		return fmt.Sprintf(`{"modelVersion":"actual-api-model","candidates":[{"content":{"parts":[{"text":%q}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}}`, text)
	default:
		return fmt.Sprintf(`{"model":"actual-api-model","choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`, text)
	}
}

func TestOneOffSettingsFetchSelectAndTestNativeAPI(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, protocol := range oneshot.ProtocolOptions() {
			t.Run(language+"/"+string(protocol), func(t *testing.T) {
				i18n.Set(language)
				prompt := oneOffAPITestPrompt()
				const reply = "2 + 3 = 5."
				var fetches, tests atomic.Int32
				version, route, auth, key := "/v1", "/chat/completions", "Authorization", "Bearer local-key"
				catalog := `{"data":[{"id":"vendor/listed-model"},{"id":"vendor/alpha"}]}`
				switch protocol {
				case oneshot.ProtocolAnthropic:
					route, auth, key = "/messages", "x-api-key", "local-key"
				case oneshot.ProtocolGemini:
					version, route, auth, key = "/v1beta", "/models/vendor/listed-model:generateContent", "x-goog-api-key", "local-key"
					catalog = `{"models":[{"name":"models/vendor/listed-model","supportedGenerationMethods":["generateContent"]},{"name":"models/vendor/alpha"}]}`
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get(auth) != key {
						t.Errorf("native credentials missing: %v", r.Header)
					}
					if r.URL.Query().Get("channel") != "test" {
						t.Errorf("query was dropped: %s", r.URL.RawQuery)
					}
					w.Header().Set("Content-Type", "application/json")
					if r.Method == http.MethodGet && r.URL.Path == version+"/models" {
						fetches.Add(1)
						_, _ = io.WriteString(w, catalog)
						return
					}
					tests.Add(1)
					if r.Method != http.MethodPost || r.URL.Path != version+route {
						t.Errorf("wrong API test method/path: %s %s", r.Method, r.URL.Path)
					}
					body, err := io.ReadAll(r.Body)
					if err != nil || !strings.Contains(string(body), prompt) || strings.Contains(strings.ToLower(string(body)), "hello") ||
						strings.Contains(string(body), `"tools"`) || strings.Contains(string(body), "local-key") {
						t.Errorf("test is not a brief native question: %s, error=%v", body, err)
					}
					if protocol != oneshot.ProtocolGemini && !strings.Contains(string(body), `"model":"vendor/listed-model"`) {
						t.Errorf("selected model not used: %s", body)
					}
					_, _ = io.WriteString(w, oneOffNativeTestAnswer(protocol, reply))
				}))
				defer server.Close()
				app, tt := newOneOffSettingsApp(t)
				app.Language = language
				app.applyLanguage()
				app.openSettings()
				app.SettingsSection = settingsSectionOneOff
				tt.Frame()
				if err := tt.Click(oneOffProtocolLabel(protocol)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				oneOffSetField(t, tt, T("Base URL"), server.URL+version+"?channel=test")
				oneOffSetField(t, tt, T("API key"), "local-key")
				oneOffClickControl(t, tt, T("Fetch models"))
				waitFor(t, app, tt, func() bool { return !app.OneOffModelsBusy })
				if !reflect.DeepEqual(app.OneOffModels, []string{"vendor/alpha", "vendor/listed-model"}) ||
					app.OneOffDraft.Model != "" || app.OneOff != (settings.OneOff{}) || fetches.Load() != 1 {
					t.Fatalf("catalog changed configuration/selected automatically: %v, draft=%+v, notice=%q", app.OneOffModels, app.OneOffDraft, app.OneOffModelsNotice)
				}
				oneOffClickControl(t, tt, T("Fetched models"))
				if info, ok := tt.AccessByRole(mui.RoleOption, "vendor/listed-model"); !ok || info.Offscreen {
					t.Fatalf("fetched model is not in a reachable dropdown: %+v", info)
				}
				if err := tt.Click("vendor/listed-model"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if app.OneOffDraft.Model != "vendor/listed-model" || app.OneOff != (settings.OneOff{}) {
					t.Fatalf("dropdown did not update only the editable model: %+v", app.OneOffDraft)
				}
				oneOffClickControl(t, tt, T("Test API"))
				waitFor(t, app, tt, func() bool { return !app.OneOffTestBusy })
				if app.OneOffTestResult != reply || app.OneOffTestNotice == "" || strings.HasPrefix(app.OneOffTestNotice, "⚠") ||
					!tt.HasText(T("Test response")) || !tt.HasText(reply) || tests.Load() != 1 {
					t.Fatalf("API test failed: result=%q, notice=%q, tests=%d", app.OneOffTestResult, app.OneOffTestNotice, tests.Load())
				}
				if app.OneOff != (settings.OneOff{}) || loadPersistedSettings(t, app.DataDir).OneOff != (settings.OneOff{}) {
					t.Fatal("fetch/test saved an unsaved API configuration")
				}
				if len(app.ArchivedOneOffs) != 1 || app.ArchivedOneOffs[0].Kind != oneshot.JobAPITest ||
					app.ArchivedOneOffs[0].AgentID != oneOffUsageAgentID || app.ArchivedOneOffs[0].Tokens.Total != 12 ||
					app.ArchivedOneOffs[0].Model != string(protocol)+"/actual-api-model" {
					t.Fatalf("API test usage = %+v", app.ArchivedOneOffs)
				}
				oneOffClickControl(t, tt, T("Save one-off settings"))
				if app.OneOff.Model != "vendor/listed-model" || loadPersistedSettings(t, app.DataDir).OneOff != app.OneOff || app.OneOffTestResult != reply {
					t.Fatal("Save did not keep the selected model and successful test")
				}
				// A catalog never restricts manual input, even to an unlisted ID.
				tt.Scroll(650, 400, 0, -10000)
				tt.Frame()
				oneOffSetField(t, tt, T("Model"), "vendor/manual-model")
				if len(app.OneOffModels) != 2 || app.OneOffTestResult != "" || app.OneOff.Model != "vendor/listed-model" {
					t.Fatal("typing discarded the catalog, kept a stale test or saved immediately")
				}
				oneOffClickControl(t, tt, T("Save one-off settings"))
				if app.OneOff.Model != "vendor/manual-model" || fetches.Load() != 1 || tests.Load() != 1 {
					t.Fatal("manual model could not be saved independently of the catalog")
				}
				app.SettingsOpen = false
				app.openSettings()
				tt.Frame()
				if app.OneOffDraft != app.OneOff || len(app.OneOffModels) != 0 || app.OneOffTestResult != "" {
					t.Fatal("reopening kept a transient catalog or test reply")
				}
				for _, name := range []string{"settings.json", archiveFileName} {
					data, err := os.ReadFile(filepath.Join(app.DataDir, name))
					if err != nil || strings.Contains(string(data), reply) || strings.Contains(string(data), "vendor/alpha") {
						t.Fatalf("%s persisted transient data: %v", name, err)
					}
					if name == archiveFileName && strings.Contains(string(data), "local-key") {
						t.Fatal("test credentials were written into the usage archive")
					}
				}
				if app.agyBridge.server != nil || app.Env.PiPath != "" {
					t.Fatal("model fetch/test involved an agent or conversion bridge")
				}
			})
		}
	}
}

func TestOneOffSettingsManualModelWithoutCatalog(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, empty := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/empty=%v", language, empty), func(t *testing.T) {
				i18n.Set(language)
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if r.Method == http.MethodGet {
						if empty {
							_, _ = io.WriteString(w, `{"data":[]}`)
						} else {
							w.WriteHeader(http.StatusNotFound)
							_, _ = io.WriteString(w, `{"error":{"message":"no catalog for local-key"}}`)
						}
						return
					}
					body, _ := io.ReadAll(r.Body)
					if !strings.Contains(string(body), `"model":"vendor/manual-model"`) {
						t.Errorf("manual model was not used: %s", body)
					}
					_, _ = io.WriteString(w, oneOffNativeTestAnswer(oneshot.ProtocolOpenAI, "2 + 3 = 5."))
				}))
				defer server.Close()
				app, _ := newOneOffSettingsApp(t)
				app.OneOffDraft = settings.OneOff{BaseURL: server.URL + "/v1", APIKey: "local-key"}
				tt := oneOffChecksTester(app)
				oneOffSetField(t, tt, T("Model"), "vendor/manual-model")
				if err := tt.Click(T("Fetch models")); err != nil {
					t.Fatal(err)
				}
				waitFor(t, app, tt, func() bool { return !app.OneOffModelsBusy })
				if app.OneOffModelsNotice == "" || strings.Contains(app.OneOffModelsNotice, "local-key") || len(app.OneOffModels) != 0 ||
					app.OneOffDraft.Model != "vendor/manual-model" {
					t.Fatalf("catalog failure discarded/leaked manual configuration: %q, %+v", app.OneOffModelsNotice, app.OneOffDraft)
				}
				if info, ok := tt.AccessByRole(mui.RolePopUpButton, T("Fetched models")); !ok || !info.Disabled {
					t.Fatalf("empty catalog should disable only the dropdown: %+v", info)
				}
				if err := tt.Click(T("Test API")); err != nil {
					t.Fatal(err)
				}
				waitFor(t, app, tt, func() bool { return !app.OneOffTestBusy })
				if app.OneOffTestResult != "2 + 3 = 5." || calls.Load() != 2 {
					t.Fatalf("manual-model test depended on a catalog: %q, calls=%d", app.OneOffTestResult, calls.Load())
				}
				if err := tt.Click(T("Save one-off settings")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if app.OneOff.Model != "vendor/manual-model" || loadPersistedSettings(t, app.DataDir).OneOff.Model != "vendor/manual-model" {
					t.Fatal("catalog failure blocked saving a manual model")
				}
			})
		}
	}
}

func TestOneOffModelSelectKeyboardAndManualInput(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			i18n.Set(language)
			app, _ := newOneOffSettingsApp(t)
			app.OneOffDraft = testOneOffConfig()
			app.OneOffDraft.Model = "manual-not-in-list"
			app.OneOffModels = []string{"a-model", "b-model", "vendor/c-model"}
			tt := oneOffChecksTester(app)
			if err := tt.Click(T("Fetched models")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Key(0, mui.KeyHome)
			tt.Key(0, mui.KeyDown)
			tt.Key(0, mui.KeyEnter)
			tt.Frame()
			if app.OneOffDraft.Model != "b-model" {
				t.Fatalf("keyboard selection did not update the model: %q", app.OneOffDraft.Model)
			}
			if info, ok := tt.AccessByRole(mui.RolePopUpButton, T("Fetched models")); !ok || info.Expanded || info.Value != "b-model" {
				t.Fatalf("dropdown accessibility did not reflect its choice: %+v", info)
			}
			oneOffSetField(t, tt, T("Model"), "vendor/typed-model")
			if app.OneOffDraft.Model != "vendor/typed-model" || len(app.OneOffModels) != 3 || app.OneOff != (settings.OneOff{}) {
				t.Fatal("manual input is constrained by the model list")
			}
		})
	}
}

func TestOneOffSettingsChecksDuplicateClicksAndDraftSnapshots(t *testing.T) {
	app, _ := newOneOffSettingsApp(t)
	app.OneOff = testOneOffConfig()
	app.OneOffDraft = settings.OneOff{Protocol: oneshot.ProtocolAnthropic, BaseURL: "https://test.example/v1", APIKey: "draft-key", Model: "draft/model"}
	captured := app.OneOffDraft
	var fetches, tests atomic.Int32
	fetched, tested := make(chan settings.OneOff, 1), make(chan oneshot.Request, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	app.oneOffListModels = func(_ context.Context, config oneshot.Config) ([]string, error) {
		fetches.Add(1)
		fetched <- config
		<-release
		return []string{"draft/model", "later-model"}, nil
	}
	app.oneOffRun = func(ctx context.Context, request oneshot.Request) (oneshot.Result, error) {
		tests.Add(1)
		tested <- request
		<-release // Simulate a completed response racing with a subsequent edit.
		return oneshot.Result{Text: "old reply", Provider: "anthropic", Model: request.Model, Tokens: oneshot.Tokens{Total: 12, Input: 10, Output: 2}}, nil
	}
	tt := oneOffChecksTester(app)
	app.fetchOneOffModels()
	app.testOneOffAPI()
	app.fetchOneOffModels()
	app.testOneOffAPI()
	tt.Frame()
	for _, label := range []string{"Fetch models", "Test API"} {
		if info, ok := tt.AccessByRole(mui.RoleButton, T(label)); !ok || !info.Disabled {
			t.Fatalf("busy %q is not disabled: %+v", label, info)
		}
	}
	select {
	case config := <-fetched:
		if config != captured {
			t.Fatalf("fetch did not capture the draft: %+v", config)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("model fetch did not start")
	}
	select {
	case request := <-tested:
		if request.Config != captured || request.Kind() != oneshot.JobAPITest || request.Prompt != oneOffAPITestPrompt() || request.Timeout != oneshot.DefaultTimeout {
			t.Fatalf("API test did not capture a brief draft request: %+v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("API test did not start")
	}
	app.OneOffDraft.Model = "later-model"
	app.oneOffDraftChanged(false)
	if !app.OneOffModelsBusy || app.OneOffTestBusy {
		t.Fatal("editing only the model should keep the catalog fetch, but invalidate the test")
	}
	unblock()
	waitFor(t, app, tt, func() bool { return len(app.OneOffModels) == 2 && len(app.ArchivedOneOffs) == 1 })
	if fetches.Load() != 1 || tests.Load() != 1 || app.OneOffModelsBusy || len(app.OneOffModels) != 2 || app.OneOffDraft.Model != "later-model" ||
		app.OneOffTestResult != "" || app.OneOffTestNotice != "" || app.OneOff != testOneOffConfig() {
		t.Fatalf("duplicate/stale checks changed editor state: fetches=%d, tests=%d, model=%q, result=%q", fetches.Load(), tests.Load(), app.OneOffDraft.Model, app.OneOffTestResult)
	}
	if len(app.ArchivedOneOffs) != 1 || app.ArchivedOneOffs[0].Model != "anthropic/draft/model" {
		t.Fatal("a completed old test lost its actual consumed usage")
	}
}

func TestOneOffSettingsChecksIgnoreLateResultsAfterReset(t *testing.T) {
	for _, action := range []string{"reopen", "clear", "URL", "key", "protocol"} {
		t.Run(action, func(t *testing.T) {
			app, _ := newOneOffSettingsApp(t)
			app.OneOff = testOneOffConfig()
			app.loadOneOffDraft()
			started := make(chan context.Context, 2)
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			app.oneOffListModels = func(ctx context.Context, _ oneshot.Config) ([]string, error) {
				started <- ctx
				<-release
				return []string{"stale-model"}, nil
			}
			app.oneOffRun = func(ctx context.Context, _ oneshot.Request) (oneshot.Result, error) {
				started <- ctx
				<-release
				return oneshot.Result{}, ctx.Err()
			}
			app.fetchOneOffModels()
			app.testOneOffAPI()
			contexts := make([]context.Context, 0, 2)
			for i := 0; i < 2; i++ {
				select {
				case ctx := <-started:
					contexts = append(contexts, ctx)
				case <-time.After(2 * time.Second):
					t.Fatal("checks did not start")
				}
			}
			switch action {
			case "reopen":
				app.openSettings()
			case "clear":
				app.oneOffDraftChanged(true)
				app.applyOneOffSettings(settings.OneOff{}, "cleared")
			case "URL":
				app.OneOffDraft.BaseURL = "https://new.example/v1"
				app.oneOffDraftChanged(true)
			case "key":
				app.OneOffDraft.APIKey = "new-key"
				app.oneOffDraftChanged(true)
			case "protocol":
				app.OneOffDraft.Protocol = oneshot.ProtocolGemini
				app.oneOffDraftChanged(true)
			}
			for _, ctx := range contexts {
				if !errors.Is(ctx.Err(), context.Canceled) {
					t.Fatal("discarding the draft did not cancel its in-flight check")
				}
			}
			app.OneOffModels = []string{"current-model"}
			app.OneOffModelsNotice = "current catalog"
			app.OneOffTestResult = "current reply"
			app.OneOffTestNotice = "current test"
			unblock()
			// Stop only the lifetime sleepers, leaving the UI open to apply
			// the queued late checks and exercise their generation guards.
			app.lifeCancel()
			app.cleanup.Wait()
			app.Flush()
			if !reflect.DeepEqual(app.OneOffModels, []string{"current-model"}) || app.OneOffModelsNotice != "current catalog" ||
				app.OneOffTestResult != "current reply" || app.OneOffTestNotice != "current test" ||
				app.OneOffModelsBusy || app.OneOffTestBusy || len(app.ArchivedOneOffs) != 0 {
				t.Fatal("a late check overwrote reset settings or booked canceled usage")
			}
		})
	}
}

func TestOneOffSettingsChecksValidateLocallyAndSkipFailedUsage(t *testing.T) {
	app, tt := newOneOffSettingsApp(t)
	var fetches, tests atomic.Int32
	app.oneOffListModels = func(context.Context, oneshot.Config) ([]string, error) {
		fetches.Add(1)
		return nil, errors.New("no catalog")
	}
	app.oneOffRun = func(context.Context, oneshot.Request) (oneshot.Result, error) {
		tests.Add(1)
		return oneshot.Result{}, errors.New("invalid key")
	}
	for _, config := range []settings.OneOff{
		{}, {BaseURL: "file:///private", Model: "model"},
		{BaseURL: "https://example.test/v1", APIKey: "key\n", Model: "model"},
		{BaseURL: "https://example.test/v1", Protocol: "unsupported", Model: "model"},
	} {
		app.OneOffDraft = config
		app.fetchOneOffModels()
		app.testOneOffAPI()
		if !strings.HasPrefix(app.OneOffModelsNotice, "⚠") || !strings.HasPrefix(app.OneOffTestNotice, "⚠") ||
			app.OneOffModelsBusy || app.OneOffTestBusy || fetches.Load() != 0 || tests.Load() != 0 {
			t.Fatal("invalid settings launched a check")
		}
	}
	for _, runErr := range []error{errors.New("invalid key"), context.DeadlineExceeded, context.Canceled, nil} {
		app.OneOffDraft = testOneOffConfig()
		app.oneOffRun = func(context.Context, oneshot.Request) (oneshot.Result, error) {
			return oneshot.Result{Tokens: oneshot.Tokens{Total: 12}}, runErr
		}
		app.testOneOffAPI()
		waitFor(t, app, tt, func() bool { return !app.OneOffTestBusy })
		if !strings.HasPrefix(app.OneOffTestNotice, "⚠") || app.OneOffTestResult != "" || app.OneOffTestBusy || len(app.ArchivedOneOffs) != 0 {
			t.Fatalf("failed/empty check succeeded or was booked: %q, %+v", app.OneOffTestNotice, app.ArchivedOneOffs)
		}
	}
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil || len(loaded.OneOffs) != 0 {
		t.Fatalf("failed test was persisted: %+v, %v", loaded.OneOffs, err)
	}
}

func TestOneOffSettingsChecksShutdownCancelsNativeHTTP(t *testing.T) {
	started := make(chan string, 2)
	var canceled atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, " ")
		w.(http.Flusher).Flush()
		started <- r.Method
		<-r.Context().Done()
		canceled.Add(1)
	}))
	defer server.Close()
	app, _ := newOneOffSettingsApp(t)
	app.OneOffDraft = settings.OneOff{BaseURL: server.URL + "/v1", Model: "model"}
	app.fetchOneOffModels()
	app.testOneOffAPI()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("native settings checks did not start")
		}
	}
	at := time.Now()
	app.Shutdown()
	app.Flush()
	if elapsed := time.Since(at); elapsed > 2*time.Second {
		t.Fatalf("shutdown waited for the API timeout: %s", elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for canceled.Load() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if canceled.Load() != 2 || app.OneOffTestResult != "" || len(app.ArchivedOneOffs) != 0 {
		t.Fatal("shutdown did not cancel checks or displayed/booked their canceled results")
	}
}
