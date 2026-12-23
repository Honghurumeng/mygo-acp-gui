package protolab

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// exportFormat marks the exported JSON version; imports check it.
const exportFormat = "protolab.export.v1"

// Service is the Go side of the Protolab web UI. Every exported method is
// bound to the page as Protolab.<Method> by mygo.BindAs, replacing the
// former REST handlers: there is no HTTP server and no port.
type Service struct {
	store *Store
}

// NewService wraps a store for the bound web UI.
func NewService(store *Store) *Service {
	return &Service{store: store}
}

// CreateProjectInput is the new-project form.
type CreateProjectInput struct {
	Name   string  `json:"name"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// UpdateProjectInput is the project settings form.
type UpdateProjectInput struct {
	Name   string  `json:"name"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// CreatePageInput is the new-page (or copy-from) form.
type CreatePageInput struct {
	Name           string  `json:"name"`
	Width          float64 `json:"width"`
	Height         float64 `json:"height"`
	CopyFromPageID string  `json:"copyFromPageId"`
}

// ImportPayload is a Protolab export file accepted by ImportProject.
type ImportPayload struct {
	Format  string              `json:"format"`
	Project ImportProjectInfo   `json:"project"`
	Pages   []ImportPayloadPage `json:"pages"`
}

// ImportProjectInfo is the project header of an import payload.
type ImportProjectInfo struct {
	Name   string  `json:"name"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ImportPayloadPage is one page of an import payload.
type ImportPayloadPage struct {
	Name       string            `json:"name"`
	Width      float64           `json:"width"`
	Height     float64           `json:"height"`
	Components []ImportComponent `json:"components"`
}

// ImportComponent carries the exported component fields. Opacity is a
// pointer to tell a missing field (kept as 1) from an explicit 0.
type ImportComponent struct {
	ID       string   `json:"id"`
	ParentID string   `json:"parentId"`
	Name     string   `json:"name"`
	Note     string   `json:"note"`
	Shape    string   `json:"shape"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	W        float64  `json:"w"`
	H        float64  `json:"h"`
	Radius   float64  `json:"radius"`
	Fill     string   `json:"fill"`
	Rotation float64  `json:"rotation"`
	Opacity  *float64 `json:"opacity"`
}

// ExportScope selects the pages and components to export.
type ExportScope struct {
	Pages []ExportPageScope `json:"pages"`
}

// ExportPageScope is one page's selection: no component IDs means the whole
// page.
type ExportPageScope struct {
	PageID       string   `json:"pageId"`
	ComponentIDs []string `json:"componentIds"`
}

// ExportFile is the ready-to-download JSON document.
type ExportFile struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// ListProjects returns every project, most recently updated first.
func (s *Service) ListProjects() []*Project {
	return s.store.ListProjects()
}

// CreateProject creates a project after validating its name and size.
func (s *Service) CreateProject(name string, width, height float64) (*Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("项目名称不能为空")
	}
	if width <= 0 {
		width = 375
	}
	if height <= 0 {
		height = 812
	}
	return s.store.CreateProject(name, width, height)
}

// ImportProject restores a Protolab export as a brand-new project with fresh
// IDs, normalizing missing component fields like the old HTTP import did.
func (s *Service) ImportProject(in ImportPayload) (*Project, error) {
	if in.Format != "" && in.Format != exportFormat {
		return nil, errors.New("不是 Protolab 导出的 JSON 文件")
	}
	if len(in.Pages) == 0 {
		return nil, errors.New("文件里没有可导入的页面")
	}
	pages := make([]ImportPage, 0, len(in.Pages))
	for _, pg := range in.Pages {
		comps := make([]Component, 0, len(pg.Components))
		for _, ic := range pg.Components {
			c := Component{
				ID:       ic.ID,
				ParentID: ic.ParentID,
				Name:     ic.Name,
				Note:     ic.Note,
				Shape:    ic.Shape,
				X:        ic.X,
				Y:        ic.Y,
				W:        ic.W,
				H:        ic.H,
				Radius:   ic.Radius,
				Fill:     ic.Fill,
				Rotation: ic.Rotation,
				Opacity:  1,
			}
			if ic.Opacity != nil {
				c.Opacity = *ic.Opacity
			}
			if c.Shape != "rounded" {
				c.Shape = "rect"
			}
			if strings.TrimSpace(c.Name) == "" {
				c.Name = "组件"
			}
			if strings.TrimSpace(c.Fill) == "" {
				c.Fill = "#e9ecef"
			}
			if c.W <= 0 {
				c.W = 1
			}
			if c.H <= 0 {
				c.H = 1
			}
			comps = append(comps, c)
		}
		pages = append(pages, ImportPage{
			Name:       pg.Name,
			Width:      pg.Width,
			Height:     pg.Height,
			Components: comps,
		})
	}
	return s.store.ImportProject(in.Project.Name, in.Project.Width, in.Project.Height, pages)
}

// GetProject returns one project by ID.
func (s *Service) GetProject(id string) (*Project, error) {
	p, err := s.store.GetProject(id)
	if err != nil {
		return nil, errors.New("项目不存在")
	}
	return p, nil
}

// UpdateProject renames a project or changes its default page size.
func (s *Service) UpdateProject(id, name string, width, height float64) (*Project, error) {
	p, err := s.store.UpdateProject(id, strings.TrimSpace(name), width, height)
	if err != nil {
		return nil, errors.New("项目不存在")
	}
	return p, nil
}

// DeleteProject removes a project and its pages.
func (s *Service) DeleteProject(id string) error {
	if err := s.store.DeleteProject(id); err != nil {
		return errors.New("项目不存在")
	}
	return nil
}

// CreatePage adds a page to a project. A non-empty copyFromPageID copies
// that page's components with fresh IDs.
func (s *Service) CreatePage(projectID, copyFromPageID, name string, width, height float64) (*Page, error) {
	pg, err := s.store.CreatePageFrom(projectID, strings.TrimSpace(copyFromPageID), strings.TrimSpace(name), width, height)
	if err != nil {
		return nil, errors.New("项目或来源页面不存在")
	}
	return pg, nil
}

// GetPage returns one page by ID.
func (s *Service) GetPage(id string) (*Page, error) {
	pg, err := s.store.GetPage(id)
	if err != nil {
		return nil, errors.New("页面不存在")
	}
	return pg, nil
}

// UpdatePage saves a page's name, canvas size and components.
func (s *Service) UpdatePage(id string, in Page) (*Page, error) {
	pg, err := s.store.UpdatePage(id, in)
	if err != nil {
		return nil, errors.New("页面不存在")
	}
	return pg, nil
}

// DeletePage removes a page.
func (s *Service) DeletePage(id string) error {
	if err := s.store.DeletePage(id); err != nil {
		return errors.New("页面不存在")
	}
	return nil
}

// Export builds the scoped JSON document the browser then downloads.
func (s *Service) Export(projectID string, scope ExportScope) (ExportFile, error) {
	p, err := s.store.GetProject(projectID)
	if err != nil {
		return ExportFile{}, errors.New("项目不存在")
	}

	// pageID -> allowed component set (nil means the whole page)
	wanted := map[string]map[string]bool{}
	for _, sel := range scope.Pages {
		if len(sel.ComponentIDs) == 0 {
			wanted[sel.PageID] = nil
			continue
		}
		set := map[string]bool{}
		for _, id := range sel.ComponentIDs {
			set[id] = true
		}
		wanted[sel.PageID] = set
	}
	exportAll := len(scope.Pages) == 0

	type outPage struct {
		ID         string      `json:"id"`
		Name       string      `json:"name"`
		Width      float64     `json:"width"`
		Height     float64     `json:"height"`
		Components []Component `json:"components"`
	}
	out := struct {
		Format     string    `json:"format"`
		ExportedAt string    `json:"exportedAt"`
		Project    any       `json:"project"`
		Pages      []outPage `json:"pages"`
		Summary    struct {
			PageCount      int `json:"pageCount"`
			ComponentCount int `json:"componentCount"`
		} `json:"summary"`
	}{
		Format:     exportFormat,
		ExportedAt: time.Now().Format(time.RFC3339),
		Pages:      []outPage{},
		Project: map[string]any{
			"id":     p.ID,
			"name":   p.Name,
			"width":  p.Width,
			"height": p.Height,
		},
	}

	total := 0
	for _, pg := range p.Pages {
		allowed, ok := wanted[pg.ID]
		if !exportAll && !ok {
			continue
		}
		components := []Component{}
		for _, c := range pg.Components {
			if allowed != nil && !allowed[c.ID] {
				continue
			}
			components = append(components, c)
		}
		// When only some components are exported their parent may be missing;
		// clear dangling parentId references (x/y stay page-absolute).
		if !exportAll && allowed != nil {
			kept := make(map[string]bool, len(components))
			for _, c := range components {
				kept[c.ID] = true
			}
			for i := range components {
				if components[i].ParentID != "" && !kept[components[i].ParentID] {
					components[i].ParentID = ""
				}
			}
		}
		if !exportAll && allowed != nil && len(components) == 0 {
			continue
		}
		total += len(components)
		out.Pages = append(out.Pages, outPage{
			ID:         pg.ID,
			Name:       pg.Name,
			Width:      pg.Width,
			Height:     pg.Height,
			Components: components,
		})
	}
	out.Summary.PageCount = len(out.Pages)
	out.Summary.ComponentCount = total

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return ExportFile{}, err
	}
	filename := fmt.Sprintf("%s-export-%s.json", sanitize(p.Name), time.Now().Format("20060102-1504"))
	return ExportFile{Filename: filename, Content: string(b) + "\n"}, nil
}

func sanitize(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "project"
	}
	r := strings.NewReplacer("/", "-", "\\", "-", ":", "-", " ", "_", "\"", "", "'", "")
	return r.Replace(s)
}

// SeedIfEmpty creates the example project on a brand-new store, matching the
// standalone Protolab's first-run experience.
func SeedIfEmpty(store *Store) {
	if len(store.ListProjects()) > 0 {
		return
	}
	p, err := store.CreateProject("示例：电商 App 原型", 375, 812)
	if err != nil {
		return
	}
	pg, err := store.CreatePage(p.ID, "首页", 375, 812)
	if err != nil {
		return
	}
	comps := []Component{
		{ID: newID("c_"), Name: "顶部导航", Note: "固定在顶部，滚动时不跟随；右侧预留购物车入口", Shape: "rect", X: 0, Y: 0, W: 375, H: 64, Radius: 0, Fill: "#1e1f24", Rotation: 0, Opacity: 1},
		{ID: newID("c_"), Name: "搜索框", Note: "点击跳转搜索页（/search），带历史记录与热门词", Shape: "rounded", X: 16, Y: 84, W: 343, H: 44, Radius: 22, Fill: "#f1f2f5", Rotation: 0, Opacity: 1},
		{ID: newID("c_"), Name: "Banner", Note: "自动轮播 3s 一张，点击跳活动页", Shape: "rounded", X: 16, Y: 144, W: 343, H: 150, Radius: 12, Fill: "#4c6ef5", Rotation: 0, Opacity: 1},
		{ID: newID("c_"), Name: "商品卡片 A", Note: "点击进入商品详情", Shape: "rounded", X: 16, Y: 310, W: 164, H: 200, Radius: 12, Fill: "#e9ecef", Rotation: 0, Opacity: 1},
		{ID: newID("c_"), Name: "商品卡片 B", Note: "同上，列表项需横向等距分布", Shape: "rounded", X: 195, Y: 310, W: 164, H: 200, Radius: 12, Fill: "#e9ecef", Rotation: 0, Opacity: 1},
		{ID: newID("c_"), Name: "底部按钮", Note: "主 CTA：加入购物车，未登录时先弹出登录", Shape: "rounded", X: 16, Y: 726, W: 343, H: 56, Radius: 28, Fill: "#12b886", Rotation: 0, Opacity: 1},
	}
	pg.Components = comps
	if _, err := store.UpdatePage(pg.ID, *pg); err != nil {
		log.Printf("写入示例数据失败: %v", err)
	}
	if _, err := store.CreatePage(p.ID, "商品详情", 375, 812); err != nil {
		log.Printf("创建示例页面失败: %v", err)
	}
}

// Load opens the store file and returns the bound service.
func Load(dataPath string) (*Service, error) {
	store, err := NewStore(dataPath)
	if err != nil {
		return nil, err
	}
	SeedIfEmpty(store)
	return NewService(store), nil
}
