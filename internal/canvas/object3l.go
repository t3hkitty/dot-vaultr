package canvas

import (
	"fmt"
	"image"
	"math"
	"strings"

	"gioui.org/f32"

	"dot/internal/document"
	"dot/internal/object3l"
)

// CanPunchOut reports whether the current selection supports the non-destructive
// Punch Out toggle (2+ shapes selected, or 1 existing 3-layer object selected).
func (c *Canvas) CanPunchOut() bool {
	if c.sel == nil {
		return false
	}
	if len(c.sel.items) >= 2 {
		return true
	}
	if len(c.sel.items) == 1 {
		if el, ok := c.sel.items[0].item.(*document.RawElement); ok {
			return object3l.IsObject3L(el)
		}
	}
	return false
}

// SelectionHasPunch reports whether the selected 3-layer object has an active punch mask.
func (c *Canvas) SelectionHasPunch() bool {
	if c.sel == nil || len(c.sel.items) != 1 {
		return false
	}
	el, ok := c.sel.items[0].item.(*document.RawElement)
	if !ok {
		return false
	}
	obj, ok := object3l.FromElement(el)
	return ok && obj.HasActivePunch()
}

// TogglePunchOut either converts 2+ selected shapes into a non-destructive 3-layer
// punch-out object (top/inner shape becomes punch: true in layers.bottom while
// outlines remain sharp in layers.lines), or toggles punch on/off for an already
// selected 3-layer object.
func (c *Canvas) TogglePunchOut() (string, error) {
	if c.sel == nil {
		return "", fmt.Errorf("select 2+ shapes or a 3-layer object first")
	}
	c.bake()

	// Single 3-layer object selected: toggle punch non-destructively.
	if len(c.sel.items) == 1 {
		si := c.sel.items[0]
		el, ok := si.item.(*document.RawElement)
		if !ok {
			return "", fmt.Errorf("select 2+ shapes to punch out")
		}
		obj, ok := object3l.FromElement(el)
		if !ok {
			return "", fmt.Errorf("selected item is not a 3-layer object")
		}
		toggled, active := object3l.TogglePunchOnObject(obj)
		rect := document.RawBox(el)
		next, err := object3l.NewElement(toggled, rect)
		if err != nil {
			return "", err
		}
		c.History.Do(c.Doc, &document.Splice{Page: c.sel.page, Layer: si.layer, Old: el, New: []document.Item{next}})
		InvalidateImageOp(el)
		c.sel = newSelection(c.sel.page, []selItem{{si.layer, next}})
		if active {
			return "Punch-out mask enabled", nil
		}
		return "Punch-out mask disabled (non-destructive)", nil
	}

	if len(c.sel.items) < 2 {
		return "", fmt.Errorf("select at least 2 shapes to punch out")
	}
	items := make([]document.Item, 0, len(c.sel.items))
	for _, si := range c.sel.items {
		items = append(items, si.item)
	}
	obj, rect, err := object3l.FromItemsPunchOut(items)
	if err != nil {
		return "", err
	}
	next, err := object3l.NewElement(obj, rect)
	if err != nil {
		return "", err
	}
	page := c.sel.page
	targetLayer := c.sel.items[len(c.sel.items)-1].layer
	var batch document.Batch
	for _, si := range c.sel.items {
		batch = append(batch, &document.RemoveItem{Page: page, Layer: si.layer, Item: si.item})
	}
	batch = append(batch, &document.AddItem{Page: page, Layer: targetLayer, Item: next})
	c.History.Do(c.Doc, batch)
	c.Tool = Select
	c.sel = newSelection(page, []selItem{{targetLayer, next}})
	return "Created 3-layer punch-out object", nil
}

// InsertObject3L centers a 3-layer object (such as a vault stencil) on the active page.
func (c *Canvas) InsertObject3L(obj *object3l.Object) error {
	if obj == nil {
		return fmt.Errorf("nil 3-layer object")
	}
	page, center := c.viewCenter()
	b := obj.NormalizeBounds()
	w, h := float32(b.W), float32(b.H)
	if f := min(1, page.Width*0.7/max(1, w), page.Height*0.6/max(1, h)); f < 1 {
		w, h = w*f, h*f
	}
	x := max(0, min(page.Width-w, center.X-w/2))
	y := max(0, min(page.Height-h, center.Y-h/2))
	el, err := object3l.NewElement(obj, document.Rect{Min: f32.Pt(x, y), Max: f32.Pt(x+w, y+h)})
	if err != nil {
		return err
	}
	c.addAndSelect(page, el)
	c.bounceIn(page, []document.Item{el})
	return nil
}

// InsertSVG imports an SVG (including Google Drawings exports) onto the active page.
// Editable primitives and compound evenodd/<mask> shapes are added as native canvas items
// and 3-layer punch objects; complex SVGs with gradients/filters/clipPath+text retain
// their lossless .svg source path and rasterize cleanly via high-DPI fallback.
func (c *Canvas) InsertSVG(svgData []byte, sourcePath string) (string, error) {
	parsed, err := object3l.ParseSVG(svgData)
	if err != nil {
		return "", err
	}
	page, center := c.viewCenter()
	vb := parsed.ViewBox
	vw, vh := max(1, vb.W), max(1, vb.H)
	scale := float32(min(1.0, float64(page.Width*0.8)/vw, float64(page.Height*0.6)/vh))
	if vw*float64(scale) < 40 && vh*float64(scale) < 40 {
		scale = float32(min(float64(page.Width*0.6)/vw, float64(page.Height*0.5)/vh))
	}
	ox := center.X - float32(vw)*scale/2 - float32(vb.X)*scale
	oy := center.Y - float32(vh)*scale/2 - float32(vb.Y)*scale
	offset := f32.Pt(max(0, ox), max(0, oy))

	if parsed.NeedsRasterFallback || (len(parsed.Shapes) == 0 && len(parsed.Objects) == 0 && len(parsed.Texts) == 0) {
		pngBytes, err := object3l.RasterizeSVGFallback(svgData, 1600)
		if err != nil {
			return "", err
		}
		if err := c.InsertImage(pngBytes); err != nil {
			return "", err
		}
		if sourcePath != "" && c.sel != nil && len(c.sel.items) == 1 {
			if el, ok := c.sel.items[0].item.(*document.RawElement); ok {
				el.SetAttr(object3l.SVGSourceAttr, sourcePath)
			}
		}
		reason := "high-DPI preview"
		if len(parsed.FallbackReasons) > 0 {
			reason = "high-DPI preview (" + strings.Join(parsed.FallbackReasons, ", ") + ")"
		}
		return "Imported SVG as " + reason, nil
	}

	layer := page.TopLayer()
	var batch document.Batch
	var sel []selItem
	for _, sh := range parsed.Shapes {
		for _, it := range object3l.ShapeToDocumentItems(sh, offset, scale) {
			batch = append(batch, &document.AddItem{Page: page, Layer: layer, Item: it})
			sel = append(sel, selItem{layer, it})
		}
	}
	for _, obj := range parsed.Objects {
		ob := obj.NormalizeBounds()
		rect := document.Rect{
			Min: f32.Pt(float32(ob.X)*scale+offset.X, float32(ob.Y)*scale+offset.Y),
			Max: f32.Pt(float32(ob.X+ob.W)*scale+offset.X, float32(ob.Y+ob.H)*scale+offset.Y),
		}
		el, err := object3l.NewElement(obj, rect)
		if err != nil {
			continue
		}
		if sourcePath != "" {
			el.SetAttr(object3l.SVGSourceAttr, sourcePath)
		}
		batch = append(batch, &document.AddItem{Page: page, Layer: layer, Item: el})
		sel = append(sel, selItem{layer, el})
	}
	for _, tsh := range parsed.Texts {
		for _, it := range object3l.ShapeToDocumentItems(tsh, offset, scale) {
			batch = append(batch, &document.AddItem{Page: page, Layer: layer, Item: it})
			sel = append(sel, selItem{layer, it})
		}
	}
	if len(batch) == 0 {
		return "", fmt.Errorf("svg contained no drawable elements")
	}
	c.ClearSelection()
	c.History.Do(c.Doc, batch)
	c.Tool = Select
	c.sel = newSelection(page, sel)
	return fmt.Sprintf("Imported %d editable SVG items", len(batch)), nil
}

// InsertMarkdown projects Markdown content onto canvas pages as wrapped inkRich="1"
// text boxes without modifying the raw .md file on disk.
func (c *Canvas) InsertMarkdown(mdText string, sourcePath string) error {
	text := strings.ReplaceAll(mdText, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("markdown file is empty")
	}
	page := c.Doc.Pages[c.Current()]
	marginX := float32(42)
	marginY := float32(42)
	wrapW := max(180, page.Width-2*marginX)
	usableH := max(200, page.Height-2*marginY)
	fontSize := float32(12)
	lineH := fontSize * 1.45
	linesPerPage := max(8, int(math.Floor(float64(usableH/lineH))))

	allLines := strings.Split(text, "\n")
	var batch document.Batch
	startIdx := c.Current()
	firstPage := page

	for chunk := 0; chunk*linesPerPage < len(allLines); chunk++ {
		end := min(len(allLines), (chunk+1)*linesPerPage)
		block := strings.Join(allLines[chunk*linesPerPage:end], "\n")
		targetPage := firstPage
		if chunk > 0 {
			targetPage = document.NewPage(firstPage.Width, firstPage.Height, firstPage.Background.Style, firstPage.Background.Color)
			batch = append(batch, &document.InsertPage{Index: startIdx + chunk, Page: targetPage})
		}
		el := document.NewText(f32.Pt(marginX, marginY), fontSize, document.Black, block)
		el.SetAttr(document.RichAttr, "1")
		el.SetAttr(document.WrapAttr, document.FormatNum(wrapW))
		if sourcePath != "" {
			el.SetAttr("inkMDSource", sourcePath)
		}
		batch = append(batch, &document.AddItem{Page: targetPage, Layer: targetPage.TopLayer(), Item: el})
	}
	c.History.Do(c.Doc, batch)
	c.ScrollToPage(startIdx)
	return nil
}

// InvalidateImageOp drops a single cached GPU image op (e.g., after toggling punch).
func InvalidateImageOp(e *document.RawElement) {
	imageMu.Lock()
	delete(imageOps, e)
	imageMu.Unlock()
}

// renderObject3LToImage renders an inkObject3L RawElement live onto its offscreen buffer.
func renderObject3LToImage(e *document.RawElement) image.Image {
	obj, ok := object3l.FromElement(e)
	if !ok {
		return e.Image()
	}
	rgba, err := object3l.Render(obj, 2.0)
	if err != nil {
		return e.Image()
	}
	return rgba
}
