package protolab

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	svc, err := Load(filepath.Join(t.TempDir(), "protolab.json"))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// TestServiceBinds makes sure every exported method (and its JSON types) can
// cross the MyGo binding boundary; BindAs panics on an invalid one.
func TestServiceBinds(t *testing.T) {
	svc := newTestService(t)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("BindAs panicked: %v", r)
		}
	}()
	mygo.BindAs("Protolab", svc)
}

func TestServiceProjectLifecycle(t *testing.T) {
	svc := newTestService(t)

	if _, err := svc.CreateProject("   ", 0, 0); err == nil {
		t.Fatal("blank project name was accepted")
	}
	p, err := svc.CreateProject("  新项目  ", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "新项目" || p.Width != 375 || p.Height != 812 {
		t.Fatalf("project = %+v", p)
	}

	pg, err := svc.CreatePage(p.ID, "", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pg.Name == "" || pg.Width != 375 || pg.Height != 812 {
		t.Fatalf("page = %+v", pg)
	}

	pg.Components = []Component{{ID: "c1", Name: "按钮", Shape: "rounded", W: 80, H: 32, Fill: "#fff", Opacity: 1}}
	updated, err := svc.UpdatePage(pg.ID, *pg)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Components) != 1 {
		t.Fatalf("components = %+v", updated.Components)
	}

	got, err := svc.GetPage(pg.ID)
	if err != nil || got.Name != pg.Name {
		t.Fatalf("GetPage = %+v, %v", got, err)
	}

	dup, err := svc.CreatePage(p.ID, pg.ID, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(dup.Components) != 1 || dup.Components[0].ID == pg.Components[0].ID {
		t.Fatalf("duplicated page did not remap components: %+v", dup)
	}

	renamed, err := svc.UpdateProject(p.ID, "改名", 360, 800)
	if err != nil || renamed.Name != "改名" || renamed.Width != 360 {
		t.Fatalf("UpdateProject = %+v, %v", renamed, err)
	}

	if err := svc.DeletePage(dup.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetPage(dup.ID); err == nil {
		t.Fatal("deleted page still returned")
	}
	if err := svc.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetProject(p.ID); err == nil {
		t.Fatal("deleted project still returned")
	}
}

func TestServiceImportAndScopedExport(t *testing.T) {
	svc := newTestService(t)
	payload := ImportPayload{
		Format:  exportFormat,
		Project: ImportProjectInfo{Name: "导入", Width: 375, Height: 812},
		Pages: []ImportPayloadPage{{
			Name:   "首页",
			Width:  375,
			Height: 812,
			Components: []ImportComponent{
				{ID: "a", Name: "父", Shape: "rounded", X: 1, Y: 2, W: 100, H: 50, Fill: "#123456", Rotation: 0, Opacity: nil},
				{ID: "b", ParentID: "a", Name: "子", Shape: "weird", W: 10, H: 10},
			},
		}},
	}
	p, err := svc.ImportProject(payload)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "导入" || len(p.Pages) != 1 || len(p.Pages[0].Components) != 2 {
		t.Fatalf("imported project = %+v", p)
	}
	// A missing opacity stays 1; unknown shapes become rect; blank fills and
	// sizes get defaults.
	child := p.Pages[0].Components[1]
	if child.Opacity != 1 || child.Shape != "rect" || child.Fill == "" || child.W != 10 {
		t.Fatalf("normalized child = %+v", child)
	}

	// Export only the parent: the child's parentId is not in the document and
	// must be cleared.
	file, err := svc.Export(p.ID, ExportScope{Pages: []ExportPageScope{{
		PageID:       p.Pages[0].ID,
		ComponentIDs: []string{p.Pages[0].Components[0].ID},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(file.Filename, ".json") {
		t.Fatalf("filename = %q", file.Filename)
	}
	var doc struct {
		Format string `json:"format"`
		Pages  []struct {
			Components []Component `json:"components"`
		} `json:"pages"`
		Summary struct {
			PageCount      int `json:"pageCount"`
			ComponentCount int `json:"componentCount"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(file.Content), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != exportFormat || doc.Summary.PageCount != 1 || doc.Summary.ComponentCount != 1 {
		t.Fatalf("export doc = %+v", doc)
	}

	// The buggy shape test: selecting only the child clears its dangling
	// parentId on export.
	file, err = svc.Export(p.ID, ExportScope{Pages: []ExportPageScope{{
		PageID:       p.Pages[0].ID,
		ComponentIDs: []string{p.Pages[0].Components[1].ID},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(file.Content, `"parentId"`) {
		t.Fatalf("selected child kept its missing parent: %s", file.Content)
	}
	var scoped struct {
		Pages []struct {
			Components []Component `json:"components"`
		} `json:"pages"`
	}
	if err := json.Unmarshal([]byte(file.Content), &scoped); err != nil {
		t.Fatal(err)
	}
	if len(scoped.Pages) != 1 || len(scoped.Pages[0].Components) != 1 || scoped.Pages[0].Components[0].ParentID != "" {
		t.Fatalf("scoped export = %+v", scoped)
	}

	if _, err := svc.ImportProject(ImportPayload{Format: "other"}); err == nil {
		t.Fatal("unknown format was imported")
	}
}

func TestFilesServeWebUI(t *testing.T) {
	for _, name := range []string{"index.html", "project.html", "editor.html", "static/common.js", "static/app.css", "static/fabric.min.js"} {
		if _, err := fs.Stat(Files(), name); err != nil {
			t.Errorf("embedded web UI misses %s: %v", name, err)
		}
	}
}
