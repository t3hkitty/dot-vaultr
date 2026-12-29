package object3l

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"

	"gioui.org/f32"

	"dot/internal/document"
)

// Attribute keys stored on document.RawElement (<image>) for non-destructive round-tripping.
const (
	AttrKey       = "inkObject3L"
	SVGSourceAttr = "inkSVGSource"
)

// NewElement creates a dot document <image> RawElement carrying the 3-layer
// object definition in inkObject3L and a pre-rendered transparent PNG payload.
func NewElement(obj *Object, rect document.Rect) (*document.RawElement, error) {
	pngBytes, err := RenderPNG(obj, 2.0)
	if err != nil {
		return nil, err
	}
	encoded, err := obj.EncodeJSON()
	if err != nil {
		return nil, err
	}
	el := &document.RawElement{
		Name:  "image",
		Inner: base64.StdEncoding.EncodeToString(pngBytes),
	}
	el.SetAttr("left", document.FormatNum(rect.Min.X))
	el.SetAttr("top", document.FormatNum(rect.Min.Y))
	el.SetAttr("right", document.FormatNum(rect.Max.X))
	el.SetAttr("bottom", document.FormatNum(rect.Max.Y))
	el.SetAttr(AttrKey, encoded)
	if obj.Name != "" {
		el.SetAttr("inkName", obj.Name)
	}
	if len(obj.Tags) > 0 {
		el.SetAttr("inkTags", strings.Join(obj.Tags, " "))
	}
	return el, nil
}

// IsObject3L reports whether e carries an inkObject3L definition.
func IsObject3L(e *document.RawElement) bool {
	return e != nil && e.Name == "image" && e.Attr(AttrKey) != ""
}

// FromElement parses the 3-layer Object attached to e, if present.
func FromElement(e *document.RawElement) (*Object, bool) {
	if !IsObject3L(e) {
		return nil, false
	}
	obj, err := ParseJSON(e.Attr(AttrKey))
	if err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// FromItemsPunchOut converts 2+ selected canvas items into a single non-destructive
// 3-layer object where the last/topmost shape is flagged punch: true (punchScope: "bottom")
// inside layers.bottom, while all outer and inner outlines stay sharp in layers.lines.
func FromItemsPunchOut(items []document.Item) (*Object, document.Rect, error) {
	if len(items) < 2 {
		return nil, document.Rect{}, fmt.Errorf("select at least 2 shapes to punch out")
	}
	var bounds document.Rect
	hasBounds := false
	for _, it := range items {
		b, ok := document.ItemBounds(it)
		if !ok {
			continue
		}
		if !hasBounds {
			bounds = b
			hasBounds = true
		} else {
			bounds.Min.X = min(bounds.Min.X, b.Min.X)
			bounds.Min.Y = min(bounds.Min.Y, b.Min.Y)
			bounds.Max.X = max(bounds.Max.X, b.Max.X)
			bounds.Max.Y = max(bounds.Max.Y, b.Max.Y)
		}
	}
	if !hasBounds || bounds.Max.X <= bounds.Min.X || bounds.Max.Y <= bounds.Min.Y {
		return nil, document.Rect{}, fmt.Errorf("selected shapes have empty bounds")
	}

	obj := &Object{
		ID:   fmt.Sprintf("punch-%d", time.Now().UnixNano()),
		Kind: "object",
		Name: "Punch-Out Object",
		Tags: []string{"punch"},
		Bounds: Bounds{
			X: 0,
			Y: 0,
			W: float64(bounds.Max.X - bounds.Min.X),
			H: float64(bounds.Max.Y - bounds.Min.Y),
		},
	}

	ox := float64(bounds.Min.X)
	oy := float64(bounds.Min.Y)
	for i, it := range items {
		isPunch := i == len(items)-1
		switch v := it.(type) {
		case *document.Stroke:
			bsh, lsh := strokeToShapes(v, ox, oy, fmt.Sprintf("s%d", i+1))
			if isPunch {
				bsh.Punch = true
				bsh.PunchScope = PunchScopeBottom
				bsh.Fill = ""
				obj.Layers.Bottom = append(obj.Layers.Bottom, bsh)
			} else {
				obj.Layers.Bottom = append(obj.Layers.Bottom, bsh)
			}
			if lsh != nil {
				obj.Layers.Lines = append(obj.Layers.Lines, *lsh)
			}
		case *document.RawElement:
			if v.Name == "text" {
				obj.Layers.Top = append(obj.Layers.Top, Shape{
					ID:       fmt.Sprintf("t%d", i+1),
					Shape:    "text",
					X:        float64(v.Float("x")) - ox,
					Y:        float64(v.Float("y")+v.Float("size")) - oy,
					Text:     v.Text(),
					FontSize: float64(v.Float("size")),
					Fill:     hexRGB(v.Color()),
				})
			}
		}
	}
	return obj, bounds, nil
}

// TogglePunchOnObject toggles punch: true non-destructively on an object's punch shapes.
// It returns the cloned object and true if punch is now active.
func TogglePunchOnObject(obj *Object) (*Object, bool) {
	if obj == nil {
		return nil, false
	}
	cp := obj.Clone()
	active := cp.HasActivePunch()
	if active {
		for i := range cp.Layers.Bottom {
			if cp.Layers.Bottom[i].Punch {
				cp.Layers.Bottom[i].Punch = false
				cp.Layers.Bottom[i].PunchDisabled = true
			}
		}
		for i := range cp.Layers.Lines {
			if cp.Layers.Lines[i].Punch {
				cp.Layers.Lines[i].Punch = false
				cp.Layers.Lines[i].PunchDisabled = true
			}
		}
		for i := range cp.Layers.Top {
			if cp.Layers.Top[i].Punch {
				cp.Layers.Top[i].Punch = false
				cp.Layers.Top[i].PunchDisabled = true
			}
		}
		return cp, false
	}

	restored := false
	for i := range cp.Layers.Bottom {
		if cp.Layers.Bottom[i].PunchDisabled {
			cp.Layers.Bottom[i].Punch = true
			cp.Layers.Bottom[i].PunchDisabled = false
			restored = true
		}
	}
	for i := range cp.Layers.Lines {
		if cp.Layers.Lines[i].PunchDisabled {
			cp.Layers.Lines[i].Punch = true
			cp.Layers.Lines[i].PunchDisabled = false
			restored = true
		}
	}
	for i := range cp.Layers.Top {
		if cp.Layers.Top[i].PunchDisabled {
			cp.Layers.Top[i].Punch = true
			cp.Layers.Top[i].PunchDisabled = false
			restored = true
		}
	}
	if !restored && len(cp.Layers.Bottom) >= 2 {
		last := len(cp.Layers.Bottom) - 1
		cp.Layers.Bottom[last].Punch = true
		cp.Layers.Bottom[last].PunchScope = PunchScopeBottom
		restored = true
	}
	return cp, restored
}

func strokeToShapes(st *document.Stroke, ox, oy float64, id string) (Shape, *Shape) {
	b := st.Bounds()
	w := float64(b.Max.X - b.Min.X)
	h := float64(b.Max.Y - b.Min.Y)
	fill := ""
	if st.Fill.A > 0 {
		fill = hexRGBA(st.Fill)
	}
	strokeCol := ""
	if st.Color.A > 0 {
		strokeCol = hexRGBA(st.Color)
	}
	var base Shape
	switch st.Shape {
	case "Ellipse":
		base = Shape{
			ID:    id,
			Shape: "ellipse",
			X:     float64(b.Min.X) - ox,
			Y:     float64(b.Min.Y) - oy,
			W:     w,
			H:     h,
			Fill:  fill,
		}
	case "Rectangle", "Rounded rectangle":
		base = Shape{
			ID:    id,
			Shape: "rect",
			X:     float64(b.Min.X) - ox,
			Y:     float64(b.Min.Y) - oy,
			W:     w,
			H:     h,
			RX:    float64(st.Corner),
			RY:    float64(st.Corner),
			Fill:  fill,
		}
	default:
		base = Shape{
			ID:    id,
			Shape: "path",
			D:     pointsToPathD(st.Points, ox, oy, len(st.Points) > 2),
			Fill:  fill,
		}
	}
	if fill == "" && strokeCol != "" {
		// Unfilled shapes used as base still get a solid fill only if they aren't a punch target.
		base.Fill = strokeCol
	}
	var line *Shape
	if strokeCol != "" && st.Width > 0 {
		ls := base
		ls.ID = id + "-stroke"
		ls.Fill = ""
		ls.Stroke = strokeCol
		ls.StrokeWidth = float64(st.Width)
		ls.Punch = false
		line = &ls
	}
	return base, line
}

func pointsToPathD(pts []f32.Point, ox, oy float64, close bool) string {
	if len(pts) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range pts {
		if i == 0 {
			fmt.Fprintf(&b, "M %s %s", fmtF(float64(p.X)-ox), fmtF(float64(p.Y)-oy))
		} else {
			fmt.Fprintf(&b, " L %s %s", fmtF(float64(p.X)-ox), fmtF(float64(p.Y)-oy))
		}
	}
	if close {
		b.WriteString(" Z")
	}
	return b.String()
}

// ShapeToDocumentItems converts a parsed non-punch SVG primitive into native dot canvas items.
func ShapeToDocumentItems(sh Shape, offset f32.Point, scale float32) []document.Item {
	kind := strings.ToLower(strings.TrimSpace(sh.Shape))
	if kind == "text" {
		if strings.TrimSpace(sh.Text) == "" {
			return nil
		}
		col := document.Black
		if c, ok := parseSVGColor(sh.Fill); ok {
			col = c
		}
		fs := float32(sh.FontSize) * scale
		if fs <= 0 {
			fs = 12
		}
		pos := f32.Pt(float32(sh.X)*scale+offset.X, float32(sh.Y)*scale+offset.Y-fs)
		return []document.Item{document.NewText(pos, fs, col, sh.Text)}
	}
	pts := shapeToPoints(sh, offset, scale)
	if len(pts) < 2 {
		return nil
	}
	st := &document.Stroke{
		Tool:   document.ToolPen,
		Points: pts,
		Width:  float32(max(1.0, sh.StrokeWidth)) * scale,
	}
	if c, ok := parseSVGColor(sh.Stroke); ok {
		st.Color = c
	} else {
		st.Color = color.NRGBA{}
	}
	if c, ok := parseSVGColor(sh.Fill); ok {
		st.Fill = c
		if st.Color.A == 0 {
			st.Color = c
			st.Width = 0.5
		}
	}
	if st.Color.A == 0 && st.Fill.A == 0 {
		st.Color = document.Black
	}
	switch kind {
	case "rect":
		st.Shape = "Rectangle"
		st.Corner = float32(sh.RX) * scale
	case "ellipse", "circle":
		st.Shape = "Ellipse"
	case "line":
		st.Shape = "Line"
	}
	return []document.Item{st}
}

func shapeToPoints(sh Shape, off f32.Point, scale float32) []f32.Point {
	pt := func(x, y float64) f32.Point {
		return f32.Pt(float32(x)*scale+off.X, float32(y)*scale+off.Y)
	}
	switch strings.ToLower(strings.TrimSpace(sh.Shape)) {
	case "rect":
		x0, y0, x1, y1 := sh.X, sh.Y, sh.X+sh.W, sh.Y+sh.H
		return []f32.Point{pt(x0, y0), pt(x1, y0), pt(x1, y1), pt(x0, y1), pt(x0, y0)}
	case "ellipse", "circle":
		rx, ry := sh.RX, sh.RY
		cx, cy := sh.CX, sh.CY
		if strings.ToLower(sh.Shape) == "circle" && sh.R > 0 {
			rx, ry = sh.R, sh.R
		} else if sh.W > 0 || sh.H > 0 {
			rx, ry = sh.W/2, sh.H/2
			cx, cy = sh.X+rx, sh.Y+ry
		}
		if rx <= 0 || ry <= 0 {
			return nil
		}
		const n = 48
		pts := make([]f32.Point, 0, n+1)
		for i := 0; i <= n; i++ {
			a := float64(i) * 2 * math.Pi / n
			pts = append(pts, pt(cx+rx*math.Cos(a), cy+ry*math.Sin(a)))
		}
		return pts
	case "line":
		return []f32.Point{pt(sh.X1, sh.Y1), pt(sh.X2, sh.Y2)}
	case "polygon", "polyline":
		raw := parsePointsList(sh.Points)
		if len(raw) < 2 {
			return nil
		}
		pts := make([]f32.Point, 0, len(raw)+1)
		for _, p := range raw {
			pts = append(pts, pt(p[0], p[1]))
		}
		if strings.ToLower(sh.Shape) == "polygon" {
			pts = append(pts, pts[0])
		}
		return pts
	case "path":
		return flattenPathD(sh.D, off, scale)
	}
	return nil
}

func flattenPathD(d string, off f32.Point, scale float32) []f32.Point {
	toks := tokenizePathD(d)
	var pts []f32.Point
	var cmd byte
	var cx, cy, sx, sy float64
	add := func(x, y float64) {
		pts = append(pts, f32.Pt(float32(x)*scale+off.X, float32(y)*scale+off.Y))
	}
	i := 0
	for i < len(toks) {
		if toks[i].cmd != 0 {
			cmd = toks[i].cmd
			i++
			continue
		}
		switch cmd {
		case 'M', 'm':
			if i+1 >= len(toks) {
				return pts
			}
			if cmd == 'm' {
				cx += toks[i].num
				cy += toks[i+1].num
			} else {
				cx, cy = toks[i].num, toks[i+1].num
			}
			sx, sy = cx, cy
			add(cx, cy)
			i += 2
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
		case 'L', 'l':
			if i+1 >= len(toks) {
				return pts
			}
			if cmd == 'l' {
				cx += toks[i].num
				cy += toks[i+1].num
			} else {
				cx, cy = toks[i].num, toks[i+1].num
			}
			add(cx, cy)
			i += 2
		case 'H', 'h':
			if cmd == 'h' {
				cx += toks[i].num
			} else {
				cx = toks[i].num
			}
			add(cx, cy)
			i++
		case 'V', 'v':
			if cmd == 'v' {
				cy += toks[i].num
			} else {
				cy = toks[i].num
			}
			add(cx, cy)
			i++
		case 'C', 'c':
			if i+5 >= len(toks) {
				return pts
			}
			x1, y1, x2, y2, x, y := toks[i].num, toks[i+1].num, toks[i+2].num, toks[i+3].num, toks[i+4].num, toks[i+5].num
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			for s := 1; s <= 12; s++ {
				t := float64(s) / 12
				mt := 1 - t
				px := mt*mt*mt*cx + 3*mt*mt*t*x1 + 3*mt*t*t*x2 + t*t*t*x
				py := mt*mt*mt*cy + 3*mt*mt*t*y1 + 3*mt*t*t*y2 + t*t*t*y
				add(px, py)
			}
			cx, cy = x, y
			i += 6
		case 'Q', 'q':
			if i+3 >= len(toks) {
				return pts
			}
			x1, y1, x, y := toks[i].num, toks[i+1].num, toks[i+2].num, toks[i+3].num
			if cmd == 'q' {
				x1 += cx
				y1 += cy
				x += cx
				y += cy
			}
			for s := 1; s <= 10; s++ {
				t := float64(s) / 10
				mt := 1 - t
				px := mt*mt*cx + 2*mt*t*x1 + t*t*x
				py := mt*mt*cy + 2*mt*t*y1 + t*t*y
				add(px, py)
			}
			cx, cy = x, y
			i += 4
		case 'Z', 'z':
			add(sx, sy)
			cx, cy = sx, sy
		default:
			i++
		}
	}
	return pts
}

func hexRGB(c color.NRGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func hexRGBA(c color.NRGBA) string {
	if c.A == 255 {
		return hexRGB(c)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}
