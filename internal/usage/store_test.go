package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLegacyVersionOnePeriodMigrationKeepsSettings(t *testing.T) {
	for _, period := range []string{"today", "7d", "30d", "all", "unknown", "", "month", " year "} {
		t.Run(fmt.Sprintf("period=%q", period), func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"version": 1, "period": period, "mergeModels": false,
				"prices": []Price{{Model: "Team", Input: 3, Output: 15}, {Model: "provider/claude-opus", Input: 6}},
				"groups": []Group{{Name: "Team", Models: []string{"claude-*"}}, {Name: "Empty"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			file, err := decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			wantPeriod := PeriodMonth
			if period == " year " {
				wantPeriod = PeriodYear
			}
			if file.Version != CurrentVersion || file.Period != wantPeriod || file.MergeModels || file.ModelGroups != nil {
				t.Errorf("legacy settings migrated incorrectly: %+v", file)
			}
			if len(file.Prices) != 2 || len(file.Groups) != 2 || file.Groups[1].Name != "Empty" || len(file.Groups[1].Models) != 0 {
				t.Errorf("legacy prices/groups were lost: %+v", file)
			}
			if price := file.PriceFor("provider/claude-opus"); price == nil || price.Input != 6 {
				t.Error("migration lost the full-model price")
			}
			if price := file.PriceFor("other/claude-haiku"); price == nil || price.Input != 3 {
				t.Error("migration lost the legacy group price")
			}
		})
	}
}

func TestSaveUpgradesVersionOneAndRoundTripsAssignments(t *testing.T) {
	file := File{
		Version: 1, Period: PeriodYear, MergeModels: false,
		Groups:      []Group{{Name: "Team"}, {Name: "Legacy", Models: []string{"*"}}},
		Prices:      []Price{{Model: "Team", Input: 2}},
		ModelGroups: map[string]string{" Provider/Model ": " team ", "PROVIDER/FREE": ""},
	}
	before := cloneAssignments(file.ModelGroups)
	store := Open(filepath.Join(t.TempDir(), "usage.json"))
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	if file.Version != 1 || !reflect.DeepEqual(file.ModelGroups, before) {
		t.Error("Save mutated the caller's schema version or assignments")
	}
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	var raw rawFile
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"provider/model": "Team", "provider/free": ""}
	if raw.Version != 2 || !reflect.DeepEqual(raw.ModelGroups, want) || len(raw.Days) != 0 {
		t.Errorf("saved schema/assignments = %+v", raw)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Version != CurrentVersion || loaded.MergeModels || loaded.Period != PeriodYear || !reflect.DeepEqual(loaded.ModelGroups, want) || len(loaded.Groups) != 2 {
		t.Errorf("round trip lost settings: %+v", loaded)
	}
	if group := loaded.GroupFor("PROVIDER/MODEL"); group == nil || group.Name != "Team" || len(group.Models) != 0 {
		t.Error("explicit assignment to an empty group was not persisted")
	}
	if loaded.GroupFor("provider/free") != nil {
		t.Error("explicit ungrouping was lost on reload")
	}
	if group := loaded.GroupFor("other/model"); group == nil || group.Name != "Legacy" {
		t.Error("legacy wildcard no longer applies to unassigned models")
	}
}

func TestNewerVersionWarningsRemainAfterSave(t *testing.T) {
	version := CurrentVersion + 1
	raw := []byte(fmt.Sprintf(`{
		"version": %d, "period": "year",
		"prices": [{"model": "Team", "input": 2}],
		"groups": [{"name": "Team"}],
		"modelGroups": {"provider/model": "team"},
		"futureField": {"ignored": true}
	}`, version))
	file, err := decode(raw)
	warning := fmt.Sprintf("version %d is newer than %d", version, CurrentVersion)
	if err == nil || !strings.Contains(err.Error(), warning) || file.Version != version {
		t.Fatalf("newer-version warning/version = %v/%d", err, file.Version)
	}
	store := Open(filepath.Join(t.TempDir(), "usage.json"))
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err == nil || !strings.Contains(err.Error(), warning) || loaded.Version != version {
		t.Errorf("save suppressed the newer-version warning: %v, %+v", err, loaded)
	}
	if len(loaded.Prices) != 1 || len(loaded.Groups) != 1 || loaded.ModelGroups["provider/model"] != "Team" || loaded.Period != PeriodYear {
		t.Error("newer-version warning discarded recognized settings")
	}
}

func TestDanglingAssignmentPersistsAsExplicitUngrouped(t *testing.T) {
	file, err := decode([]byte(`{
		"version": 2,
		"groups": [{"name": "Legacy", "models": ["*"]}],
		"modelGroups": {" PROVIDER/MODEL ": "Deleted"}
	}`))
	if err == nil || !strings.Contains(err.Error(), "unknown group") {
		t.Fatalf("dangling assignment had no warning: %v", err)
	}
	if name, exists := file.ModelGroups["provider/model"]; !exists || name != "" || file.GroupFor("provider/model") != nil {
		t.Error("dangling assignment fell back to the wildcard")
	}
	store := Open(filepath.Join(t.TempDir(), "usage.json"))
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if name, exists := loaded.ModelGroups["provider/model"]; !exists || name != "" || loaded.GroupFor("provider/model") != nil {
		t.Error("saving a dangling assignment lost the explicit ungrouping")
	}
}

func TestEmptyAssignmentsAreOmittedFromJSON(t *testing.T) {
	store := Open(filepath.Join(t.TempDir(), "usage.json"))
	file := defaultFile()
	file.ModelGroups = map[string]string{}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["modelGroups"]; exists {
		t.Error("empty assignments were not omitted")
	}
}
