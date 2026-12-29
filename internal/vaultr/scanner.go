package vaultr

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"dot/internal/anymd"
)

// LeafExtensions lists the flat-pool content file extensions recognized by Vaultr.
var LeafExtensions = map[string]bool{
	".md":   true,
	".svg":  true,
	".dott": true,
	".xopp": true,
	".epub": true,
	".pdf":  true,
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
}

// Leaf represents one flat-pool entry paired by exact base filename with its
// optional .yaml sidecar and optional companion .svg/.md overlay.
type Leaf struct {
	BaseName      string
	PrimaryPath   string
	Ext           string
	SidecarPath   string
	PairedSVGPath string
	PairedMDPath  string
	Sidecar       *anymd.Sidecar
	ModTime       time.Time
	Size          int64

	// Dynamically evaluated taxonomy fields (never persisted back to raw tags:).
	CategoryID    string
	EffectiveTags []string
	SubtabIDs     []string
}

// DisplayTitle returns the sidecar title or a human-friendly fallback from BaseName.
func (l *Leaf) DisplayTitle() string {
	if l.Sidecar != nil && strings.TrimSpace(l.Sidecar.Title) != "" {
		return strings.TrimSpace(l.Sidecar.Title)
	}
	return HumanTitle(l.BaseName)
}

// IsPair reports whether a .md Leaf has a paired .svg Leaf sharing the same base filename.
func (l *Leaf) IsPair() bool {
	return l.PairedMDPath != "" && l.PairedSVGPath != ""
}

// IsStencil reports whether this Leaf is a reusable stencil or 3-layer object.
func (l *Leaf) IsStencil() bool {
	if l.Sidecar != nil {
		switch strings.ToLower(strings.TrimSpace(l.Sidecar.Kind)) {
		case "stencil", "object":
			return true
		}
	}
	for _, tg := range l.EffectiveTags {
		if strings.EqualFold(tg, "stencil") {
			return true
		}
	}
	return false
}

// JournalGroup clusters Leaves sharing the same sidecar journal: field.
type JournalGroup struct {
	Name       string
	CategoryID string
	Leaves     []*Leaf
}

// VaultIndex holds the in-memory view over a flat-pool vault directory.
type VaultIndex struct {
	Root       string
	Taxonomy   *anymd.Taxonomy
	Leaves     []*Leaf
	ByBase     map[string]*Leaf
	ByCategory map[string][]*Leaf
	Stencils   []*Leaf
}

// ScanVault treats root as a flat pool of Leaves paired with exact-basename
// .yaml sidecars, evaluates _taxonomy.yaml in memory, and never mutates files.
func ScanVault(root string) (*VaultIndex, error) {
	tax, err := anymd.LoadTaxonomy(root)
	if err != nil {
		return nil, err
	}
	idx := &VaultIndex{
		Root:       root,
		Taxonomy:   tax,
		ByBase:     map[string]*Leaf{},
		ByCategory: map[string][]*Leaf{},
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return idx, nil
		}
		return nil, err
	}

	type baseFiles struct {
		paths   map[string]string // lowercase ext -> full path
		info    map[string]os.FileInfo
		yaml    string
		yamlInf os.FileInfo
	}
	byBase := map[string]*baseFiles{}
	var bases []string
	get := func(base string) *baseFiles {
		bf := byBase[base]
		if bf == nil {
			bf = &baseFiles{paths: map[string]string{}, info: map[string]os.FileInfo{}}
			byBase[base] = bf
			bases = append(bases, base)
		}
		return bf
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == anymd.TaxonomyFileName || name == LockFileName {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if base == "" {
			continue
		}
		full := filepath.Join(root, name)
		inf, err := e.Info()
		if err != nil {
			continue
		}
		if ext == ".yaml" || ext == ".yml" {
			bf := get(base)
			if bf.yaml == "" || ext == ".yaml" {
				bf.yaml = full
				bf.yamlInf = inf
			}
			continue
		}
		if !LeafExtensions[ext] {
			continue
		}
		bf := get(base)
		bf.paths[ext] = full
		bf.info[ext] = inf
	}

	sort.Strings(bases)
	priority := []string{".md", ".dott", ".xopp", ".svg", ".epub", ".pdf", ".png", ".jpg", ".jpeg", ".gif"}

	for _, base := range bases {
		bf := byBase[base]
		var sc *anymd.Sidecar
		if bf.yaml != "" {
			if parsed, err := anymd.LoadSidecar(bf.yaml); err == nil {
				sc = parsed
			}
		}

		var primaryExt, primaryPath string
		for _, ext := range priority {
			if p, ok := bf.paths[ext]; ok {
				primaryExt = ext
				primaryPath = p
				break
			}
		}

		// Standalone .yaml files qualify as Leaves only when kind is "object" or "stencil".
		if primaryPath == "" {
			if sc == nil {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(sc.Kind))
			if kind != "object" && kind != "stencil" {
				continue
			}
			primaryExt = ".yaml"
			primaryPath = bf.yaml
		}

		inf := bf.info[primaryExt]
		if inf == nil {
			inf = bf.yamlInf
		}
		if sc == nil {
			sc = anymd.NewSidecar(base, HumanTitle(base), "", "leaf")
		} else if sc.ID == "" {
			sc.ID = base
		}

		leaf := &Leaf{
			BaseName:      base,
			PrimaryPath:   primaryPath,
			Ext:           primaryExt,
			SidecarPath:   bf.yaml,
			PairedMDPath:  bf.paths[".md"],
			PairedSVGPath: bf.paths[".svg"],
			Sidecar:       sc,
		}
		if inf != nil {
			leaf.ModTime = inf.ModTime()
			leaf.Size = inf.Size()
		}

		evalExt := primaryExt
		if evalExt == ".yaml" {
			// Standalone object/stencil YAML files default to the art category if unspecified.
			evalExt = ".svg"
		}
		eval := tax.Evaluate(sc, evalExt)
		leaf.CategoryID = eval.CategoryID
		leaf.EffectiveTags = eval.EffectiveTags
		leaf.SubtabIDs = eval.SubtabIDs

		idx.Leaves = append(idx.Leaves, leaf)
		idx.ByBase[base] = leaf
		idx.ByCategory[leaf.CategoryID] = append(idx.ByCategory[leaf.CategoryID], leaf)
		if leaf.IsStencil() {
			idx.Stencils = append(idx.Stencils, leaf)
		}
	}

	// Default ordering: newest modified first, then BaseName ascending.
	sort.Slice(idx.Leaves, func(i, j int) bool {
		if !idx.Leaves[i].ModTime.Equal(idx.Leaves[j].ModTime) {
			return idx.Leaves[i].ModTime.After(idx.Leaves[j].ModTime)
		}
		return idx.Leaves[i].BaseName < idx.Leaves[j].BaseName
	})
	for cat := range idx.ByCategory {
		ls := idx.ByCategory[cat]
		sort.Slice(ls, func(i, j int) bool {
			if !ls[i].ModTime.Equal(ls[j].ModTime) {
				return ls[i].ModTime.After(ls[j].ModTime)
			}
			return ls[i].BaseName < ls[j].BaseName
		})
	}
	return idx, nil
}

// Filter returns Leaves matching the optional categoryID, subtabID, and query string.
// Passing "" or "all" for categoryID/subtabID disables that filter.
func (idx *VaultIndex) Filter(categoryID, subtabID, query string) []*Leaf {
	if idx == nil {
		return nil
	}
	catAll := categoryID == "" || strings.EqualFold(categoryID, "all")
	subAll := subtabID == "" || strings.EqualFold(subtabID, "all")
	q := strings.ToLower(strings.TrimSpace(query))

	var out []*Leaf
	for _, l := range idx.Leaves {
		if !catAll && !strings.EqualFold(l.CategoryID, categoryID) {
			continue
		}
		if !subAll && !slices.ContainsFunc(l.SubtabIDs, func(s string) bool { return strings.EqualFold(s, subtabID) }) {
			continue
		}
		if q != "" && !leafMatchesQuery(l, q) {
			continue
		}
		out = append(out, l)
	}
	return out
}

func leafMatchesQuery(l *Leaf, q string) bool {
	if strings.Contains(strings.ToLower(l.DisplayTitle()), q) {
		return true
	}
	if strings.Contains(strings.ToLower(l.BaseName), q) {
		return true
	}
	if l.Sidecar != nil && strings.Contains(strings.ToLower(l.Sidecar.Journal), q) {
		return true
	}
	for _, tg := range l.EffectiveTags {
		if strings.Contains(strings.ToLower(tg), q) || ("#"+strings.ToLower(tg)) == q {
			return true
		}
	}
	return false
}

// GroupByJournal clusters leaves sharing a non-empty sidecar journal: field
// into JournalGroups, returning remaining ungrouped leaves separately.
func (idx *VaultIndex) GroupByJournal(leaves []*Leaf) ([]JournalGroup, []*Leaf) {
	byName := map[string]*JournalGroup{}
	var names []string
	var ungrouped []*Leaf

	for _, l := range leaves {
		j := ""
		if l.Sidecar != nil {
			j = strings.TrimSpace(l.Sidecar.Journal)
		}
		if j == "" {
			ungrouped = append(ungrouped, l)
			continue
		}
		key := strings.ToLower(j)
		g := byName[key]
		if g == nil {
			g = &JournalGroup{Name: j, CategoryID: l.CategoryID}
			byName[key] = g
			names = append(names, key)
		}
		g.Leaves = append(g.Leaves, l)
	}
	sort.Strings(names)
	groups := make([]JournalGroup, 0, len(names))
	for _, k := range names {
		groups = append(groups, *byName[k])
	}
	return groups, ungrouped
}
