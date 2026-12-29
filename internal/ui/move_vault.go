package ui

import (
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/explorer"

	"dot/internal/anymd"
	"dot/internal/vaultr"
)

// moveVaultState drives the Move to Vault dialog using vaultr.MoveLeavesToVault.
type moveVaultState struct {
	on          bool
	label       string
	payloads    []string
	sidecarPath string
	targetEd    widget.Editor
	targetBtns  map[string]*widget.Clickable
	browseBtn   widget.Clickable
	moveBtn     widget.Clickable
	cancelBtn   widget.Clickable
}

func (a *App) openMoveVaultForLeaf(l *vaultr.Leaf) {
	if l == nil {
		return
	}
	var payloads []string
	if l.IsPair() {
		payloads = []string{l.PairedMDPath, l.PairedSVGPath}
	} else if l.PrimaryPath != "" && strings.ToLower(l.Ext) != ".yaml" {
		payloads = []string{l.PrimaryPath}
	}
	a.openMoveVaultDialog(l.DisplayTitle(), payloads, l.SidecarPath)
}

func (a *App) openMoveVaultForCurrent() {
	if a.vaultUI.mdUI.on && a.vaultUI.mdUI.mdPath != "" {
		m := &a.vaultUI.mdUI
		payloads := []string{m.mdPath}
		if m.pairedSVG != "" {
			payloads = append(payloads, m.pairedSVG)
		}
		a.openMoveVaultDialog(filepath.Base(m.mdPath), payloads, m.sidecarPath)
		return
	}
	if a.vaultUI.svgSourcePath != "" {
		sc := anymd.SidecarPath(a.vaultUI.svgSourcePath)
		if _, err := os.Stat(sc); err != nil {
			sc = ""
		}
		a.openMoveVaultDialog(filepath.Base(a.vaultUI.svgSourcePath), []string{a.vaultUI.svgSourcePath}, sc)
		return
	}
	if a.path != "" {
		sc := anymd.SidecarPath(a.path)
		if _, err := os.Stat(sc); err != nil {
			sc = ""
		}
		a.openMoveVaultDialog(filepath.Base(a.path), []string{a.path}, sc)
		return
	}
	a.notify("Open a Leaf or notebook first to move it to a vault")
}

func (a *App) openMoveVaultDialog(label string, payloads []string, sidecarPath string) {
	mv := &a.vaultUI.moveUI
	mv.on = true
	mv.label = label
	mv.payloads = payloads
	mv.sidecarPath = sidecarPath
	mv.targetEd.SingleLine = true
	mv.targetEd.SetText("")
}

func (a *App) moveVaultDialog(gtx C) {
	mv := &a.vaultUI.moveUI
	if !mv.on {
		return
	}
	if mv.cancelBtn.Clicked(gtx) {
		mv.on = false
		return
	}
	target := strings.TrimSpace(mv.targetEd.Text())
	for _, d := range a.vaultListDirs() {
		if btnFor(&mv.targetBtns, d).Clicked(gtx) {
			mv.targetEd.SetText(d)
			target = d
		}
	}
	if mv.browseBtn.Clicked(gtx) && a.exp != nil {
		a.async(func() func() {
			dir, err := a.exp.ChooseFolder()
			if err != nil {
				if errors.Is(err, explorer.ErrUserDecline) {
					return nil
				}
				return func() { a.notifyRaw("Folder picker unavailable: " + err.Error()) }
			}
			if dir == "" {
				return nil
			}
			return func() {
				mv.targetEd.SetText(dir)
				a.redraw()
			}
		})
	}
	if mv.moveBtn.Clicked(gtx) && target != "" {
		payloads, scPath, lbl := mv.payloads, mv.sidecarPath, mv.label
		mv.on = false
		a.executeMoveToVault(lbl, payloads, scPath, target)
		return
	}

	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, color.NRGBA{0, 0, 0, 0x99}, clip.Rect{Max: size}.Op())
	block(gtx, image.Rectangle{Max: size}, 0)
	at(gtx, layout.Center, layout.Inset{Top: 20, Bottom: 20, Left: 20, Right: 20}, func(gtx C) D {
		w := min(gtx.Dp(440), size.X-gtx.Dp(40))
		cg := gtx
		cg.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, size.Y-gtx.Dp(80))}
		return card(cg, func(gtx C) D {
			return layout.Inset{Top: 18, Bottom: 18, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx C) D {
						l := material.H6(a.th, "Move to Vault")
						l.Font.Weight = font.SemiBold
						l.Color = cText
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						return a.rawText(gtx, "Relocate "+mv.label+" (+ paired .yaml sidecar) via verified CSV-diff move.", cMuted, 12.5)
					}),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
				}
				for _, d := range a.vaultListDirs() {
					d := d
					children = append(children, layout.Rigid(func(gtx C) D {
						return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
							return a.rawChip(gtx, btnFor(&mv.targetBtns, d), filepath.Base(d)+"  ("+d+")", strings.TrimSpace(mv.targetEd.Text()) == d)
						})
					}))
				}
				children = append(children,
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D { return a.wideFieldLive(gtx, &mv.targetEd, "/path/to/target-vault") }),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &mv.browseBtn, "Browse Folder…", false) }),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D { return D{} }),
							layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &mv.cancelBtn, "Cancel", false) }),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx C) D { return a.rawChip(gtx, &mv.moveBtn, "Move Now", true) }),
						)
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		})
	})
}

func (a *App) executeMoveToVault(label string, payloads []string, sidecarPath, targetVault string) {
	a.async(func() func() {
		moved, _, err := vaultr.MoveLeavesToVault(payloads, sidecarPath, targetVault, vaultr.IngestOptions{})
		return func() {
			if err != nil {
				a.notifyRaw("Move to Vault failed: " + err.Error())
				return
			}
			a.cfg.AddVault(targetVault)
			if a.vaultUI.mdUI.on {
				a.vaultUI.mdUI.on = false
				a.home = true
			}
			if a.vaultUI.svgSourcePath != "" {
				a.vaultUI.svgSourcePath = ""
			}
			a.refreshVault()
			a.scanNotes()
			a.notifyRaw("Moved " + label + " → " + filepath.Base(targetVault) + " (" + moved.BaseName + ")")
		}
	})
}

var _ = unit.Dp(0)
