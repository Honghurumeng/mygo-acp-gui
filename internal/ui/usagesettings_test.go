package ui

import (
	"os"
	"reflect"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/usage"
)

func TestUsageGroupRenameDeleteAndPricesPersist(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	seedUsageTurns(t, app,
		usageTurn{model: "first/alpha", input: 1_000_000},
		usageTurn{model: "second/beta", input: 2_000_000},
	)
	beforeEntries := app.usageEntries()
	beforeArchive, err := os.ReadFile(app.archive.Path())
	if err != nil {
		t.Fatal(err)
	}
	usageOpened(t, app, tt)
	usageSettingsOpened(t, app, tt)
	usageSetField(t, tt, "Group name", "Family")
	usageSetField(t, tt, "Group price input", "3")
	usageSetField(t, tt, "Group price output", "15")
	usageSetField(t, tt, "Group price cache read", "0.3")
	usageSetField(t, tt, "Group price cache write", "3.75")
	if err := tt.Click("Save group"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Model assignments"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	usageAssign(t, app, tt, "first/alpha", "Family")
	usageAssign(t, app, tt, "second/beta", "Family")
	usageBack(t, app, tt)
	if !tt.HasText("9.00 USD") || !tt.HasText("Usage model: Family") || !tt.HasText("2 models") {
		t.Fatalf("group was not used as the chart model; texts: %q", tt.Texts())
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Model groups"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Edit group: Family"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsageGroupRates != (usageRateDraft{Input: "3", Output: "15", Read: "0.3", Write: "3.75", Currency: "USD"}) {
		t.Fatalf("group editor did not load all rates: %+v", app.UsageGroupRates)
	}
	usageSetField(t, tt, "Group name", " Renamed   Family ")
	if err := tt.Click("Save group"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	file := loadPersistedUsage(t, dataDir)
	if file.GroupIndex("Family") != -1 || file.GroupIndex("Renamed Family") != 0 || file.PriceByKey("Family") != nil ||
		file.PriceByKey("Renamed Family") == nil || file.ModelGroups["first/alpha"] != "Renamed Family" || file.ModelGroups["second/beta"] != "Renamed Family" {
		t.Fatalf("rename did not migrate price and assignments: %+v", file)
	}
	for _, label := range []string{"Group price input", "Group price output", "Group price cache read", "Group price cache write"} {
		usageSetField(t, tt, label, "0")
	}
	if err := tt.Click("Save group"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Usage.PriceByKey("Renamed Family") != nil || len(app.Usage.Groups) != 1 {
		t.Fatal("clearing a group's rates did not remove only its price")
	}
	// Three rows expose a deletion-time slice/key bug if rendering iterates
	// the mutated group slice instead of its snapshot.
	app.Usage.SetGroup(-1, usage.Group{Name: "Second"})
	app.Usage.SetGroup(-1, usage.Group{Name: "Third"})
	app.Usage.SetPrice(usage.Price{Model: "second/beta", Input: 7})
	app.saveUsage()
	tt.Frame()
	if err := tt.Click("Delete group: Renamed Family"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	file = loadPersistedUsage(t, dataDir)
	if len(file.Groups) != 2 || file.GroupIndex("Renamed Family") != -1 || file.PriceByKey("Renamed Family") != nil {
		t.Fatalf("group was not deleted: %+v", file)
	}
	for _, model := range []string{"first/alpha", "second/beta"} {
		if name, ok := file.ModelGroups[model]; !ok || name != "" || file.GroupFor(model) != nil {
			t.Fatalf("deleted group's model was not explicitly ungrouped: %+v", file.ModelGroups)
		}
	}
	if price := file.PriceByKey("second/beta"); price == nil || price.Input != 7 {
		t.Fatal("group deletion removed an unrelated full model price")
	}
	usageBack(t, app, tt)
	if !tt.HasText("Usage model: alpha") || !tt.HasText("Usage model: beta") || !tt.HasText("3M tokens · 2 turns") {
		t.Fatalf("deleted group did not restore model rows without losing usage; texts: %q", tt.Texts())
	}
	afterArchive, err := os.ReadFile(app.archive.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(app.usageEntries(), beforeEntries) || string(afterArchive) != string(beforeArchive) {
		t.Fatal("group settings changed the usage ledger")
	}
}

func TestUsageAssignmentsIncludeAllHistoryAndOverrideLegacyRules(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	app.Usage.SetGroup(-1, usage.Group{Name: "Legacy", Models: []string{"model-*"}})
	app.Usage.SetGroup(-1, usage.Group{Name: "Explicit"})
	app.Usage.MergeModels = false
	app.saveUsage()
	now := time.Now()
	seedUsageTurns(t, app,
		usageTurn{at: now, model: "first/model-a", input: 5000},
		usageTurn{at: now.AddDate(-1, 0, 0), model: "second/model-b", input: 3000},
	)
	app.ArchivedOneOffs = append(app.ArchivedOneOffs, archive.OneOff{
		ID: "undated-model", AgentID: "pi", Kind: "thought_summary", Model: "third/model-a",
		Tokens: &archive.Tokens{Total: 2000, Input: 2000},
	})
	app.saveArchive()
	usageOpened(t, app, tt)
	if series := app.usageSeries(now); len(series.Rows) != 1 || series.Rows[0].Key != "group:legacy" || series.Tokens.Input != 5000 {
		t.Fatalf("merge=false split a custom group or included out-of-period records: %+v", series)
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Model assignments"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, model := range []string{"first/model-a", "second/model-b", "third/model-a"} {
		if !tt.HasText(model) {
			t.Fatalf("all-history assignment list lost %q; texts: %q", model, tt.Texts())
		}
	}
	if len(app.usageRecordedModels()) != 3 {
		t.Fatal("custom grouping truncated the full model assignment list")
	}
	usageAssign(t, app, tt, "first/model-a", "Explicit")
	if group := app.Usage.GroupFor("third/model-a"); group == nil || group.Name != "Legacy" {
		t.Fatal("assigning a full value also reassigned another provider with the same leaf")
	}
	usageAssign(t, app, tt, "first/model-a", "")
	usageSetField(t, tt, "Find a model", "SECOND/")
	if !tt.HasText("second/model-b") || tt.HasText("first/model-a") || tt.HasText("third/model-a") {
		t.Fatalf("full model filter did not match case-insensitively; texts: %q", tt.Texts())
	}
	usageAssign(t, app, tt, "second/model-b", "Explicit")
	usageSetField(t, tt, "Find a model", "missing-model")
	if !tt.HasText("No recorded models match this filter.") {
		t.Fatal("empty filter result has no explanation")
	}
	file := loadPersistedUsage(t, dataDir)
	if name, ok := file.ModelGroups["first/model-a"]; !ok || name != "" || file.GroupFor("first/model-a") != nil {
		t.Fatal("explicit ungrouping did not survive persistence or wildcard fallback")
	}
	if group := file.GroupFor("second/model-b"); group == nil || group.Name != "Explicit" {
		t.Fatal("an old-year model could not be assigned")
	}
}

func TestUsageGroupDeletionUngroupsRecordedLegacyMembers(t *testing.T) {
	app := &App{Usage: usage.File{MergeModels: true}, Archived: []archive.Session{{
		UserTurns: []archive.UserTurn{{Number: 1, Model: "provider/claude-opus", Tokens: &archive.Tokens{Input: 10}}},
	}}}
	app.Usage.SetGroup(-1, usage.Group{Name: "First", Models: []string{"claude-*"}})
	app.Usage.SetGroup(-1, usage.Group{Name: "Fallback", Models: []string{"*"}})
	app.Usage.SetPrice(usage.Price{Model: "First", Input: 3})
	before := app.usageEntries()
	app.deleteUsageGroup(0)
	if group := app.Usage.GroupFor("provider/claude-opus"); group != nil {
		t.Fatalf("recorded legacy member fell into another wildcard: %+v", group)
	}
	if app.Usage.ModelGroups["provider/claude-opus"] != "" || app.Usage.PriceByKey("First") != nil || !reflect.DeepEqual(before, app.usageEntries()) {
		t.Fatal("group deletion lost the explicit override or changed the ledger")
	}
}

func TestUsageGroupDraftValidationIsAtomic(t *testing.T) {
	app := &App{}
	app.resetUsageGroupDraft()
	app.Usage.SetPrice(usage.Price{Model: "gpt-5", Input: 2})
	app.UsageGroupName = "gpt-5"
	app.UsageGroupRates.Input = "9"
	app.saveUsageGroupDraft()
	if app.UsageGroupNotice == "" || len(app.Usage.Groups) != 0 || app.Usage.PriceByKey("gpt-5").Input != 2 {
		t.Fatal("creating a group silently adopted or overwrote an existing model price")
	}
	for _, invalid := range []string{"-1", "NaN", "+Inf", "-Inf", "Infinity", "1e999", "not a number"} {
		app.resetUsageGroupDraft()
		app.UsageGroupName = "Family"
		app.UsageGroupRates.Input = "3"
		app.UsageGroupRates.Read = invalid
		app.saveUsageGroupDraft()
		if app.UsageGroupNotice == "" || len(app.Usage.Groups) != 0 || app.Usage.PriceByKey("Family") != nil {
			t.Fatalf("invalid rate %q partially saved a group or its price", invalid)
		}
	}
	app.resetUsageGroupDraft()
	app.UsageGroupName = " Family "
	app.saveUsageGroupDraft()
	if len(app.Usage.Groups) != 1 || app.Usage.Groups[0].Name != "Family" || app.Usage.PriceByKey("Family") != nil {
		t.Fatal("an empty, unpriced group could not be created")
	}
	app.resetUsageGroupDraft()
	app.UsageGroupName = "family"
	app.saveUsageGroupDraft()
	if app.UsageGroupNotice == "" || len(app.Usage.Groups) != 1 {
		t.Fatal("duplicate case-insensitive group name was accepted")
	}
	app.startUsageGroupDraft(0)
	app.UsageGroupName = "gpt-5"
	app.saveUsageGroupDraft()
	if app.UsageGroupNotice == "" || app.Usage.Groups[0].Name != "Family" || app.Usage.PriceByKey("gpt-5").Input != 2 {
		t.Fatal("a conflicting group rename partially mutated settings")
	}
}

func TestUsageSettingsOnlyHasGroupsAndAssignments(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app, tt, _ := newLanguageApp(t, t.TempDir(), []string{language})
			app.UsageOpen = true
			app.openUsageSettings()
			tt.Frame()
			for _, tab := range []struct{ id, label string }{
				{usageTabGroups, "Model groups"}, {usageTabAssignments, "Model assignments"},
			} {
				if err := tt.Click(T(tab.label)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				var tabs []string
				for _, item := range tt.AccessAll() {
					if item.Role == mui.RoleTab {
						tabs = append(tabs, item.Name)
						if item.Selected != (item.Name == T(tab.label)) {
							t.Fatalf("tab selection = %+v", item)
						}
					}
				}
				if !reflect.DeepEqual(tabs, []string{T("Model groups"), T("Model assignments")}) || app.UsageTab != tab.id {
					t.Fatalf("settings tabs = %q, active = %q", tabs, app.UsageTab)
				}
				for _, removed := range []string{"Prices", "价格", "Saved prices", "已保存的价格", "New price", "新建价格", "Save price", "保存价格", "Price model", "价格模型"} {
					if _, ok := tt.Find(removed); ok {
						t.Fatalf("standalone price control %q is still present", removed)
					}
				}
				if tab.id == usageTabGroups {
					for _, label := range []string{"Group price input", "Group price output", "Group price cache read", "Group price cache write", "Group price currency"} {
						if _, ok := tt.AccessByRole(mui.RoleTextField, T(label)); !ok {
							t.Fatalf("group price field %q is missing", label)
						}
					}
				}
			}
		})
	}
}

func TestUsageSettingsNormalizesTab(t *testing.T) {
	for _, tab := range []string{"", "prices", "unknown", usageTabGroups, usageTabAssignments} {
		t.Run(tab, func(t *testing.T) {
			app := &App{UsageTab: tab}
			app.openUsageSettings()
			want := usageTabGroups
			if tab == usageTabAssignments {
				want = tab
			}
			if app.UsageTab != want {
				t.Fatalf("tab = %q, want %q", app.UsageTab, want)
			}
		})
	}
}

func TestUsageGroupDraftSurvivesTabSwitch(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	app.Usage.SetPrice(usage.Price{Model: "provider/model", Input: 7})
	app.saveUsage()
	usageOpened(t, app, tt)
	usageSettingsOpened(t, app, tt)
	usageSetField(t, tt, "Group name", "Unsaved group")
	usageSetField(t, tt, "Group price input", "3")
	if err := tt.Click("Model assignments"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Model groups"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsageGroupName != "Unsaved group" || app.UsageGroupRates.Input != "3" || len(app.Usage.Groups) != 0 {
		t.Fatal("switching tabs lost or saved the group draft")
	}
	if err := tt.Click("Save group"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Usage.PriceByKey("Unsaved group").Input != 3 || app.Usage.PriceByKey("provider/model").Input != 7 {
		t.Fatal("saving a group changed an unrelated saved model price")
	}
}

func TestUsageSettingsEscapeReturnsToTheChart(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	usageOpened(t, app, tt)
	usageSettingsOpened(t, app, tt)
	usageSetField(t, tt, "Group name", "Unsaved")
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	if app.UsageSettingsOpen || !app.UsageOpen || len(app.Usage.Groups) != 0 || !tt.HasText("Usage chart") {
		t.Fatalf("Escape: settings=%t overview=%t groups=%+v; texts: %q", app.UsageSettingsOpen, app.UsageOpen, app.Usage.Groups, tt.Texts())
	}
	usageSettingsOpened(t, app, tt)
	tt.ClickAt(5, 5)
	tt.Frame()
	if app.UsageSettingsOpen || !app.UsageOpen {
		t.Fatal("dismissing settings via its backdrop also dismissed the overview")
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsageSettingsOpen || app.UsageOpen {
		t.Fatal("Close in settings did not close both panels")
	}
}
