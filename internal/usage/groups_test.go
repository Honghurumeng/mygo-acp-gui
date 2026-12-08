package usage

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func cloneAssignments(assignments map[string]string) map[string]string {
	if assignments == nil {
		return nil
	}
	out := make(map[string]string, len(assignments))
	for model, name := range assignments {
		out[model] = name
	}
	return out
}

func TestGroupIndexAndAssignModel(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Legacy", Models: []string{"claude-*"}})
	file.SetGroup(-1, Group{Name: "  Custom   Team  "})
	file.SetGroup(-1, Group{Name: "Review", Models: []string{"claude-opus"}})
	for name, want := range map[string]int{"legacy": 0, " CUSTOM   team ": 1, "Review": 2, "": -1, "  ": -1, "missing": -1} {
		if got := file.GroupIndex(name); got != want {
			t.Errorf("GroupIndex(%q) = %d, want %d", name, got, want)
		}
	}
	if group := file.GroupFor("Provider/CLAUDE-Opus"); group == nil || group.Name != "Legacy" {
		t.Fatalf("legacy group = %+v", group)
	}
	if !file.AssignModel("  Provider/CLAUDE-Opus  ", " custom   TEAM ") {
		t.Fatal("valid assignment rejected")
	}
	if !reflect.DeepEqual(file.ModelGroups, map[string]string{"provider/claude-opus": "Custom Team"}) {
		t.Errorf("normalized assignments = %+v", file.ModelGroups)
	}
	if group := file.GroupFor("PROVIDER/claude-opus"); group == nil || group.Name != "Custom Team" {
		t.Errorf("explicit group = %+v, want Custom Team", group)
	}
	if group := file.GroupFor("other/claude-opus"); group == nil || group.Name != "Legacy" {
		t.Error("full-value assignment incorrectly captured another provider")
	}
	if !file.AssignModel("provider/claude-opus", "REVIEW") || file.GroupFor("provider/claude-opus").Name != "Review" {
		t.Error("reassignment did not move the model")
	}
	if !file.AssignModel("PROVIDER/CLAUDE-OPUS", " \t ") || file.GroupFor("provider/claude-opus") != nil {
		t.Error("explicit ungrouping did not override both legacy groups")
	}
	if name, exists := file.ModelGroups["provider/claude-opus"]; !exists || name != "" {
		t.Error("ungrouping removed the assignment instead of keeping an override")
	}
	before := cloneAssignments(file.ModelGroups)
	for _, input := range [][2]string{{"", "Review"}, {" \t", ""}, {"provider/new", "unknown"}, {"provider/claude-opus", "unknown"}} {
		if file.AssignModel(input[0], input[1]) || !reflect.DeepEqual(file.ModelGroups, before) {
			t.Errorf("invalid assignment %q changed the file: %+v", input, file.ModelGroups)
		}
	}
	if !file.AssignModel("gpt-5", "Review") || file.ModelGroups["gpt-5"] != "Review" {
		t.Error("a full value without a provider prefix was rejected")
	}
	var nilFile *File
	if nilFile.AssignModel("provider/model", "") {
		t.Error("nil file accepted an assignment")
	}
}

func TestGroupForExplicitAssignmentsBeforeLegacyPatterns(t *testing.T) {
	cases := []struct {
		name        string
		assignments map[string]string
		want        string
	}{
		{"absent uses wildcard", nil, "Legacy"},
		{"assigned", map[string]string{"provider/claude-opus": " custom "}, "Custom"},
		{"explicit ungrouped", map[string]string{"provider/claude-opus": ""}, ""},
		{"blank destination", map[string]string{"provider/claude-opus": " \n "}, ""},
		{"dangling destination", map[string]string{"provider/claude-opus": "Deleted"}, ""},
		{"unsanitized key", map[string]string{" Provider/CLAUDE-OPUS ": "CUSTOM"}, "Custom"},
		{"canonical key wins", map[string]string{"provider/claude-opus": "", "PROVIDER/CLAUDE-OPUS": "Custom"}, ""},
		{"lexical alias wins", map[string]string{"Provider/Claude-Opus": "Custom", "PROVIDER/CLAUDE-OPUS": ""}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := File{Groups: []Group{{Name: "Legacy", Models: []string{"claude-*"}}, {Name: "Custom"}}, ModelGroups: c.assignments}
			group := file.GroupFor(" PROVIDER/Claude-Opus ")
			if c.want == "" {
				if group != nil {
					t.Errorf("group = %+v, want explicitly ungrouped", group)
				}
			} else if group == nil || group.Name != c.want {
				t.Errorf("group = %+v, want %s", group, c.want)
			}
			if file.GroupFor("") != nil {
				t.Error("empty model belongs to a group")
			}
		})
	}
}

func TestLegacyGroupMatchingStillWorks(t *testing.T) {
	for _, c := range []struct {
		model string
		token string
		want  bool
	}{
		{"OPENROUTER/Anthropic/Claude", "openrouter/anthropic/claude", true},
		{"openrouter/anthropic/claude", "anthropic/claude", true},
		{"router:anthropic:claude", "anthropic:claude", true},
		{"openai/gpt-5", "GPT-5", true},
		{"router/anthropic/claude-opus", "claude-*", true},
		{"router/anthropic/claude-opus", "router/*", true},
		{"router/anthropic/claude-opus", "*", true},
		{"router/anthropic/claude-opus", "anthropic/claude-*", false},
		{"router/not-claude", "claude", false},
		{"router/claude-extra", "claude", false},
		{"", "*", false},
		{"router/claude", "", false},
	} {
		file := File{Groups: []Group{{Name: "Legacy", Models: []string{c.token}}}}
		if got := file.GroupFor(c.model) != nil; got != c.want {
			t.Errorf("legacy match(%q, %q) = %t, want %t", c.model, c.token, got, c.want)
		}
	}
}

func TestAssignModelReplacesNoncanonicalAliases(t *testing.T) {
	file := File{
		Groups: []Group{{Name: "Team"}},
		ModelGroups: map[string]string{
			"PROVIDER/MODEL": "unknown", " Provider/Model ": "", "provider/model": "unknown", "other/model": "",
		},
	}
	if !file.AssignModel(" Provider/MODEL ", "TEAM") {
		t.Fatal("valid assignment rejected")
	}
	want := map[string]string{"provider/model": "Team", "other/model": ""}
	if !reflect.DeepEqual(file.ModelGroups, want) {
		t.Errorf("aliases survived reassignment: %+v", file.ModelGroups)
	}
	if err := file.Sanitize(); err != nil || !reflect.DeepEqual(file.ModelGroups, want) {
		t.Errorf("sanitation changed the reassignment: %+v, %v", file.ModelGroups, err)
	}
}

func TestSanitizeModelGroupsIsSafeAndDeterministic(t *testing.T) {
	raw := map[string]string{
		" provider/CLAUDE ":          "Review",
		"provider/claude":            " TEAM ", // Canonical key wins despite lexical order.
		"PROVIDER/CLAUDE-DUPE":       "review",
		"Provider/Claude-Dupe":       "Team", // No canonical key: first raw key wins.
		" provider/CLAUDE-DANGLING ": "Deleted",
		"provider/claude-free":       " \t ",
		" \n ":                       "Team",
	}
	want := map[string]string{
		"provider/claude": "Team", "provider/claude-dupe": "Review", "provider/claude-dangling": "", "provider/claude-free": "",
	}
	for i := 0; i < 20; i++ {
		file := File{
			Version: 1, Period: "all", ModelGroups: cloneAssignments(raw),
			Groups: []Group{{Name: " Team ", Models: []string{"claude-*"}}, {Name: "Review"}, {Name: " team ", Models: []string{"*"}}, {Name: " "}},
			Prices: []Price{{Model: "Team", Input: 2}, {Model: "provider/claude", Input: 1}},
		}
		err := file.Sanitize()
		if err == nil || !strings.Contains(err.Error(), "duplicate model assignment") || !strings.Contains(err.Error(), "unknown group") {
			t.Fatalf("missing sanitation warnings: %v", err)
		}
		if file.Version != CurrentVersion || file.Period != PeriodMonth || !reflect.DeepEqual(file.ModelGroups, want) {
			t.Fatalf("sanitized file = %+v", file)
		}
		if len(file.Groups) != 2 || file.Groups[0].Name != "Team" || file.Groups[1].Name != "Review" || len(file.Groups[1].Models) != 0 || len(file.Prices) != 2 {
			t.Errorf("sanitation lost valid groups/prices: %+v", file)
		}
		for _, model := range []string{"provider/claude-dangling", "provider/claude-free"} {
			if file.GroupFor(model) != nil {
				t.Errorf("sanitation let %s fall back to a wildcard", model)
			}
		}
		if group := file.GroupFor("provider/claude-dupe"); group == nil || group.Name != "Review" {
			t.Errorf("case duplicate resolved inconsistently: %+v", group)
		}
		before := file
		if err := file.Sanitize(); err != nil || !reflect.DeepEqual(file, before) {
			t.Errorf("sanitation is not idempotent: %+v, %v", file, err)
		}
	}
}

func TestEmptyGroupLifecycleMigratesMembershipsAndPrices(t *testing.T) {
	file := defaultFile()
	file.MergeModels = false
	file.SetGroup(-1, Group{Name: "  Custom  "})
	file.SetGroup(-1, Group{Name: "Fallback", Models: []string{"*"}})
	if len(file.Groups) != 2 || file.Groups[0].Name != "Custom" || len(file.Groups[0].Models) != 0 {
		t.Fatalf("empty group was not created: %+v", file.Groups)
	}
	for model, name := range map[string]string{"provider/alpha": "custom", "provider/beta": "CUSTOM", "provider/stay": "Fallback", "provider/none": ""} {
		if !file.AssignModel(model, name) {
			t.Fatalf("could not assign %s to %q", model, name)
		}
	}
	file.SetPrice(Price{Model: " cUsToM ", Input: 1, Output: 2})
	file.SetPrice(Price{Model: "vendor/CUSTOM", Input: 9})
	file.SetPrice(Price{Model: "alpha", Input: 4})
	file.SetPrice(Price{Model: "Fallback", Input: 3})
	entries := []Entry{
		entry("2026-01-02", "pi", "provider/alpha", Tokens{Input: 10, Output: 2}),
		{Date: "2026-01-02", Model: "provider/beta", OneOff: true, Tokens: Tokens{Input: 20, Output: 5}},
		entry("2026-01-03", "pi", "provider/stay", Tokens{Input: 3}),
	}
	beforeEntries := append([]Entry(nil), entries...)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	beforeTokens := file.Series(entries, PeriodMonth, now).Tokens

	file.SetGroup(0, Group{Name: " Renamed   Team "})
	if file.Groups[0].Name != "Renamed Team" || file.ModelGroups["provider/alpha"] != "Renamed Team" || file.ModelGroups["provider/beta"] != "Renamed Team" {
		t.Errorf("rename did not migrate explicit memberships: %+v", file)
	}
	if file.PriceByKey("Custom") != nil {
		t.Error("rename kept the old group price key")
	}
	if price := file.PriceByKey("RENAMED TEAM"); price == nil || price.Input != 1 || price.Output != 2 || price.Model != "Renamed Team" {
		t.Errorf("migrated group price = %+v", price)
	}
	file.SetGroup(0, Group{Name: "renamed TEAM"}) // Case-only renames canonicalize values too.
	if file.ModelGroups["provider/alpha"] != "renamed TEAM" || file.PriceByKey("Renamed Team").Model != "renamed TEAM" {
		t.Error("case-only rename did not canonicalize assignments and price")
	}
	if file.Series(entries, PeriodMonth, now).Tokens != beforeTokens {
		t.Error("rename changed archived usage totals")
	}
	// Even unsanitized duplicate prices under the group's exact key are removed.
	file.Prices = append(file.Prices, Price{Model: " RENAMED TEAM ", Input: 6})
	if !file.RemoveGroup(0) || file.GroupIndex("renamed team") != -1 || file.PriceByKey("renamed TEAM") != nil {
		t.Error("removal did not drop the group and its own price")
	}
	for _, model := range []string{"provider/alpha", "provider/beta"} {
		if name, exists := file.ModelGroups[model]; !exists || name != "" || file.GroupFor(model) != nil {
			t.Errorf("removed group's model %s fell into Fallback: %+v", model, file.ModelGroups)
		}
	}
	if file.ModelGroups["provider/stay"] != "Fallback" || file.ModelGroups["provider/none"] != "" || file.GroupFor("provider/stay").Name != "Fallback" {
		t.Error("removal changed unrelated assignments")
	}
	if price := file.PriceByKey("vendor/custom"); price == nil || price.Input != 9 {
		t.Error("group lifecycle removed an unrelated full-model price")
	}
	if price := file.PriceByKey("alpha"); price == nil || price.Input != 4 || file.PriceByKey("Fallback") == nil {
		t.Error("group lifecycle removed an unrelated bare-model or group price")
	}
	if file.PriceFor("provider/beta") != nil || file.PriceKey("provider/beta") != "beta" {
		t.Error("explicitly ungrouped model still uses the wildcard group's price")
	}
	if file.Series(entries, PeriodMonth, now).Tokens != beforeTokens || beforeTokens != (Tokens{Turns: 2, OneOffRuns: 1, Input: 33, Output: 7}) || !reflect.DeepEqual(entries, beforeEntries) {
		t.Error("group removal changed token entries or their totals")
	}
	if file.RemoveGroup(-1) || file.RemoveGroup(10) {
		t.Error("invalid removal succeeded")
	}
	if err := file.Sanitize(); err != nil {
		t.Errorf("valid lifecycle left broken settings: %v", err)
	}
}

func TestSetGroupRejectsEmptyAndDuplicateNames(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "First"})
	file.SetGroup(-1, Group{Name: "Second"})
	file.SetGroup(-1, Group{Name: " "})
	file.SetGroup(-1, Group{Name: " FIRST ", Models: []string{"*"}})
	file.SetGroup(0, Group{Name: "second"})
	file.SetGroup(0, Group{Name: ""})
	if !reflect.DeepEqual(file.Groups, []Group{{Name: "First"}, {Name: "Second"}}) {
		t.Errorf("invalid group edit changed groups: %+v", file.Groups)
	}
	var nilFile *File
	nilFile.SetGroup(-1, Group{Name: "Team"})
	if nilFile.RemoveGroup(0) {
		t.Error("nil file removed a group")
	}
}

func TestGroupRenamePreservesAnExistingDestinationPrice(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Old"})
	file.AssignModel("provider/alpha", "Old")
	file.SetPrice(Price{Model: "Old", Input: 1})
	file.SetPrice(Price{Model: "New", Input: 9})
	file.SetGroup(0, Group{Name: "New"})
	if file.PriceByKey("Old") != nil || file.PriceByKey("new").Input != 9 || file.ModelGroups["provider/alpha"] != "New" {
		t.Errorf("rename overwrote an existing price key: %+v", file)
	}
}
