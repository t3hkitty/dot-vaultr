package ui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	gioinput "gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"dot/internal/anymd"
	"dot/internal/canvas"
	"dot/internal/document"
	"dot/internal/export"
	"dot/internal/input"
	"dot/internal/vaultr"
)

func TestClassifyExternalFilesAcceptsMDAndSVG(t *testing.T) {
	src := t.TempDir()
	md := filepath.Join(src, "note.md")
	svg := filepath.Join(src, "drawing.svg")
	txt := filepath.Join(src, "skip.txt")
	writeTestFile(t, md, "# Note\n")
	writeTestFile(t, svg, `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	writeTestFile(t, txt, "nope")

	set := classifyExternalFiles([]string{md, svg, txt})
	if len(set.mds) != 1 || set.mds[0] != md {
		t.Errorf("mds = %v, want [%s]", set.mds, md)
	}
	if len(set.svgs) != 1 || set.svgs[0] != svg {
		t.Errorf("svgs = %v, want [%s]", set.svgs, svg)
	}
	if len(set.skipped) != 1 || set.skipped[0] != txt {
		t.Errorf("skipped = %v, want [%s]", set.skipped, txt)
	}
}

func TestMDAndSVGLeafPairingAndMoveToVault(t *testing.T) {
	vaultA := t.TempDir()
	vaultB := t.TempDir()
	drop := t.TempDir()

	if err := anymd.WriteTaxonomy(vaultA, anymd.DefaultTaxonomy("vault-a")); err != nil {
		t.Fatal(err)
	}
	if err := anymd.WriteTaxonomy(vaultB, anymd.DefaultTaxonomy("vault-b")); err != nil {
		t.Fatal(err)
	}

	rawMD := "---\ncustom: true\n---\n# Title\n| A | B |\n| - | - |\n| 1 | 2 |\n"
	mdSrc := filepath.Join(drop, "Pair Test.md")
	svgSrc := filepath.Join(drop, "Pair Test.svg")
	writeTestFile(t, mdSrc, rawMD)
	writeTestFile(t, svgSrc, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect x="10" y="10" width="80" height="80" fill="#6b4c9a"/></svg>`)

	p := &vaultr.Pipeline{
		VaultRoot: vaultA,
		Now:       func() time.Time { return time.Date(2026, 12, 28, 23, 4, 0, 0, time.UTC) },
	}
	mdLeaf, _, err := p.IngestFile(mdSrc, vaultr.IngestOptions{Category: "notes"})
	if err != nil {
		t.Fatalf("ingest md: %v", err)
	}
	paired, idxA, err := p.IngestFile(svgSrc, vaultr.IngestOptions{Category: "notes", PairBaseName: mdLeaf.BaseName})
	if err != nil {
		t.Fatalf("ingest svg pair: %v", err)
	}
	if !paired.IsPair() || len(idxA.Leaves) != 1 {
		t.Fatalf("expected 1 paired .md+.svg leaf, got pair=%v len=%d", paired.IsPair(), len(idxA.Leaves))
	}
	// Raw Markdown must remain completely untouched on disk (frontmatter + table preserved).
	gotMD, err := os.ReadFile(paired.PairedMDPath)
	if err != nil || string(gotMD) != rawMD {
		t.Fatalf("raw .md altered: %q (err=%v)", string(gotMD), err)
	}

	// Move to Vault B with zero lingering duplicates in Vault A.
	moved, idxB, err := vaultr.MoveLeavesToVault([]string{paired.PairedMDPath, paired.PairedSVGPath}, paired.SidecarPath, vaultB, vaultr.IngestOptions{})
	if err != nil {
		t.Fatalf("MoveLeavesToVault: %v", err)
	}
	if !moved.IsPair() || len(idxB.Leaves) != 1 {
		t.Fatalf("expected 1 paired leaf in target vault, got %+v", idxB.Leaves)
	}
	idxAAfter, err := vaultr.ScanVault(vaultA)
	if err != nil {
		t.Fatal(err)
	}
	if len(idxAAfter.Leaves) != 0 {
		t.Fatalf("expected 0 lingering leaves in vaultA after Move to Vault, got %d", len(idxAAfter.Leaves))
	}
}

func TestImportExcalidrawLibToVaultSplitsFiles(t *testing.T) {
	vault := t.TempDir()
	lib := `{
	  "type": "excalidrawlib",
	  "version": 2,
	  "libraryItems": [
	    {"id": "a", "name": "Card One", "elements": [{"type":"rectangle","x":0,"y":0,"width":80,"height":40,"strokeColor":"#000","backgroundColor":"#eee"}]},
	    {"id": "b", "name": "Badge Two", "elements": [{"type":"ellipse","x":0,"y":0,"width":50,"height":50,"strokeColor":"#111","backgroundColor":"#cfc"}]}
	  ]
	}`
	written, err := ImportExcalidrawLibToVault([]byte(lib), vault)
	if err != nil {
		t.Fatalf("ImportExcalidrawLibToVault: %v", err)
	}
	if len(written) != 2 {
		t.Fatalf("expected 2 individual stencil files, got %d: %v", len(written), written)
	}
	idx, err := vaultr.ScanVault(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Stencils) != 2 {
		t.Fatalf("expected 2 vault stencils indexed, got %d", len(idx.Stencils))
	}
}

func TestCanvasTogglePunchOutAndSVGExport(t *testing.T) {
	th := material.NewTheme()
	doc := document.New()
	hist := &document.History{Limit: 100}
	cv := canvas.New(doc, hist, input.NewProvider(), th)
	page := doc.Pages[0]
	outer := &document.Stroke{
		Shape:  "Rectangle",
		Color:  color.NRGBA{0x1f, 0x1b, 0x24, 0xff},
		Fill:   color.NRGBA{0x6b, 0x4c, 0x9a, 0xff},
		Width:  3,
		Points: []f32.Point{f32.Pt(10, 10), f32.Pt(110, 10), f32.Pt(110, 110), f32.Pt(10, 110), f32.Pt(10, 10)},
	}
	inner := &document.Stroke{
		Shape:  "Ellipse",
		Color:  color.NRGBA{0x1f, 0x1b, 0x24, 0xff},
		Fill:   color.NRGBA{0xff, 0xff, 0xff, 0xff},
		Width:  3,
		Points: []f32.Point{f32.Pt(35, 35), f32.Pt(85, 35), f32.Pt(85, 85), f32.Pt(35, 85), f32.Pt(35, 35)},
	}
	page.TopLayer().Items = []document.Item{outer, inner}
	cv.SelectAll()
	if !cv.CanPunchOut() {
		t.Fatalf("expected CanPunchOut=true with 2 selected shapes")
	}
	if _, err := cv.TogglePunchOut(); err != nil {
		t.Fatalf("TogglePunchOut create failed: %v", err)
	}
	if !cv.SelectionHasPunch() {
		t.Fatalf("expected active punch after creating 3-layer object")
	}
	items := cv.SelectedItems()
	svgBytes, err := export.ItemsSVG(items)
	if err != nil {
		t.Fatalf("ItemsSVG failed: %v", err)
	}
	if !strings.Contains(string(svgBytes), "<mask id=\"mask-") || !strings.Contains(string(svgBytes), `data-layer="bottom" mask=`) {
		t.Fatalf("expected valid SVG mask in export:\n%s", string(svgBytes))
	}
	// Non-destructive toggle off and back on.
	if _, err := cv.TogglePunchOut(); err != nil {
		t.Fatalf("TogglePunchOut off failed: %v", err)
	}
	if cv.SelectionHasPunch() {
		t.Fatalf("expected punch disabled after toggle off")
	}
	if _, err := cv.TogglePunchOut(); err != nil {
		t.Fatalf("TogglePunchOut on failed: %v", err)
	}
	if !cv.SelectionHasPunch() {
		t.Fatalf("expected punch restored after toggle back on")
	}
}

func TestVaultHomeBrowserLayout(t *testing.T) {
	vault := t.TempDir()
	drop := t.TempDir()
	if err := anymd.WriteTaxonomy(vault, anymd.DefaultTaxonomy("demo-vault")); err != nil {
		t.Fatal(err)
	}
	mdFile := filepath.Join(drop, "World Bible.md")
	svgFile := filepath.Join(drop, "Glyph.svg")
	writeTestFile(t, mdFile, "# World\nSome **bold** note\n")
	writeTestFile(t, svgFile, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><circle cx="50" cy="50" r="40" fill="#6b4c9a"/></svg>`)
	p := &vaultr.Pipeline{
		VaultRoot: vault,
		Now:       func() time.Time { return time.Date(2026, 12, 28, 23, 4, 0, 0, time.UTC) },
	}
	if _, _, err := p.IngestFile(mdFile, vaultr.IngestOptions{Category: "notes", Journal: "arts-training", Tags: []string{"world-bible", "anymd"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.IngestFile(svgFile, vaultr.IngestOptions{Category: "art", Journal: "arts-training", Tags: []string{"glyph"}}); err != nil {
		t.Fatal(err)
	}

	th := material.NewTheme()
	th.Shaper = canvas.Shaper()
	doc := document.New()
	hist := &document.History{}
	in := input.NewProvider()
	a := &App{
		th: th, doc: doc, hist: hist, in: in, cv: canvas.New(doc, hist, in, th),
		home:        true,
		penPicker:   newColorPicker(),
		paperPicker: newColorPicker(),
		fillPicker:  newColorPicker(),
	}
	a.cfg.SaveDir = vault
	a.cfg.ActiveVault = vault
	a.cfg.AddVault(vault)
	a.vaultUI.enabled = true
	if !a.useVaultHome() {
		t.Fatal("expected useVaultHome() == true")
	}
	a.refreshVault()
	if a.vaultUI.idx == nil || len(a.vaultUI.idx.Leaves) != 2 {
		t.Fatalf("expected 2 leaves in vault, got %+v", a.vaultUI.idx)
	}
	// Multi-home subtab check: notes leaf matches both "writing" and "dev".
	notesWriting := a.vaultUI.idx.Filter("notes", "writing", "")
	notesDev := a.vaultUI.idx.Filter("notes", "dev", "")
	if len(notesWriting) != 1 || len(notesDev) != 1 {
		t.Fatalf("expected multi-home match for notes leaf, got writing=%d dev=%d", len(notesWriting), len(notesDev))
	}
	// Journal grouping check.
	groups, ungrouped := a.vaultUI.idx.GroupByJournal(a.vaultUI.idx.Leaves)
	if len(groups) != 1 || groups[0].Name != "arts-training" || len(groups[0].Leaves) != 2 || len(ungrouped) != 0 {
		t.Fatalf("unexpected journal grouping: groups=%+v ungrouped=%d", groups, len(ungrouped))
	}
	// Exercise full layout frame at 1280x860.
	var ops op.Ops
	var r gioinput.Router
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Now:         time.Now(),
		Constraints: layout.Exact(image.Pt(1280, 860)),
		Source:      r.Source(),
	}
	a.homeClicks(gtx)
	d := a.homeView(gtx)
	if d.Size != image.Pt(1280, 860) {
		t.Fatalf("unexpected homeView size: %v", d.Size)
	}
}
