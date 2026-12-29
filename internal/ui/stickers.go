package ui

import (
	"encoding/base64"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"dot/internal/anymd"
	"dot/internal/canvas"
	"dot/internal/document"
	"dot/internal/export"
	"dot/internal/object3l"
	"dot/internal/settings"
	"dot/internal/vaultr"
)

// The sticker library: anything you've drawn, saved once and dropped into
// any page later. Each sticker is a small one-page notebook file in the
// settings folder, so it keeps everything (ink, shapes, text, pictures).
// Vault Stencils are backed by individual .yaml / .svg Leaves in the active vault.

type sticker struct {
	path           string
	name           string
	pack           string
	section        string
	search         string
	items          []document.Item
	bounds         document.Rect
	stencilObj     *object3l.Object
	stencilSVGPath string
	stencilSidecar string
	use            widget.Clickable
	del            widget.Clickable
	dl             widget.Clickable
}

type stickerState struct {
	on               bool
	loaded           bool
	vaultLoaded      bool
	list             []*sticker
	vaultStencils    []*sticker
	uml              []*sticker
	sys              []*sticker
	scroll           widget.List
	close            widget.Clickable
	getPacks         widget.Clickable // download packs from the internet (desktop only)
	importExcalidraw widget.Clickable // split .excalidrawlib into individual vault stencil files
	search           widget.Editor
	searchClear      widget.Clickable
	tab              int // 0=All, 1=Stencils, 2=Stickers, 3=UML, 4=System Design
	tabs             [5]widget.Clickable
}

func (a *App) loadStickers() {
	s := &a.stickerUI
	s.loaded, s.list = true, nil
	if len(s.uml) == 0 {
		s.uml = umlComponents()
	}
	if len(s.sys) == 0 {
		s.sys = sysDesignComponents()
	}
	dir, err := settings.StickerDir()
	if err != nil {
		return
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.xopp"))
	sort.Sort(sort.Reverse(sort.StringSlice(files))) // names are times: newest first
	for _, f := range files {
		d, err := document.OpenFile(f)
		if err != nil || len(d.Pages) == 0 {
			continue
		}
		p := d.Pages[0]
		b, ok := p.ContentBounds()
		if !ok {
			continue
		}
		var items []document.Item
		var meta []string
		var name, pack string
		for _, l := range p.Layers {
			for _, it := range l.Items {
				items = append(items, it)
				if el, ok := it.(*document.RawElement); ok {
					if n := el.Attr("inkName"); n != "" {
						if name == "" {
							name = n
						}
						meta = append(meta, n)
					}
					if pk := el.Attr("inkPack"); pk != "" {
						if pack == "" {
							pack = pk
						}
						meta = append(meta, pk)
					}
					if tg := el.Attr("inkTags"); tg != "" {
						meta = append(meta, tg)
					}
					if el.Name == "text" && strings.TrimSpace(el.Inner) != "" {
						meta = append(meta, strings.TrimSpace(el.Inner))
					}
				}
			}
		}
		meta = append(meta, strings.TrimSuffix(filepath.Base(f), ".xopp"))
		s.list = append(s.list, &sticker{
			path:    f,
			name:    name,
			pack:    pack,
			section: "Stickers",
			search:  strings.Join(meta, " "),
			items:   items,
			bounds:  b,
		})
	}
}

// saveSticker adds the selection to the library.
func (a *App) saveSticker() {
	items := a.cv.SelectedItems()
	if len(items) == 0 {
		a.notify("Select something to save as a sticker")
		return
	}
	dir, err := settings.StickerDir()
	if err == nil {
		err = os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		a.notifyRaw("Couldn't save the sticker: " + err.Error())
		return
	}
	b, _ := (&document.Page{Layers: []*document.Layer{{Items: items}}}).ContentBounds()
	p := document.NewPage(b.Max.X+4, b.Max.Y+4, document.StylePlain, document.White)
	p.TopLayer().Items = items
	path := filepath.Join(dir, fmt.Sprintf("%d.xopp", time.Now().UnixNano()))
	f, err := os.Create(path)
	if err == nil {
		err = document.Save(f, &document.Document{Pages: []*document.Page{p}})
		f.Close()
	}
	if err != nil {
		a.notifyRaw("Couldn't save the sticker: " + err.Error())
		return
	}
	a.stickerUI.loaded = false // reload with the new one
	a.notify("Saved to stickers")
}

// downloadSticker saves the sticker as a PNG picture file.
func (a *App) downloadSticker(st *sticker) {
	data, err := export.ItemsPNG(st.items, 4)
	if err != nil {
		a.notifyRaw("Couldn't export the sticker: " + err.Error())
		return
	}
	name := "sticker"
	if st.name != "" {
		name = strings.ToLower(strings.ReplaceAll(st.name, " ", "-"))
	} else if n, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(st.path), ".xopp"), 10, 64); err == nil {
		name = "sticker " + time.Unix(0, n).Format("2006-01-02 15.04")
	}
	a.exportBytes(name+".png", data, "Sticker downloaded as PNG")
}

// loadVaultStencils populates s.vaultStencils from the active vault's VaultIndex.Stencils.
// Each stencil lives as an individual .yaml or .svg file in the flat pool (no monolithic blob).
func (a *App) loadVaultStencils() {
	s := &a.stickerUI
	s.vaultLoaded = true
	s.vaultStencils = nil
	a.ensureVaultLoaded()
	if a.vaultUI.idx == nil {
		return
	}
	for _, leaf := range a.vaultUI.idx.Stencils {
		if leaf == nil {
			continue
		}
		meta := append([]string{leaf.DisplayTitle(), leaf.BaseName, "stencil"}, leaf.EffectiveTags...)
		ext := strings.ToLower(leaf.Ext)
		switch ext {
		case ".yaml":
			obj, err := object3l.LoadYAML(leaf.PrimaryPath)
			if err != nil {
				continue
			}
			b := obj.NormalizeBounds()
			rect := document.Rect{Min: f32.Pt(0, 0), Max: f32.Pt(float32(b.W), float32(b.H))}
			el, err := object3l.NewElement(obj, rect)
			if err != nil {
				continue
			}
			s.vaultStencils = append(s.vaultStencils, &sticker{
				path:       leaf.PrimaryPath,
				name:       leaf.DisplayTitle(),
				section:    "Vault Stencils",
				search:     strings.Join(meta, " "),
				items:      []document.Item{el},
				bounds:     rect,
				stencilObj: obj,
			})
		case ".svg":
			raw, err := os.ReadFile(leaf.PrimaryPath)
			if err != nil {
				continue
			}
			var preview []document.Item
			var rect document.Rect
			if parsed, err := object3l.ParseSVG(raw); err == nil {
				vb := parsed.ViewBox
				rect = document.Rect{Min: f32.Pt(0, 0), Max: f32.Pt(float32(max(40, vb.W)), float32(max(40, vb.H)))}
				for _, sh := range parsed.Shapes {
					preview = append(preview, object3l.ShapeToDocumentItems(sh, f32.Pt(0, 0), 1)...)
				}
				for _, obj := range parsed.Objects {
					if el, err := object3l.NewElement(obj, rect); err == nil {
						preview = append(preview, el)
					}
				}
			}
			if len(preview) == 0 {
				if pngBytes, err := object3l.RasterizeSVGFallback(raw, 256); err == nil {
					rect = document.Rect{Min: f32.Pt(0, 0), Max: f32.Pt(100, 100)}
					el := &document.RawElement{Name: "image", Inner: base64.StdEncoding.EncodeToString(pngBytes)}
					el.SetAttr("left", "0")
					el.SetAttr("top", "0")
					el.SetAttr("right", "100")
					el.SetAttr("bottom", "100")
					preview = []document.Item{el}
				}
			}
			s.vaultStencils = append(s.vaultStencils, &sticker{
				path:           leaf.PrimaryPath,
				name:           leaf.DisplayTitle(),
				section:        "Vault Stencils",
				search:         strings.Join(meta, " "),
				items:          preview,
				bounds:         rect,
				stencilSVGPath: leaf.PrimaryPath,
				stencilSidecar: leaf.SidecarPath,
			})
		}
	}
}

// ImportExcalidrawLibToVault splits an .excalidrawlib JSON document into individual
// YYYYMMDD-HHMM_<slug>.yaml stencil files inside vaultRoot (zero monolithic blob).
func ImportExcalidrawLibToVault(data []byte, vaultRoot string) ([]string, error) {
	objs, err := object3l.ParseExcalidrawLib(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(vaultRoot, 0o755); err != nil {
		return nil, err
	}
	now := time.Now().In(vaultr.PacificLocation())
	var written []string
	for _, obj := range objs {
		name := vaultr.NormalizeFilename(obj.Name+".yaml", now)
		stem := strings.TrimSuffix(name, ".yaml")
		dst := filepath.Join(vaultRoot, stem+".yaml")
		for i := 2; i < 1000; i++ {
			if _, err := os.Stat(dst); os.IsNotExist(err) {
				break
			}
			stem = fmt.Sprintf("%s-%d", strings.TrimSuffix(name, ".yaml"), i)
			dst = filepath.Join(vaultRoot, stem+".yaml")
		}
		obj.ID = stem
		obj.Kind = "stencil"
		hasStencil := false
		for _, tg := range obj.Tags {
			if strings.EqualFold(tg, "stencil") {
				hasStencil = true
				break
			}
		}
		if !hasStencil {
			obj.Tags = append(obj.Tags, "stencil")
		}
		if err := object3l.WriteYAML(dst, obj); err != nil {
			return written, err
		}
		// Ensure AnyMD metadata keys (category: art, title, created, updated, kind: stencil) survive cleanly.
		if raw, err := os.ReadFile(dst); err == nil {
			if sc, err := anymd.ParseSidecar(raw); err == nil {
				sc.ID = stem
				sc.Title = obj.Name
				sc.Category = "art"
				sc.Kind = "stencil"
				sc.Tags = obj.Tags
				sc.Status = "active"
				ts := now.Format(time.RFC3339)
				if sc.Created == "" {
					sc.Created = ts
				}
				sc.Updated = ts
				_ = anymd.WriteSidecar(dst, sc)
			}
		}
		written = append(written, dst)
	}
	return written, nil
}

func (a *App) importExcalidrawLib() {
	vaultRoot := a.activeVaultRoot()
	a.async(func() func() {
		rc, err := a.chooseFile("excalidrawlib", "json")
		if err != nil {
			return a.pickFailed(err)
		}
		defer rc.Close()
		var buf strings.Builder
		tmp := make([]byte, 32*1024)
		for {
			n, rerr := rc.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
			}
			if rerr != nil {
				break
			}
		}
		written, err := ImportExcalidrawLibToVault([]byte(buf.String()), vaultRoot)
		return func() {
			if err != nil {
				a.notifyRaw("Excalidraw import failed: " + err.Error())
				return
			}
			a.refreshVault()
			a.stickerUI.vaultLoaded = false
			a.stickerUI.on = true
			a.stickerUI.tab = 1
			a.notifyRaw(fmt.Sprintf("Imported %d stencils into %s", len(written), filepath.Base(vaultRoot)))
		}
	})
}

func (a *App) stickerClicks(gtx C) {
	s := &a.stickerUI
	if s.close.Clicked(gtx) {
		s.on = false
	}
	if !touchUI && s.getPacks.Clicked(gtx) {
		a.openPackDialog()
	}
	if s.importExcalidraw.Clicked(gtx) {
		a.importExcalidrawLib()
	}
	if s.searchClear.Clicked(gtx) {
		s.search.SetText("")
	}
	for i := range s.tabs {
		if s.tabs[i].Clicked(gtx) {
			s.tab = i
		}
	}
	for _, st := range s.vaultStencils {
		if st.use.Clicked(gtx) {
			if st.stencilObj != nil {
				if err := a.cv.InsertObject3L(st.stencilObj); err != nil {
					a.notifyRaw("Couldn't insert stencil: " + err.Error())
				}
			} else if st.stencilSVGPath != "" {
				if raw, err := os.ReadFile(st.stencilSVGPath); err == nil {
					if msg, err := a.cv.InsertSVG(raw, st.stencilSVGPath); err == nil {
						a.notifyRaw(msg)
					} else {
						a.notifyRaw("Couldn't insert SVG stencil: " + err.Error())
					}
				}
			}
		}
		if st.path != "" && st.del.Clicked(gtx) {
			_ = os.Remove(st.path)
			if st.stencilSidecar != "" && st.stencilSidecar != st.path {
				_ = os.Remove(st.stencilSidecar)
			}
			a.refreshVault()
			s.vaultLoaded = false
		}
		if st.dl.Clicked(gtx) {
			a.downloadSticker(st)
		}
	}
	for _, group := range [3][]*sticker{s.list, s.uml, s.sys} {
		for _, st := range group {
			if st.use.Clicked(gtx) {
				a.cv.InsertItems(st.items)
			}
			if st.path != "" && st.del.Clicked(gtx) {
				os.Remove(st.path)
				s.loaded = false
			}
			if st.dl.Clicked(gtx) {
				a.downloadSticker(st)
			}
		}
	}
}

func filterStickers(list []*sticker, q string) []*sticker {
	tokens := strings.Fields(strings.ToLower(q))
	if len(tokens) == 0 {
		return list
	}
	var out []*sticker
	for _, st := range list {
		hay := strings.ToLower(st.search)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, st)
		}
	}
	return out
}

type stickerRow struct {
	kind  int // 0=head, 1=search, 2=tabs, 3=hint, 4=section, 5=grid, 6=empty
	title string
	items []*sticker
}

func (a *App) stickerPanel(gtx C) D {
	s := &a.stickerUI
	if !s.loaded {
		a.loadStickers()
	}
	if !s.vaultLoaded {
		a.loadVaultStencils()
	}
	s.scroll.Axis = layout.Vertical
	s.search.SingleLine = true
	gtx = floating(gtx, 320)
	head := func(gtx C) D {
		ch := []layout.FlexChild{
			layout.Flexed(1, func(gtx C) D {
				l := material.H6(a.th, trText("Stencils & Stickers"))
				l.Color = cText
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				return a.rawChip(gtx, &s.importExcalidraw, ".excalidrawlib", false)
			}),
		}
		if !touchUI { // sticker packs come from the internet: desktop only
			ch = append(ch, layout.Rigid(func(gtx C) D { return a.iconBtn(gtx, &s.getPacks, gDownload, false, "Get sticker packs") }))
		}
		ch = append(ch, layout.Rigid(func(gtx C) D { return a.iconBtn(gtx, &s.close, gClose, false, "Close") }))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
	}
	hint := "Click any stencil or sticker to insert it. Stencils load from individual .yaml / .svg files in your active vault."
	const cols = 3
	q := strings.TrimSpace(s.search.Text())

	rows := []stickerRow{{kind: 0}, {kind: 1}, {kind: 2}}
	if q == "" {
		rows = append(rows, stickerRow{kind: 3})
	}

	addSection := func(title string, list []*sticker) {
		matched := filterStickers(list, q)
		if len(matched) == 0 {
			return
		}
		rows = append(rows, stickerRow{kind: 4, title: title})
		for i := 0; i < len(matched); i += cols {
			end := min(i+cols, len(matched))
			rows = append(rows, stickerRow{kind: 5, items: matched[i:end]})
		}
	}

	before := len(rows)
	if s.tab == 0 || s.tab == 1 {
		addSection("VAULT STENCILS", s.vaultStencils)
	}
	if s.tab == 0 || s.tab == 2 {
		var custom []*sticker
		var packs []string
		groups := map[string][]*sticker{}
		for _, st := range s.list {
			if st.pack == "" {
				custom = append(custom, st)
				continue
			}
			if _, ok := groups[st.pack]; !ok {
				packs = append(packs, st.pack)
			}
			groups[st.pack] = append(groups[st.pack], st)
		}
		if len(custom) > 0 {
			addSection("MY STICKERS", custom)
		}
		for _, pk := range packs {
			addSection(strings.ToUpper(pk), groups[pk])
		}
	}
	if s.tab == 0 || s.tab == 3 {
		addSection("UML COMPONENTS", s.uml)
	}
	if s.tab == 0 || s.tab == 4 {
		addSection("SYSTEM DESIGN", s.sys)
	}
	if len(rows) == before {
		msg := "No matching stencils, stickers or components."
		if q != "" {
			msg = fmt.Sprintf("No matches for %q.", q)
		} else if s.tab == 1 {
			msg = "No vault stencils yet. Tag .svg/.yaml files with 'stencil', set kind: 'stencil', or import .excalidrawlib."
		} else if s.tab == 2 {
			msg = "No saved stickers yet. Select items and press ☆, or download a sticker pack."
		}
		rows = append(rows, stickerRow{kind: 6, title: msg})
	}

	tabLabels := [5]string{"All", "Stencils", "Stickers", "UML", "System"}
	return layout.Inset{Top: 8, Left: 16, Right: 12, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return material.List(a.th, &s.scroll).Layout(gtx, len(rows), func(gtx C, i int) D {
			row := rows[i]
			switch row.kind {
			case 0:
				return head(gtx)
			case 1:
				return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					ch := []layout.FlexChild{
						layout.Flexed(1, func(gtx C) D {
							return a.wideFieldLive(gtx, &s.search, "Search stickers, UML, system design…")
						}),
					}
					if q != "" {
						ch = append(ch, layout.Rigid(func(gtx C) D {
							return a.iconBtn(gtx, &s.searchClear, gClose, false, "Clear search")
						}))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
				})
			case 2:
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
					var chips []layout.Widget
					for idx, label := range tabLabels {
						idx, label := idx, label
						chips = append(chips, func(gtx C) D {
							return a.rawChip(gtx, &s.tabs[idx], label, s.tab == idx)
						})
					}
					return flow(gtx, chips...)
				})
			case 3:
				return layout.Inset{Top: 2, Bottom: 8}.Layout(gtx, func(gtx C) D { return a.rawText(gtx, hint, cMuted, 12) })
			case 4:
				return layout.Inset{Top: 6, Bottom: 4}.Layout(gtx, func(gtx C) D { return a.rawTitle(gtx, row.title) })
			case 6:
				return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx C) D { return a.rawText(gtx, row.title, cMuted, 12) })
			}
			gap := gtx.Dp(8)
			tw := (gtx.Constraints.Max.X - (cols-1)*gap) / cols
			var ch []layout.FlexChild
			for c, st := range row.items {
				st := st
				if c > 0 {
					ch = append(ch, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gap, 0)} }))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D { return a.stickerTile(gtx, st, tw) }))
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, ch...) })
		})
	})
}

// stickerTile draws a sticker scaled into a square tile, on the paper
// colour of the current page so it looks as it will when dropped.
func (a *App) stickerTile(gtx C, st *sticker, w int) D {
	d := st.use.Layout(gtx, func(gtx C) D {
		r := image.Rectangle{Max: image.Pt(w, w)}
		bg := a.doc.Pages[a.cv.Current()].Background.Color
		ring := cBorder
		if st.use.Hovered() {
			ring = cAccent
		}
		paint.FillShape(gtx.Ops, ring, clip.UniformRRect(r, gtx.Dp(10)).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(r.Inset(gtx.Dp(1.5)), gtx.Dp(9)).Op(gtx.Ops))
		pad := float32(gtx.Dp(8))
		bw, bh := st.bounds.Max.X-st.bounds.Min.X, st.bounds.Max.Y-st.bounds.Min.Y
		k := min((float32(w)-2*pad)/max(bw, 1), (float32(w)-2*pad)/max(bh, 1))
		off := f32.Pt((float32(w)-bw*k)/2, (float32(w)-bh*k)/2)
		cl := clip.UniformRRect(r, gtx.Dp(9)).Push(gtx.Ops)
		t := op.Affine(f32.AffineId().Offset(st.bounds.Min.Mul(-1)).Scale(f32.Point{}, f32.Pt(k, k)).Offset(off)).Push(gtx.Ops)
		for _, it := range st.items {
			canvas.DrawItem(gtx.Ops, it)
		}
		t.Pop()
		cl.Pop()
		return D{Size: r.Max}
	})
	if st.use.Hovered() || (st.path != "" && st.del.Hovered()) || st.dl.Hovered() {
		x := gtx.Dp(18)
		dlX := w - x - gtx.Dp(4)
		if st.path != "" {
			t := op.Offset(image.Pt(w-x-gtx.Dp(4), gtx.Dp(4))).Push(gtx.Ops)
			st.del.Layout(gtx, func(gtx C) D {
				r := image.Rectangle{Max: image.Pt(x, x)}
				paint.FillShape(gtx.Ops, cDanger, clip.Ellipse(r).Op(gtx.Ops))
				t := op.Offset(image.Pt(gtx.Dp(3), gtx.Dp(3))).Push(gtx.Ops)
				gDelete(gtx, x-gtx.Dp(6), cWhite)
				t.Pop()
				if st.del.Hovered() {
					a.tooltip(gtx, "Delete sticker", image.Pt(x/2, x+gtx.Dp(4)))
				}
				return D{Size: r.Max}
			})
			t.Pop()
			dlX = w - 2*x - gtx.Dp(8)
		}
		d := op.Offset(image.Pt(dlX, gtx.Dp(4))).Push(gtx.Ops)
		st.dl.Layout(gtx, func(gtx C) D {
			r := image.Rectangle{Max: image.Pt(x, x)}
			paint.FillShape(gtx.Ops, cAccent, clip.Ellipse(r).Op(gtx.Ops))
			t := op.Offset(image.Pt(gtx.Dp(3), gtx.Dp(3))).Push(gtx.Ops)
			gDownload(gtx, x-gtx.Dp(6), cWhite)
			t.Pop()
			if st.dl.Hovered() {
				a.tooltip(gtx, "Download as PNG", image.Pt(x/2, x+gtx.Dp(4)))
			}
			return D{Size: r.Max}
		})
		d.Pop()
	}
	if st.name != "" {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return d }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 3}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
					l := material.Body2(a.th, st.name)
					l.Color = cMuted
					l.TextSize = 11
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			}),
		)
	}
	return d
}
