package anymd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// TaxonomyFileName is the canonical taxonomy configuration file at a vault root.
const TaxonomyFileName = "_taxonomy.yaml"

// Taxonomy represents a vault's _taxonomy.yaml configuration.
type Taxonomy struct {
	Version    int                 `yaml:"version"`
	Vault      string              `yaml:"vault"`
	Defaults   TaxonomyDefaults    `yaml:"defaults"`
	Categories []Category          `yaml:"categories"`
	Implies    map[string][]string `yaml:"implies"`
}

// TaxonomyDefaults controls fallback routing and case sensitivity.
type TaxonomyDefaults struct {
	UncategorizedTab string `yaml:"uncategorized_tab"`
	MatchCase        bool   `yaml:"match_case"`
}

// Category defines a top-level Bookcase manila tab.
type Category struct {
	ID       string   `yaml:"id"`
	Label    string   `yaml:"label"`
	Color    string   `yaml:"color"`
	MatchExt []string `yaml:"match_ext"`
	Subtabs  []Subtab `yaml:"subtabs"`
}

// Subtab defines a nested tag sub-tab inside a Category.
type Subtab struct {
	ID       string   `yaml:"id"`
	Label    string   `yaml:"label"`
	Includes []string `yaml:"includes"`
}

// EvalResult holds the dynamically computed taxonomy placement for a Leaf.
// EffectiveTags is strictly in-memory; the sidecar's raw tags are never mutated.
type EvalResult struct {
	CategoryID    string
	EffectiveTags []string
	SubtabIDs     []string
}

// DefaultTaxonomy returns the canonical Section 4 taxonomy from ANYMD_SPEC.md.
func DefaultTaxonomy(vaultName string) *Taxonomy {
	if strings.TrimSpace(vaultName) == "" {
		vaultName = "default"
	}
	return &Taxonomy{
		Version: 1,
		Vault:   vaultName,
		Defaults: TaxonomyDefaults{
			UncategorizedTab: "inbox",
			MatchCase:        false,
		},
		Categories: []Category{
			{
				ID:       "ebooks",
				Label:    "Ebooks",
				Color:    "#8e6ec8",
				MatchExt: []string{".epub", ".pdf"},
				Subtabs: []Subtab{
					{ID: "romance", Label: "Romance", Includes: []string{"cheek-kiss", "slow-burn", "friends-to-lovers", "fluff", "bl", "mm"}},
					{ID: "litrpg", Label: "LitRPG", Includes: []string{"system", "quick-transmigration", "progression"}},
					{ID: "fantasy", Label: "Fantasy", Includes: []string{"urban-fantasy", "paranormal", "shifters"}},
				},
			},
			{
				ID:       "notes",
				Label:    "Notes",
				Color:    "#5b8ec9",
				MatchExt: []string{".md"},
				Subtabs: []Subtab{
					{ID: "writing", Label: "Writing", Includes: []string{"stanzas", "world-bible", "draft", "micro-story"}},
					{ID: "dev", Label: "Dev", Includes: []string{"anymd", "vaultr", "go", "blueprint"}},
				},
			},
			{
				ID:       "art",
				Label:    "Art",
				Color:    "#c97a9e",
				MatchExt: []string{".svg", ".dott", ".png"},
				Subtabs: []Subtab{
					{ID: "stencils", Label: "Stencils", Includes: []string{"stencil", "glyph", "punch"}},
					{ID: "sketches", Label: "Sketches", Includes: []string{"character", "paperdoll", "doodle"}},
				},
			},
		},
		Implies: map[string][]string{
			"cheek-kiss":           {"affection", "romance"},
			"slow-burn":            {"romance"},
			"friends-to-lovers":    {"romance"},
			"bl":                   {"romance", "lgbtq"},
			"mm":                   {"romance", "lgbtq"},
			"quick-transmigration": {"litrpg", "system"},
			"glyph":                {"stencil"},
		},
	}
}

// ParseTaxonomy parses _taxonomy.yaml bytes into a Taxonomy.
func ParseTaxonomy(data []byte) (*Taxonomy, error) {
	t := &Taxonomy{}
	if err := yaml.Unmarshal(data, t); err != nil {
		return nil, fmt.Errorf("parse taxonomy yaml: %w", err)
	}
	if t.Defaults.UncategorizedTab == "" {
		t.Defaults.UncategorizedTab = "inbox"
	}
	return t, nil
}

// LoadTaxonomy reads <vaultDir>/_taxonomy.yaml. If the file does not exist,
// it returns DefaultTaxonomy(filepath.Base(vaultDir)).
func LoadTaxonomy(vaultDir string) (*Taxonomy, error) {
	path := filepath.Join(vaultDir, TaxonomyFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultTaxonomy(filepath.Base(vaultDir)), nil
		}
		return nil, err
	}
	return ParseTaxonomy(data)
}

// WriteTaxonomy writes t to <vaultDir>/_taxonomy.yaml atomically.
func WriteTaxonomy(vaultDir string, t *Taxonomy) error {
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(t)
	if err != nil {
		return fmt.Errorf("marshal taxonomy yaml: %w", err)
	}
	path := filepath.Join(vaultDir, TaxonomyFileName)
	tmp, err := os.CreateTemp(vaultDir, ".taxonomy-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (t *Taxonomy) norm(s string) string {
	s = strings.TrimSpace(s)
	if t == nil || !t.Defaults.MatchCase {
		return strings.ToLower(s)
	}
	return s
}

func (t *Taxonomy) uncategorizedTab() string {
	if t != nil && strings.TrimSpace(t.Defaults.UncategorizedTab) != "" {
		return strings.TrimSpace(t.Defaults.UncategorizedTab)
	}
	return "inbox"
}

// ResolveCategory evaluates the top-level Category tab strictly in Section 4 order:
//  1. Sidecar category: field (non-empty)
//  2. Fallback match_ext (normalized lowercase extension with leading dot)
//  3. Fallback defaults.uncategorized_tab ("inbox")
func (t *Taxonomy) ResolveCategory(sidecar *Sidecar, ext string) string {
	if sidecar != nil && strings.TrimSpace(sidecar.Category) != "" {
		cat := strings.TrimSpace(sidecar.Category)
		want := t.norm(cat)
		if t != nil {
			for _, c := range t.Categories {
				if t.norm(c.ID) == want {
					return c.ID
				}
			}
		}
		return cat
	}
	normExt := strings.ToLower(strings.TrimSpace(ext))
	if normExt != "" && !strings.HasPrefix(normExt, ".") {
		normExt = "." + normExt
	}
	if t != nil && normExt != "" {
		for _, c := range t.Categories {
			for _, m := range c.MatchExt {
				me := strings.ToLower(strings.TrimSpace(m))
				if me != "" && !strings.HasPrefix(me, ".") {
					me = "." + me
				}
				if me == normExt {
					return c.ID
				}
			}
		}
	}
	return t.uncategorizedTab()
}

// ExpandTags recursively expands rawTags via t.Implies in memory with a visited
// cycle guard. It never mutates rawTags and preserves discovery order without duplicates.
func (t *Taxonomy) ExpandTags(rawTags []string) []string {
	visited := make(map[string]bool, len(rawTags)*2)
	out := make([]string, 0, len(rawTags))

	var impliesNorm map[string][]string
	if t != nil && len(t.Implies) > 0 {
		impliesNorm = make(map[string][]string, len(t.Implies))
		for k, vs := range t.Implies {
			nk := t.norm(k)
			if nk == "" {
				continue
			}
			impliesNorm[nk] = append(impliesNorm[nk], vs...)
		}
	}

	var visit func(tag string)
	visit = func(tag string) {
		trimmed := strings.TrimSpace(tag)
		if trimmed == "" {
			return
		}
		key := t.norm(trimmed)
		if visited[key] {
			return
		}
		visited[key] = true
		out = append(out, trimmed)
		if impliesNorm != nil {
			for _, implied := range impliesNorm[key] {
				visit(implied)
			}
		}
	}

	for _, tag := range rawTags {
		visit(tag)
	}
	return out
}

// MatchSubtabs returns all subtab IDs under categoryID whose includes intersect
// effectiveTags. Multi-home matches are all returned without file duplication.
func (t *Taxonomy) MatchSubtabs(categoryID string, effectiveTags []string) []string {
	if t == nil || len(effectiveTags) == 0 {
		return nil
	}
	cat := t.FindCategory(categoryID)
	if cat == nil {
		return nil
	}
	tagSet := make(map[string]bool, len(effectiveTags))
	for _, tg := range effectiveTags {
		if k := t.norm(tg); k != "" {
			tagSet[k] = true
		}
	}
	var matched []string
	for _, st := range cat.Subtabs {
		for _, inc := range st.Includes {
			if tagSet[t.norm(inc)] {
				matched = append(matched, st.ID)
				break
			}
		}
	}
	return matched
}

// FindCategory looks up a Category by ID using the taxonomy's case rule.
func (t *Taxonomy) FindCategory(id string) *Category {
	if t == nil {
		return nil
	}
	want := t.norm(id)
	for i := range t.Categories {
		if t.norm(t.Categories[i].ID) == want {
			return &t.Categories[i]
		}
	}
	return nil
}

// Evaluate executes all three Section 4 indexer steps in memory.
func (t *Taxonomy) Evaluate(sidecar *Sidecar, ext string) EvalResult {
	catID := t.ResolveCategory(sidecar, ext)
	var rawTags []string
	if sidecar != nil {
		rawTags = sidecar.Tags
	}
	eff := t.ExpandTags(rawTags)
	subtabs := t.MatchSubtabs(catID, eff)
	return EvalResult{
		CategoryID:    catID,
		EffectiveTags: eff,
		SubtabIDs:     subtabs,
	}
}
