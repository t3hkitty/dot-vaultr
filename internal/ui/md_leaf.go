package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"dot/internal/anymd"
	"dot/internal/document"
	"dot/internal/vaultr"
)

// mdLeafState holds the lossless raw Markdown editor / preview view for a .md Leaf.
// Editing saves raw bytes untouched (preserving YAML frontmatter, tables, code fences).
type mdLeafState struct {
	on          bool
	mdPath      string
	sidecarPath string
	pairedSVG   string
	preview     bool
	dirty       bool
	ed          widget.Editor
	scroll      widget.List
	prevScroll  widget.List
	backBtn     widget.Clickable
	saveBtn     widget.Clickable
	editBtn     widget.Clickable
	previewBtn  widget.Clickable
	projectBtn  widget.Clickable
	splitBtn    widget.Clickable
	moveBtn     widget.Clickable
}

func (a *App) openMDLeaf(mdPath, sidecarPath string) {
	raw, err := os.ReadFile(mdPath)
	if err != nil {
		a.notifyRaw("Couldn't read Markdown Leaf: " + err.Error())
		return
	}
	m := &a.vaultUI.mdUI
	m.on = true
	m.mdPath = mdPath
	m.sidecarPath = sidecarPath
	if m.sidecarPath == "" {
		cand := anymd.SidecarPath(mdPath)
		if _, err := os.Stat(cand); err == nil {
			m.sidecarPath = cand
		}
	}
	svgCand := strings.TrimSuffix(mdPath, filepath.Ext(mdPath)) + ".svg"
	if _, err := os.Stat(svgCand); err == nil {
		m.pairedSVG = svgCand
	} else {
		m.pairedSVG = ""
	}
	m.ed.SingleLine = false
	m.ed.SetText(string(raw))
	m.dirty = false
	m.preview = false
	m.scroll.Axis = layout.Vertical
	m.prevScroll.Axis = layout.Vertical
}

func (a *App) saveMDLeaf() {
	m := &a.vaultUI.mdUI
	if !m.on || m.mdPath == "" {
		return
	}
	text := m.ed.Text()
	if err := os.WriteFile(m.mdPath, []byte(text), 0o644); err != nil {
		a.notifyRaw("Save failed: " + err.Error())
		return
	}
	// Losslessly update sidecar's updated timestamp without altering unknown keys or raw tags.
	scPath := m.sidecarPath
	if scPath == "" {
		scPath = anymd.SidecarPath(m.mdPath)
	}
	var sc *anymd.Sidecar
	if loaded, err := anymd.LoadSidecar(scPath); err == nil {
		sc = loaded
	} else {
		base := strings.TrimSuffix(filepath.Base(m.mdPath), filepath.Ext(m.mdPath))
		sc = anymd.NewSidecar(base, vaultr.HumanTitle(base), "notes", "leaf")
	}
	sc.Updated = time.Now().In(vaultr.PacificLocation()).Format(time.RFC3339)
	_ = anymd.WriteSidecar(scPath, sc)
	m.sidecarPath = scPath
	m.dirty = false
	a.refreshVault()
	a.notifyRaw("Saved " + filepath.Base(m.mdPath))
}

func (a *App) mdLeafView(gtx C) D {
	m := &a.vaultUI.mdUI
	if m.backBtn.Clicked(gtx) {
		if m.dirty {
			a.saveMDLeaf()
		}
		m.on = false
		a.home = true
		a.refreshVault()
		return D{Size: gtx.Constraints.Max}
	}
	if m.saveBtn.Clicked(gtx) {
		a.saveMDLeaf()
	}
	if m.editBtn.Clicked(gtx) {
		m.preview = false
	}
	if m.previewBtn.Clicked(gtx) {
		m.preview = true
	}
	if m.projectBtn.Clicked(gtx) {
		if m.dirty {
			a.saveMDLeaf()
		}
		raw := m.ed.Text()
		m.on = false
		a.setDocument(newFromDefaults(a.cfg), "")
		if err := a.cv.InsertMarkdown(raw, m.mdPath); err != nil {
			a.notifyRaw("Project failed: " + err.Error())
		} else {
			a.notify("Projected Markdown onto canvas (.md source untouched)")
		}
		return D{Size: gtx.Constraints.Max}
	}
	if m.splitBtn.Clicked(gtx) {
		if m.pairedSVG != "" {
			a.openPairedSVGInSplit(m.pairedSVG)
		} else if a.pane == nil {
			a.toggleSplit()
		}
	}
	if m.moveBtn.Clicked(gtx) {
		if m.dirty {
			a.saveMDLeaf()
		}
		payloads := []string{m.mdPath}
		if m.pairedSVG != "" {
			payloads = append(payloads, m.pairedSVG)
		}
		a.openMoveVaultDialog(filepath.Base(m.mdPath), payloads, m.sidecarPath)
	}
	for {
		ev, ok := m.ed.Update(gtx)
		if !ok {
			break
		}
		if _, changed := ev.(widget.ChangeEvent); changed {
			m.dirty = true
		}
	}

	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, homeBG, clip.Rect{Max: size}.Op())
	title := filepath.Base(m.mdPath)
	if m.dirty {
		title += " •"
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Toolbar
		layout.Rigid(func(gtx C) D {
			h := gtx.Dp(48)
			r := image.Rectangle{Max: image.Pt(size.X, h)}
			paint.FillShape(gtx.Ops, previewWell, clip.Rect(r).Op())
			paint.FillShape(gtx.Ops, cardLine, clip.Rect{Min: image.Pt(0, h-1), Max: r.Max}.Op())
			tg := gtx
			tg.Constraints = layout.Exact(r.Max)
			return layout.Inset{Left: 12, Right: 12}.Layout(tg, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &m.backBtn, "← Vault", false) }),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						l := material.Body1(a.th, title)
						l.Font.Weight = font.SemiBold
						l.Color = cText
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx C) D { return D{} }),
					layout.Rigid(func(gtx C) D {
						return segmented(gtx, a, []segment{
							{&m.editBtn, "Raw MD", !m.preview},
							{&m.previewBtn, "Preview", m.preview},
						})
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &m.saveBtn, "Save", m.dirty) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &m.projectBtn, "Project to Canvas", false) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &m.splitBtn, "Split Canvas", false) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &m.moveBtn, "Move to Vault", false) }),
				)
			})
		}),
		// Editor or Preview body
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 16, Left: 28, Right: 28}.Layout(gtx, func(gtx C) D {
				if !m.preview {
					return m.scroll.Layout(gtx, 1, func(gtx C, _ int) D {
						ed := material.Editor(a.th, &m.ed, "Write Markdown…")
						ed.Color = cText
						ed.HintColor = cMuted
						ed.TextSize = unit.Sp(14)
						return ed.Layout(gtx)
					})
				}
				lines := document.ParseRich(m.ed.Text())
				return m.prevScroll.Layout(gtx, len(lines), func(gtx C, i int) D {
					ln := lines[i]
					var sb strings.Builder
					switch ln.Kind {
					case document.BulletLine:
						sb.WriteString("• ")
					case document.TaskLine:
						sb.WriteString("☐ ")
					case document.TaskDoneLine:
						sb.WriteString("☑ ")
					case document.QuoteLine:
						sb.WriteString("│ ")
					}
					for _, sp := range ln.Spans {
						sb.WriteString(sp.Text)
					}
					sz := unit.Sp(14)
					wt := font.Normal
					col := cText
					switch ln.Kind {
					case document.Heading1Line:
						sz, wt = 22, font.Bold
					case document.Heading2Line:
						sz, wt = 18, font.SemiBold
					case document.Heading3Line:
						sz, wt = 15, font.SemiBold
					case document.QuoteLine:
						col = cMuted
					}
					return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
						l := material.Body1(a.th, sb.String())
						l.TextSize = sz
						l.Font.Weight = wt
						l.Color = col
						return l.Layout(gtx)
					})
				})
			})
		}),
	)
}
