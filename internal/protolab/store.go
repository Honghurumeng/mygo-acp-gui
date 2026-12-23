package protolab

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- 数据模型 ----------

// Component 是画布上的一个基础组件：名称 + 宽高 + 圆角/方角 + 颜色 + 位置。
type Component struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID string  `json:"parentId,omitempty"` // 父组件 ID；空表示在顶层。图层树据此组装
	Note     string  `json:"note,omitempty"`     // 备注：交互说明、跳转逻辑等
	Shape    string  `json:"shape"`              // rect | rounded
	X        float64 `json:"x"`                  // 页面左上角为原点的位置
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Radius   float64 `json:"radius"`
	Fill     string  `json:"fill"`
	Rotation float64 `json:"rotation"`
	Opacity  float64 `json:"opacity"`
}

// Page 是一张原型页面，拥有独立的画布尺寸。
type Page struct {
	ID         string      `json:"id"`
	ProjectID  string      `json:"projectId"`
	Name       string      `json:"name"`
	Width      float64     `json:"width"`
	Height     float64     `json:"height"`
	Components []Component `json:"components"`
	CreatedAt  time.Time   `json:"createdAt"`
	UpdatedAt  time.Time   `json:"updatedAt"`
}

// Project 是一个项目，保存默认页面尺寸。
type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Width     float64   `json:"width"`
	Height    float64   `json:"height"`
	Pages     []*Page   `json:"pages"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ---------- 存储层 ----------

type Store struct {
	mu   sync.RWMutex
	path string
	Data struct {
		Projects []*Project `json:"projects"`
	} `json:"-"`
	projects []*Project
}

var ErrNotFound = errors.New("not found")

func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err == nil {
		var f struct {
			Projects []*Project `json:"projects"`
		}
		if err := json.Unmarshal(b, &f); err == nil {
			s.projects = f.Projects
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if s.projects == nil {
		s.projects = []*Project{}
	}
	return s, nil
}

// flush 必须在持有写锁时调用。
func (s *Store) flush() error {
	f := map[string]any{"projects": s.projects}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func now() time.Time { return time.Now().UTC() }

// uniquePageName 让同一项目内的页面名称不重复：重名时自动追加 " 2"、" 3"…
func uniquePageName(p *Project, name string) string {
	taken := make(map[string]bool, len(p.Pages))
	for _, pg := range p.Pages {
		taken[pg.Name] = true
	}
	if !taken[name] {
		return name
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s %d", name, i)
		if !taken[cand] {
			return cand
		}
	}
}

// uniqueProjectName 让项目名称不重复：重名时追加 " 2"、" 3"…
// 如果名字本身是上一次自动编号的结果（如 "原型 2"，且 "原型" 已被占用），
// 就从词干重新编号，避免出现 "原型 2 2" 这种层层叠加。
// 必须在持有写锁时调用。
func (s *Store) uniqueProjectName(name string) string {
	taken := make(map[string]bool, len(s.projects))
	for _, p := range s.projects {
		taken[p.Name] = true
	}
	if !taken[name] {
		return name
	}

	stem := name
	if m := trailingNumber.FindStringSubmatch(name); m != nil {
		if cand := strings.TrimSpace(name[:len(name)-len(m[0])]); cand != "" && taken[cand] {
			stem = cand
		}
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s %d", stem, i)
		if !taken[cand] {
			return cand
		}
	}
}

// trailingNumber 匹配名字末尾自动追加的编号（空格 + 数字）。
var trailingNumber = regexp.MustCompile(`\s+\d+$`)

// ImportPage 是导入时的一页草稿：页面名、画布尺寸与组件。
// 其中的 ID 全部会被丢弃，由 ImportProject 重新生成。
type ImportPage struct {
	Name       string
	Width      float64
	Height     float64
	Components []Component
}

// ---------- 项目 ----------

func (s *Store) ListProjects() []*Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Project, len(s.projects))
	copy(out, s.projects)
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (s *Store) GetProject(id string) (*Project, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.projects {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) CreateProject(name string, w, h float64) (*Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &Project{
		ID:        newID("pj_"),
		Name:      name,
		Width:     w,
		Height:    h,
		Pages:     []*Page{},
		CreatedAt: now(),
		UpdatedAt: now(),
	}
	s.projects = append(s.projects, p)
	return p, s.flush()
}

// ImportProject 用导出文件的内容创建一个全新的项目：项目、页面、组件都会分配新 ID，
// 项目名与页面名都避开已有名称（重名时追加 " 2"、" 3"…），不会覆盖任何已有数据。
func (s *Store) ImportProject(name string, w, h float64, pages []ImportPage) (*Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if name = strings.TrimSpace(name); name == "" {
		name = "导入的项目"
	}
	// 项目尺寸缺失时退回第一个页面的尺寸，再退回默认值
	if (w <= 0 || h <= 0) && len(pages) > 0 && pages[0].Width > 0 && pages[0].Height > 0 {
		w, h = pages[0].Width, pages[0].Height
	}
	if w <= 0 {
		w = 375
	}
	if h <= 0 {
		h = 812
	}

	p := &Project{
		ID:        newID("pj_"),
		Name:      s.uniqueProjectName(name),
		Width:     w,
		Height:    h,
		Pages:     []*Page{},
		CreatedAt: now(),
		UpdatedAt: now(),
	}

	for i, src := range pages {
		pageName := strings.TrimSpace(src.Name)
		if pageName == "" {
			pageName = fmt.Sprintf("页面 %d", i+1)
		}
		pw, ph := src.Width, src.Height
		if pw <= 0 {
			pw = w
		}
		if ph <= 0 {
			ph = h
		}
		comps := make([]Component, 0, len(src.Components))
		// 组件 ID 不能复用，否则会和来源项目串；父子引用同步映射。
		comps = append(comps, remapComponentIDs(src.Components)...)
		page := &Page{
			ID:         newID("pg_"),
			ProjectID:  p.ID,
			Name:       uniquePageName(p, pageName),
			Width:      pw,
			Height:     ph,
			Components: comps,
			CreatedAt:  now(),
			UpdatedAt:  now(),
		}
		breakParentCycles(page)
		p.Pages = append(p.Pages, page)
	}

	s.projects = append(s.projects, p)
	return p, s.flush()
}

// remapComponentIDs 给一组组件重新分配 ID，并把 parentId 同步映射到新 ID。
// 按索引生成 ID，所以输入里即使有重复或为空的 ID 也不会撞车；父级找不到时退回顶层。
func remapComponentIDs(src []Component) []Component {
	newIDs := make([]string, len(src))
	byOld := make(map[string]string, len(src))
	for i, c := range src {
		newIDs[i] = newID("c_")
		if c.ID != "" && byOld[c.ID] == "" {
			byOld[c.ID] = newIDs[i]
		}
	}
	out := make([]Component, len(src))
	for i, c := range src {
		c.ID = newIDs[i]
		c.ParentID = byOld[c.ParentID]
		out[i] = c
	}
	return out
}

// breakParentCycles 清理页内的父级引用：指向不存在的组件、指向自己或形成环时改为顶层，
// 保证前端拿到的层级一定能组装成一棵树。
func breakParentCycles(pg *Page) {
	parent := make(map[string]string, len(pg.Components))
	valid := make(map[string]bool, len(pg.Components))
	for _, c := range pg.Components {
		valid[c.ID] = true
		parent[c.ID] = c.ParentID
	}
	for _, c := range pg.Components {
		cur := parent[c.ID]
		seen := make(map[string]bool)
		for cur != "" {
			if cur == c.ID || !valid[cur] || seen[cur] {
				parent[c.ID] = ""
				break
			}
			seen[cur] = true
			cur = parent[cur]
		}
	}
	for i := range pg.Components {
		pg.Components[i].ParentID = parent[pg.Components[i].ID]
	}
}

func (s *Store) UpdateProject(id, name string, w, h float64) (*Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		if p.ID == id {
			if name != "" {
				p.Name = name
			}
			if w > 0 && h > 0 {
				p.Width, p.Height = w, h
			}
			p.UpdatedAt = now()
			return p, s.flush()
		}
	}
	return nil, ErrNotFound
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.projects {
		if p.ID == id {
			s.projects = append(s.projects[:i], s.projects[i+1:]...)
			return s.flush()
		}
	}
	return ErrNotFound
}

// ---------- 页面 ----------

func (s *Store) GetPage(id string) (*Page, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.projects {
		for _, pg := range p.Pages {
			if pg.ID == id {
				return pg, nil
			}
		}
	}
	return nil, ErrNotFound
}

func (s *Store) CreatePage(projectID, name string, w, h float64) (*Page, error) {
	return s.CreatePageFrom(projectID, "", name, w, h)
}

// CreatePageFrom 新建页面。srcPageID 非空时，把该页面的组件整套复制到新页面
// （组件会分配新的 ID，模板页本身不受影响），未指定尺寸/名称时沿用来源页面。
func (s *Store) CreatePageFrom(projectID, srcPageID, name string, w, h float64) (*Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var proj *Project
	var src *Page
	for _, p := range s.projects {
		if p.ID != projectID {
			continue
		}
		proj = p
		if srcPageID != "" {
			for _, pg := range p.Pages {
				if pg.ID == srcPageID {
					src = pg
					break
				}
			}
			if src == nil {
				return nil, ErrNotFound
			}
		}
		break
	}
	if proj == nil {
		return nil, ErrNotFound
	}

	comps := []Component{}
	if src != nil {
		// 复制出来的组件必须是新 ID，否则导出范围/引用会串；
		// parentId 也要跟着映射，否则副本的父子关系会指回源页面的组件。
		comps = remapComponentIDs(src.Components)
	}

	if name == "" {
		if src != nil {
			name = src.Name + " 副本"
		} else {
			name = "未命名页面"
		}
	}
	name = uniquePageName(proj, name)
	if w <= 0 {
		if src != nil {
			w = src.Width
		} else {
			w = proj.Width
		}
	}
	if h <= 0 {
		if src != nil {
			h = src.Height
		} else {
			h = proj.Height
		}
	}

	pg := &Page{
		ID:         newID("pg_"),
		ProjectID:  proj.ID,
		Name:       name,
		Width:      w,
		Height:     h,
		Components: comps,
		CreatedAt:  now(),
		UpdatedAt:  now(),
	}
	breakParentCycles(pg)
	proj.Pages = append(proj.Pages, pg)
	proj.UpdatedAt = now()
	return pg, s.flush()
}

func (s *Store) UpdatePage(id string, in Page) (*Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		for _, pg := range p.Pages {
			if pg.ID == id {
				if in.Name != "" {
					pg.Name = in.Name
				}
				if in.Width > 0 && in.Height > 0 {
					pg.Width, pg.Height = in.Width, in.Height
				}
				if in.Components != nil {
					pg.Components = in.Components
				}
				pg.UpdatedAt = now()
				p.UpdatedAt = now()
				return pg, s.flush()
			}
		}
	}
	return nil, ErrNotFound
}

func (s *Store) DeletePage(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		for i, pg := range p.Pages {
			if pg.ID == id {
				p.Pages = append(p.Pages[:i], p.Pages[i+1:]...)
				p.UpdatedAt = now()
				return s.flush()
			}
		}
	}
	return ErrNotFound
}
