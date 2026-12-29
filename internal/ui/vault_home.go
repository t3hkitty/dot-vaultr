package ui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/explorer"

	"dot/internal/anymd"
	"dot/internal/document"
	"dot/internal/object3l"
	"dot/internal/settings"
	"dot/internal/vaultr"
)

// vaultHomeState holds state for the Vault -> Bookcase -> Journal -> Leaf browser.
type vaultHomeState struct {
	enabled       bool
	idx           *vaultr.VaultIndex
	loadedRoot    string
	activeCat     string // "all", category ID, or uncategorized tab ID
	activeSubtab  string // "all" or subtab ID
	activeJournal string // "" when not drilled into a journal
	groupJournals bool   // true = group leaves sharing journal: into Journal cards

	addVaultOpen   bool
	addVaultBtn    widget.Clickable
	chooseVaultBtn widget.Clickable
	pathToggleBtn  widget.Clickable
	addVaultEd     widget.Editor
	addVaultOK     widget.Clickable
	addVaultCancel widget.Clickable
	refreshBtn     widget.Clickable

	modeLeavesBtn   widget.Clickable
	modeJournalsBtn widget.Clickable
	journalBackBtn  widget.Clickable

	vaultBtns    map[string]*widget.Clickable
	catBtns      map[string]*widget.Clickable
	subtabBtns   map[string]*widget.Clickable
	journalBtns  map[string]*widget.Clickable
	leafOpenBtns map[string]*widget.Clickable
	leafMoveBtns map[string]*widget.Clickable

	tabScroll    widget.List
	subtabScroll widget.List
	list         widget.List

	svgSourcePath string // lossless .svg source when open on canvas
	mdUI          mdLeafState
	moveUI        moveVaultState
}

func (a *App) useVaultHome() bool {
	if a.vaultUI.enabled || a.cfg.ActiveVault != "" || len(a.cfg.Vaults) > 0 {
		return true
	}
	_, err := os.Stat(filepath.Join(a.cfg.Dir(), anymd.TaxonomyFileName))
	return err == nil
}

func (a *App) activeVaultRoot() string {
	return a.cfg.ActiveVaultDir()
}

func (a *App) ensureVaultLoaded() {
	v := &a.vaultUI
	root := a.activeVaultRoot()
	if v.idx == nil || filepath.Clean(v.loadedRoot) != filepath.Clean(root) {
		a.refreshVault()
	}
}

func (a *App) refreshVault() {
	v := &a.vaultUI
	root := a.activeVaultRoot()
	idx, err := vaultr.ScanVault(root)
	if err != nil {
		idx = &vaultr.VaultIndex{
			Root:       root,
			Taxonomy:   anymd.DefaultTaxonomy(filepath.Base(root)),
			ByBase:     map[string]*vaultr.Leaf{},
			ByCategory: map[string][]*vaultr.Leaf{},
		}
	}
	v.idx = idx
	v.loadedRoot = root
	if v.activeCat == "" {
		v.activeCat = "all"
	}
	if v.activeSubtab == "" {
		v.activeSubtab = "all"
	}
	// Vault stencils change whenever a vault refreshes.
	a.stickerUI.vaultLoaded = false
}

func (a *App) switchVault(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	clean := filepath.Clean(dir)
	a.cfg.AddVault(clean)
	a.cfg.ActiveVault = clean
	a.cfg.SaveDir = clean
	_ = settings.Save(a.collectSettings())
	a.vaultUI.activeCat = "all"
	a.vaultUI.activeSubtab = "all"
	a.vaultUI.activeJournal = ""
	a.refreshVault()
	a.scanNotes()
	a.notifyRaw("Switched vault to " + filepath.Base(clean))
}

func (a *App) chooseVaultFolder() {
	if a.exp == nil {
		a.vaultUI.addVaultOpen = true
		a.vaultUI.addVaultEd.SingleLine = true
		return
	}
	a.async(func() func() {
		dir, err := a.exp.ChooseFolder()
		if err != nil {
			if errors.Is(err, explorer.ErrUserDecline) {
				return nil
			}
			return func() {
				a.vaultUI.addVaultOpen = true
				a.vaultUI.addVaultEd.SingleLine = true
				a.notifyRaw("Folder picker unavailable: " + err.Error())
			}
		}
		if dir == "" {
			return nil
		}
		return func() { a.switchVault(dir) }
	})
}

func (a *App) vaultListDirs() []string {
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		if strings.TrimSpace(d) == "" {
			return
		}
		c := filepath.Clean(d)
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	add(a.activeVaultRoot())
	for _, d := range a.cfg.Vaults {
		add(d)
	}
	add(a.cfg.Dir())
	return out
}

func btnFor(m *map[string]*widget.Clickable, key string) *widget.Clickable {
	if *m == nil {
		*m = map[string]*widget.Clickable{}
	}
	b := (*m)[key]
	if b == nil {
		b = &widget.Clickable{}
		(*m)[key] = b
	}
	return b
}

func (a *App) vaultHomeClicks(gtx C) {
	v := &a.vaultUI
	a.ensureVaultLoaded()

	if v.refreshBtn.Clicked(gtx) {
		a.refreshVault()
		a.notify("Vault index refreshed")
	}
	if v.addVaultBtn.Clicked(gtx) || v.chooseVaultBtn.Clicked(gtx) {
		a.chooseVaultFolder()
	}
	if v.pathToggleBtn.Clicked(gtx) {
		v.addVaultOpen = !v.addVaultOpen
		v.addVaultEd.SingleLine = true
	}
	if v.addVaultCancel.Clicked(gtx) {
		v.addVaultOpen = false
	}
	if v.addVaultOK.Clicked(gtx) {
		dir := strings.TrimSpace(v.addVaultEd.Text())
		if dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				a.notifyRaw("Couldn't access vault: " + err.Error())
			} else {
				v.addVaultOpen = false
				v.addVaultEd.SetText("")
				a.switchVault(dir)
			}
		}
	}
	for _, dir := range a.vaultListDirs() {
		if b := btnFor(&v.vaultBtns, dir); b.Clicked(gtx) {
			a.switchVault(dir)
		}
	}
	if v.modeLeavesBtn.Clicked(gtx) {
		v.groupJournals = false
		v.activeJournal = ""
	}
	if v.modeJournalsBtn.Clicked(gtx) {
		v.groupJournals = true
		v.activeJournal = ""
	}
	if v.journalBackBtn.Clicked(gtx) {
		v.activeJournal = ""
	}
	if v.idx != nil && v.idx.Taxonomy != nil {
		if btnFor(&v.catBtns, "all").Clicked(gtx) {
			v.activeCat = "all"
			v.activeSubtab = "all"
			v.activeJournal = ""
		}
		for _, c := range v.idx.Taxonomy.Categories {
			if btnFor(&v.catBtns, c.ID).Clicked(gtx) {
				v.activeCat = c.ID
				v.activeSubtab = "all"
				v.activeJournal = ""
			}
		}
		uncat := v.idx.Taxonomy.Defaults.UncategorizedTab
		if uncat == "" {
			uncat = "inbox"
		}
		if btnFor(&v.catBtns, uncat).Clicked(gtx) {
			v.activeCat = uncat
			v.activeSubtab = "all"
			v.activeJournal = ""
		}
		if cat := v.idx.Taxonomy.FindCategory(v.activeCat); cat != nil {
			if btnFor(&v.subtabBtns, "all").Clicked(gtx) {
				v.activeSubtab = "all"
			}
			for _, st := range cat.Subtabs {
				if btnFor(&v.subtabBtns, st.ID).Clicked(gtx) {
					v.activeSubtab = st.ID
				}
			}
		}
	}
	if v.idx != nil {
		leaves := v.idx.Filter(v.activeCat, v.activeSubtab, a.homeUI.search.Text())
		groups, _ := v.idx.GroupByJournal(leaves)
		for _, g := range groups {
			if btnFor(&v.journalBtns, g.Name).Clicked(gtx) {
				v.activeJournal = g.Name
			}
		}
		for _, l := range leaves {
			if btnFor(&v.leafOpenBtns, l.BaseName).Clicked(gtx) {
				a.openLeaf(l)
			}
			if btnFor(&v.leafMoveBtns, l.BaseName).Clicked(gtx) {
				a.openMoveVaultForLeaf(l)
			}
		}
	}
}

// openLeaf opens a Vault Leaf in its native view:
//   - .md + .svg pair: .md Leaf view (left) + .svg canvas (right split pane)
//   - .md: Markdown Leaf view (lossless raw editor + preview + Project to Canvas)
//   - .svg: dot native canvas (retaining lossless .svg source path)
//   - .yaml (object/stencil): dot native canvas via InsertObject3L
//   - .dott / .xopp / .pdf: existing notebook / PDF openers
func (a *App) openLeaf(l *vaultr.Leaf) {
	if l == nil {
		return
	}
	a.vaultUI.svgSourcePath = ""
	if l.IsPair() {
		a.openMDLeaf(l.PairedMDPath, l.SidecarPath)
		a.openPairedSVGInSplit(l.PairedSVGPath)
		a.home = false
		return
	}
	switch strings.ToLower(l.Ext) {
	case ".md":
		a.openMDLeaf(l.PrimaryPath, l.SidecarPath)
		a.home = false
	case ".svg":
		a.openSVGLeafOnCanvas(l.PrimaryPath, l.DisplayTitle())
	case ".yaml":
		obj, err := object3l.LoadYAML(l.PrimaryPath)
		if err != nil {
			a.notifyRaw("Couldn't open stencil: " + err.Error())
			return
		}
		a.setDocument(newFromDefaults(a.cfg), "")
		if err := a.cv.InsertObject3L(obj); err != nil {
			a.notifyRaw("Couldn't insert object: " + err.Error())
			return
		}
		a.home = false
		a.notifyRaw("Opened " + l.DisplayTitle())
	case ".pdf":
		a.openPDF(l.PrimaryPath)
	case ".dott", ".xopp", ".ink", ".xoj":
		a.openAsync(l.PrimaryPath, nil)
	default:
		openExternal(l.PrimaryPath)
	}
}

func (a *App) openSVGLeafOnCanvas(svgPath, title string) {
	data, err := os.ReadFile(svgPath)
	if err != nil {
		a.notifyRaw("Couldn't read SVG: " + err.Error())
		return
	}
	a.vaultUI.mdUI.on = false
	a.vaultUI.svgSourcePath = svgPath
	a.setDocument(newFromDefaults(a.cfg), "")
	msg, err := a.cv.InsertSVG(data, svgPath)
	if err != nil {
		a.notifyRaw("Couldn't import SVG: " + err.Error())
		return
	}
	a.home = false
	a.notifyRaw(title + " · " + msg)
}

func (a *App) openPairedSVGInSplit(svgPath string) {
	if a.pane == nil {
		a.toggleSplit()
	}
	if a.pane != nil {
		a.pane.openSVGLeafOnCanvas(svgPath, filepath.Base(svgPath))
	}
}

// ingestAndOpenLeaf routes an external .md or .svg file through the live
// 4-stage Vaultr pipeline into the active vault and opens the resulting Leaf.
func (a *App) ingestAndOpenLeaf(srcPath string, alsoProjectOnCanvas bool) {
	ext := strings.ToLower(filepath.Ext(srcPath))
	vaultRoot := a.activeVaultRoot()
	opts := vaultr.IngestOptions{}
	if ext == ".md" {
		opts.Category = "notes"
	} else if ext == ".svg" {
		opts.Category = "art"
	}
	a.async(func() func() {
		p := &vaultr.Pipeline{VaultRoot: vaultRoot}
		leaf, idx, err := p.IngestFile(srcPath, opts)
		return func() {
			if err != nil {
				a.notifyRaw("Import failed: " + err.Error())
				return
			}
			a.vaultUI.idx = idx
			a.vaultUI.loadedRoot = vaultRoot
			if alsoProjectOnCanvas && !a.home {
				switch ext {
				case ".md":
					if raw, err := os.ReadFile(leaf.PrimaryPath); err == nil {
						if err := a.cv.InsertMarkdown(string(raw), leaf.PrimaryPath); err == nil {
							a.notifyRaw("Imported & projected " + leaf.DisplayTitle())
							return
						}
					}
				case ".svg":
					if raw, err := os.ReadFile(leaf.PrimaryPath); err == nil {
						if msg, err := a.cv.InsertSVG(raw, leaf.PrimaryPath); err == nil {
							a.vaultUI.svgSourcePath = leaf.PrimaryPath
							a.notifyRaw(msg + " (source preserved)")
							return
						}
					}
				}
			}
			a.openLeaf(leaf)
			a.notifyRaw("Imported Leaf " + leaf.BaseName)
		}
	})
}

// vaultSidebarSection renders the Vault Switcher inside Home's sidebar.
func (a *App) vaultSidebarSection(rail bool) []sidePart {
	v := &a.vaultUI
	a.ensureVaultLoaded()
	if rail {
		return []sidePart{
			{w: func(gtx C) D {
				return a.sideRow(gtx, &v.addVaultBtn, gAdd, "Add Vault Folder…", true, sideLook{})
			}},
		}
	}
	parts := []sidePart{
		{w: func(gtx C) D { return a.sideHeading(gtx, "Vaults") }},
	}
	active := filepath.Clean(a.activeVaultRoot())
	for _, dir := range a.vaultListDirs() {
		dir := dir
		name := filepath.Base(dir)
		if name == "." || name == "" {
			name = dir
		}
		look := sideLook{rawLabel: true, on: filepath.Clean(dir) == active, tip: dir}
		parts = append(parts, sidePart{w: func(gtx C) D {
			return a.sideRow(gtx, btnFor(&v.vaultBtns, dir), gFolder, name, false, look)
		}})
	}
	parts = append(parts,
		sidePart{w: func(gtx C) D {
			return a.sideRow(gtx, &v.addVaultBtn, gAdd, "Add Vault Folder…", false, sideLook{})
		}},
		sidePart{w: func(gtx C) D {
			return layout.Inset{Left: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
				return a.rawChip(gtx, &v.pathToggleBtn, "Enter path…", v.addVaultOpen)
			})
		}},
	)
	if v.addVaultOpen {
		parts = append(parts, sidePart{w: func(gtx C) D {
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.wideFieldLive(gtx, &v.addVaultEd, "/path/to/vault")
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
							return layout.Flex{}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &v.addVaultOK, "Add", true) }),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &v.addVaultCancel, "Cancel", false) }),
							)
						})
					}),
				)
			})
		}})
	}
	return parts
}

// vaultBookcaseMain renders Bookcase manila tabs -> Tag Sub-tabs -> Journal/Leaf grid.
func (a *App) vaultBookcaseMain(gtx C, query string, rail bool) D {
	v := &a.vaultUI
	a.ensureVaultLoaded()
	idx := v.idx
	if idx == nil || idx.Taxonomy == nil {
		return a.rawText(gtx, "No vault loaded", cMuted, 13)
	}
	tax := idx.Taxonomy
	uncat := tax.Defaults.UncategorizedTab
	if uncat == "" {
		uncat = "inbox"
	}

	// Build top-level Bookcase manila folder tabs from _taxonomy.yaml.
	type tabDef struct {
		id, label string
		col       color.NRGBA
		count     int
	}
	tabs := []tabDef{{id: "all", label: "All", col: cAccent, count: len(idx.Leaves)}}
	for _, cat := range tax.Categories {
		col := parseHexColor(cat.Color, cAccent)
		tabs = append(tabs, tabDef{
			id:    cat.ID,
			label: cat.Label,
			col:   col,
			count: len(idx.ByCategory[cat.ID]),
		})
	}
	tabs = append(tabs, tabDef{
		id:    uncat,
		label: strings.ToUpper(uncat[:1]) + uncat[1:],
		col:   color.NRGBA{0x88, 0x8b, 0x99, 0xff},
		count: len(idx.ByCategory[uncat]),
	})

	filtered := idx.Filter(v.activeCat, v.activeSubtab, query)
	groups, ungrouped := idx.GroupByJournal(filtered)
	var journalLeaves []*vaultr.Leaf
	if v.activeJournal != "" {
		for _, g := range groups {
			if g.Name == v.activeJournal {
				journalLeaves = g.Leaves
				break
			}
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Vault header + Choose Vault button + Leaves/Journals switch
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.rawText(gtx, "Vault: "+tax.Vault, cMuted, 12)
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						return a.rawChip(gtx, &v.chooseVaultBtn, "Choose Vault…", false)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						return segmented(gtx, a, []segment{
							{&v.modeLeavesBtn, "Leaves", !v.groupJournals},
							{&v.modeJournalsBtn, "Journals", v.groupJournals},
						})
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						return a.rawChip(gtx, &v.refreshBtn, "Refresh", false)
					}),
				)
			})
		}),
		// Bookcase manila folder tabs
		layout.Rigid(func(gtx C) D {
			v.tabScroll.Axis = layout.Horizontal
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
				return v.tabScroll.Layout(gtx, len(tabs), func(gtx C, i int) D {
					td := tabs[i]
					active := strings.EqualFold(v.activeCat, td.id)
					btn := btnFor(&v.catBtns, td.id)
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
						return btn.Layout(gtx, func(gtx C) D {
							bg := cardBG
							fg := cMuted
							if active {
								bg = withAlpha(td.col, 0x33)
								fg = cText
							}
							d := layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
								return a.rawText(gtx, fmt.Sprintf("%s (%d)", td.label, td.count), fg, 12.5)
							})
							r := image.Rectangle{Max: d.Size}
							// Flat manila tab block with top accent bar.
							paint.FillShape(gtx.Ops, bg, clip.Rect(r).Op())
							paint.FillShape(gtx.Ops, td.col, clip.Rect{Max: image.Pt(r.Max.X, gtx.Dp(3))}.Op())
							paint.FillShape(gtx.Ops, cardLine, clip.Stroke{Path: clip.Rect(r).Path(), Width: 1}.Op())
							// Redraw text over fill.
							layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
								return a.rawText(gtx, fmt.Sprintf("%s (%d)", td.label, td.count), fg, 12.5)
							})
							return d
						})
					})
				})
			})
		}),
		// Nested Tag Sub-tabs inside active Category
		layout.Rigid(func(gtx C) D {
			cat := tax.FindCategory(v.activeCat)
			if cat == nil || len(cat.Subtabs) == 0 {
				return D{}
			}
			v.subtabScroll.Axis = layout.Horizontal
			subtabs := append([]anymd.Subtab{{ID: "all", Label: "All"}}, cat.Subtabs...)
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
				return v.subtabScroll.Layout(gtx, len(subtabs), func(gtx C, i int) D {
					st := subtabs[i]
					on := strings.EqualFold(v.activeSubtab, st.ID)
					return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
						return a.rawChip(gtx, btnFor(&v.subtabBtns, st.ID), st.Label, on)
					})
				})
			})
		}),
		// Active journal breadcrumb
		layout.Rigid(func(gtx C) D {
			if v.activeJournal == "" {
				return D{}
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &v.journalBackBtn, "← Journals", false) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D { return a.rawText(gtx, "Journal: "+v.activeJournal, cText, 14) }),
				)
			})
		}),
		// Grid content: Journals or Leaves
		layout.Rigid(func(gtx C) D {
			if v.groupJournals && v.activeJournal == "" {
				if len(groups) == 0 && len(ungrouped) == 0 {
					return a.homeEmpty(gtx, query)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if len(groups) == 0 {
							return D{}
						}
						return a.journalCardsGrid(gtx, groups, rail)
					}),
					layout.Rigid(func(gtx C) D {
						if len(ungrouped) == 0 {
							return D{}
						}
						return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
										return a.rawText(gtx, "UNGROUPED LEAVES", cMuted, 11)
									})
								}),
								layout.Rigid(func(gtx C) D { return a.leafCardsGrid(gtx, ungrouped, rail) }),
							)
						})
					}),
				)
			}
			show := filtered
			if v.activeJournal != "" {
				show = journalLeaves
			}
			if len(show) == 0 {
				return a.homeEmpty(gtx, query)
			}
			return a.leafCardsGrid(gtx, show, rail)
		}),
	)
}

func (a *App) journalCardsGrid(gtx C, groups []vaultr.JournalGroup, rail bool) D {
	v := &a.vaultUI
	cols := 3
	if rail || gtx.Constraints.Max.X < gtx.Dp(540) {
		cols = 2
	}
	gap := gtx.Dp(10)
	cw := max(120, (gtx.Constraints.Max.X-(cols-1)*gap)/cols)
	var rows []layout.FlexChild
	for i := 0; i < len(groups); i += cols {
		end := min(len(groups), i+cols)
		row := groups[i:end]
		rows = append(rows, layout.Rigid(func(gtx C) D {
			var ch []layout.FlexChild
			for j, g := range row {
				g := g
				if j > 0 {
					ch = append(ch, layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D {
					btn := btnFor(&v.journalBtns, g.Name)
					return btn.Layout(gtx, func(gtx C) D {
						cg := gtx
						cg.Constraints = layout.Exact(image.Pt(cw, gtx.Dp(82)))
						r := image.Rectangle{Max: cg.Constraints.Max}
						paint.FillShape(cg.Ops, cardBG, clip.Rect(r).Op())
						paint.FillShape(cg.Ops, cAccent, clip.Rect{Max: image.Pt(gtx.Dp(4), r.Max.Y)}.Op())
						paint.FillShape(cg.Ops, cardLine, clip.Stroke{Path: clip.Rect(r).Path(), Width: 1}.Op())
						layout.Inset{Top: 10, Bottom: 10, Left: 14, Right: 12}.Layout(cg, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									l := material.Body1(a.th, g.Name)
									l.Font.Weight = font.SemiBold
									l.Color = cText
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Height: 4}.Layout),
								layout.Rigid(func(gtx C) D {
									return a.rawText(gtx, fmt.Sprintf("Journal · %d %s", len(g.Leaves), plural(len(g.Leaves), "leaf")), cMuted, 12)
								}),
							)
						})
						return D{Size: r.Max}
					})
				}))
			}
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx, ch...)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (a *App) leafCardsGrid(gtx C, leaves []*vaultr.Leaf, rail bool) D {
	v := &a.vaultUI
	cols := 3
	if rail || gtx.Constraints.Max.X < gtx.Dp(540) {
		cols = 2
	}
	gap := gtx.Dp(10)
	cw := max(140, (gtx.Constraints.Max.X-(cols-1)*gap)/cols)
	var rows []layout.FlexChild
	for i := 0; i < len(leaves); i += cols {
		end := min(len(leaves), i+cols)
		row := leaves[i:end]
		rows = append(rows, layout.Rigid(func(gtx C) D {
			var ch []layout.FlexChild
			for j, l := range row {
				l := l
				if j > 0 {
					ch = append(ch, layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D {
					return a.leafCard(gtx, l, cw, btnFor(&v.leafOpenBtns, l.BaseName), btnFor(&v.leafMoveBtns, l.BaseName))
				}))
			}
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx, ch...)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (a *App) leafCard(gtx C, l *vaultr.Leaf, w int, openBtn, moveBtn *widget.Clickable) D {
	badge := strings.ToUpper(strings.TrimPrefix(l.Ext, "."))
	if l.IsPair() {
		badge = "MD+SVG"
	}
	var tagsStr string
	if l.Sidecar != nil && len(l.Sidecar.Tags) > 0 {
		tagsStr = "#" + strings.Join(l.Sidecar.Tags[:min(3, len(l.Sidecar.Tags))], " #")
	}
	h := gtx.Dp(104)
	r := image.Rectangle{Max: image.Pt(w, h)}
	paint.FillShape(gtx.Ops, cardBG, clip.Rect(r).Op())
	paint.FillShape(gtx.Ops, cardLine, clip.Stroke{Path: clip.Rect(r).Path(), Width: 1}.Op())
	if openBtn.Hovered() {
		paint.FillShape(gtx.Ops, cAccent, clip.Stroke{Path: clip.Rect(r).Path(), Width: 1.5}.Op())
	}
	cg := gtx
	cg.Constraints = layout.Exact(r.Max)
	layout.Inset{Top: 10, Bottom: 8, Left: 12, Right: 10}.Layout(cg, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return openBtn.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							lbl := material.Body2(a.th, l.DisplayTitle())
							lbl.Font.Weight = font.SemiBold
							lbl.Color = cText
							lbl.MaxLines = 2
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: 3}.Layout),
						layout.Rigid(func(gtx C) D {
							meta := badge + " · " + l.CategoryID
							if tagsStr != "" {
								meta += " · " + tagsStr
							}
							return a.rawText(gtx, meta, cMuted, 11)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.rawText(gtx, l.ModTime.Format("Jan 2 15:04"), cMuted, 10.5)
					}),
					layout.Flexed(1, func(gtx C) D { return D{} }),
					layout.Rigid(func(gtx C) D {
						return a.rawChip(gtx, moveBtn, "Move", false)
					}),
				)
			}),
		)
	})
	return D{Size: r.Max}
}

func parseHexColor(hexStr string, fallback color.NRGBA) color.NRGBA {
	s := strings.TrimPrefix(strings.TrimSpace(hexStr), "#")
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

// Unused helper check placeholder keeps time import referenced if needed.
var _ = time.RFC3339
var _ = document.White
