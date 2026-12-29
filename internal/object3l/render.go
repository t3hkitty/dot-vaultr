package object3l

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/go-fonts/liberation/liberationsansregular"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	ttfOnce sync.Once
	ttfFont *opentype.Font
)

func loadFont() *opentype.Font {
	ttfOnce.Do(func() {
		if f, err := opentype.Parse(liberationsansregular.TTF); err == nil {
			ttfFont = f
		}
	})
	return ttfFont
}

// Render composites obj onto a transparent object-local offscreen *image.RGBA.
// It renders layers.bottom, applies punch: true shapes using exact Porter-Duff
// destination-out compositing, then draws layers.lines and layers.top above.
// Shapes with punchScope: "all" apply destination-out across all three layers.
func Render(obj *Object, scale float64) (*image.RGBA, error) {
	if obj == nil {
		return nil, fmt.Errorf("object3l: nil object")
	}
	if scale <= 0 {
		scale = 2.0
	}
	b := obj.NormalizeBounds()
	// Include stroke padding so border strokes on bounds edges are not clipped.
	pad := strokePad(obj)
	w := int(math.Ceil((b.W + 2*pad) * scale))
	h := int(math.Ceil((b.H + 2*pad) * scale))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w > 4096 || h > 4096 {
		f := 4096.0 / float64(max(w, h))
		scale *= f
		w = max(1, int(math.Ceil((b.W+2*pad)*scale)))
		h = max(1, int(math.Ceil((b.H+2*pad)*scale)))
	}
	ox := (b.X - pad)
	oy := (b.Y - pad)

	// 1. Render layers.bottom non-punch shapes onto an object-local offscreen buffer.
	bottomBuf := image.NewRGBA(image.Rect(0, 0, w, h))
	var bottomPunches []Shape
	var allPunches []Shape
	collectPunches := func(list []Shape) {
		for _, s := range list {
			if s.Punch {
				if s.EffectivePunchScope() == PunchScopeAll {
					allPunches = append(allPunches, s)
				} else {
					bottomPunches = append(bottomPunches, s)
				}
			}
		}
	}

	for _, s := range obj.Layers.Bottom {
		if s.Punch {
			continue
		}
		drawShape(bottomBuf, s, ox, oy, scale, false)
	}
	collectPunches(obj.Layers.Bottom)
	collectPunches(obj.Layers.Lines)
	collectPunches(obj.Layers.Top)

	// 2. Apply bottom-scoped punch shapes via destination-out compositing.
	if len(bottomPunches) > 0 {
		mask := image.NewRGBA(image.Rect(0, 0, w, h))
		for _, p := range bottomPunches {
			drawShape(mask, p, ox, oy, scale, true)
		}
		destinationOut(bottomBuf, mask)
	}

	// 3. Composite lines and top layers above masked bottom.
	out := bottomBuf
	for _, s := range obj.Layers.Lines {
		if s.Punch {
			continue
		}
		ls := s
		ls.Fill = "" // lines layer keeps stroke outlines sharp and unfilled
		drawShape(out, ls, ox, oy, scale, false)
	}
	for _, s := range obj.Layers.Top {
		if s.Punch {
			continue
		}
		drawShape(out, s, ox, oy, scale, false)
	}

	// 4. Apply punchScope: "all" via destination-out across all layers.
	if len(allPunches) > 0 {
		mask := image.NewRGBA(image.Rect(0, 0, w, h))
		for _, p := range allPunches {
			drawShape(mask, p, ox, oy, scale, true)
		}
		destinationOut(out, mask)
	}
	return out, nil
}

// RenderPNG renders obj and encodes the offscreen buffer as PNG bytes.
func RenderPNG(obj *Object, scale float64) ([]byte, error) {
	img, err := Render(obj, scale)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// strokePad returns extra margin (in object units) so outer strokes aren't clipped.
func strokePad(obj *Object) float64 {
	var maxSW float64
	for _, list := range [][]Shape{obj.Layers.Bottom, obj.Layers.Lines, obj.Layers.Top} {
		for _, s := range list {
			if s.StrokeWidth > maxSW {
				maxSW = s.StrokeWidth
			}
		}
	}
	if maxSW <= 0 {
		return 0
	}
	return maxSW
}

// destinationOut applies Porter-Duff destination-out compositing:
// dst = dst * (1 - maskAlpha). Operates on Go's premultiplied *image.RGBA buffers.
func destinationOut(dst, mask *image.RGBA) {
	n := len(dst.Pix)
	for i := 0; i < n; i += 4 {
		ma := uint32(mask.Pix[i+3])
		if ma == 0 {
			continue
		}
		if ma == 255 {
			dst.Pix[i] = 0
			dst.Pix[i+1] = 0
			dst.Pix[i+2] = 0
			dst.Pix[i+3] = 0
			continue
		}
		inv := 255 - ma
		dst.Pix[i] = uint8((uint32(dst.Pix[i])*inv + 127) / 255)
		dst.Pix[i+1] = uint8((uint32(dst.Pix[i+1])*inv + 127) / 255)
		dst.Pix[i+2] = uint8((uint32(dst.Pix[i+2])*inv + 127) / 255)
		dst.Pix[i+3] = uint8((uint32(dst.Pix[i+3])*inv + 127) / 255)
	}
}

func drawShape(dst *image.RGBA, s Shape, ox, oy, scale float64, asMask bool) {
	opacity := s.Opacity
	if opacity <= 0 || opacity > 1 {
		if opacity <= 0 {
			opacity = 1.0
		} else {
			opacity = 1.0
		}
	}
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	kind := strings.ToLower(strings.TrimSpace(s.Shape))

	if kind == "text" {
		col := color.NRGBA{R: 0x1f, G: 0x1b, B: 0x24, A: 0xff}
		if asMask {
			col = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
		} else if c, ok := parseSVGColor(s.Fill); ok {
			col = c
		} else if c, ok := parseSVGColor(s.Stroke); ok {
			col = c
		}
		col = applyAlpha(col, opacity)
		drawTextOnRGBA(dst, s.Text, (s.X-ox)*scale, (s.Y-oy)*scale, max(6, s.FontSize)*scale, col)
		return
	}

	fillActive := asMask || (s.Fill != "" && !strings.EqualFold(s.Fill, "none"))
	strokeActive := !asMask && s.Stroke != "" && !strings.EqualFold(s.Stroke, "none") && s.StrokeWidth > 0

	if fillActive && kind != "line" && kind != "polyline" {
		fillCol := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
		if !asMask {
			c, ok := parseSVGColor(s.Fill)
			if !ok {
				fillCol = color.NRGBA{}
			} else {
				fillCol = applyAlpha(c, opacity)
			}
		} else {
			fillCol = applyAlpha(fillCol, opacity)
		}
		if fillCol.A > 0 {
			scanner := rasterx.NewScannerGV(w, h, dst, dst.Bounds())
			scanner.SetWinding(!strings.EqualFold(strings.TrimSpace(s.FillRule), "evenodd"))
			scanner.SetColor(fillCol)
			filler := rasterx.NewFiller(w, h, scanner)
			emitShapePath(filler, s, ox, oy, scale, true)
			filler.Draw()
		}
	}

	if strokeActive {
		c, ok := parseSVGColor(s.Stroke)
		if ok {
			strokeCol := applyAlpha(c, opacity)
			if strokeCol.A > 0 {
				scanner := rasterx.NewScannerGV(w, h, dst, dst.Bounds())
				scanner.SetColor(strokeCol)
				dasher := rasterx.NewDasher(w, h, scanner)
				sw := fixed.Int26_6(math.Round(s.StrokeWidth * scale * 64))
				if sw < 1 {
					sw = 1
				}
				dasher.SetStroke(sw, 4<<6, rasterx.RoundCap, rasterx.RoundCap, rasterx.RoundGap, rasterx.Round, nil, 0)
				emitShapePath(dasher, s, ox, oy, scale, false)
				dasher.Draw()
			}
		}
	}
}

func drawTextOnRGBA(dst *image.RGBA, txt string, x, y, sizePx float64, col color.NRGBA) {
	if strings.TrimSpace(txt) == "" {
		return
	}
	var face font.Face
	if f := loadFont(); f != nil {
		if of, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    sizePx,
			DPI:     72,
			Hinting: font.HintingFull,
		}); err == nil {
			defer of.Close()
			face = of
		}
	}
	if face == nil {
		face = basicfont.Face7x13
	}
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(int(math.Round(x)), int(math.Round(y))),
	}
	lineH := int(math.Round(sizePx * 1.25))
	for i, line := range strings.Split(txt, "\n") {
		d.Dot = fixed.P(int(math.Round(x)), int(math.Round(y))+i*lineH)
		d.DrawString(line)
	}
}

func emitShapePath(p rasterx.Rasterx, s Shape, ox, oy, scale float64, forFill bool) {
	tx := func(v float64) float64 { return (v - ox) * scale }
	ty := func(v float64) float64 { return (v - oy) * scale }

	switch strings.ToLower(strings.TrimSpace(s.Shape)) {
	case "ellipse":
		rx, ry := s.RX, s.RY
		cx, cy := s.CX, s.CY
		if s.W > 0 || s.H > 0 {
			rx = s.W / 2
			ry = s.H / 2
			cx = s.X + rx
			cy = s.Y + ry
		}
		if rx > 0 && ry > 0 {
			rasterx.AddEllipse(tx(cx), ty(cy), rx*scale, ry*scale, 0, p)
		}
	case "circle":
		r := s.R
		cx, cy := s.CX, s.CY
		if r <= 0 && (s.W > 0 || s.H > 0) {
			r = min(s.W, s.H) / 2
			cx = s.X + s.W/2
			cy = s.Y + s.H/2
		}
		if r > 0 {
			rasterx.AddCircle(tx(cx), ty(cy), r*scale, p)
		}
	case "rect":
		if s.W > 0 && s.H > 0 {
			x0, y0 := tx(s.X), ty(s.Y)
			x1, y1 := tx(s.X+s.W), ty(s.Y+s.H)
			if s.RX > 0 || s.RY > 0 {
				rx, ry := s.RX, s.RY
				if ry <= 0 {
					ry = rx
				}
				if rx <= 0 {
					rx = ry
				}
				rasterx.AddRoundRect(x0, y0, x1, y1, rx*scale, ry*scale, 0, rasterx.RoundGap, p)
			} else {
				rasterx.AddRect(x0, y0, x1, y1, 0, p)
			}
		}
	case "line":
		p.Start(rasterx.ToFixedP(tx(s.X1), ty(s.Y1)))
		p.Line(rasterx.ToFixedP(tx(s.X2), ty(s.Y2)))
		p.Stop(false)
	case "polygon", "polyline":
		pts := parsePointsList(s.Points)
		if len(pts) >= 2 {
			p.Start(rasterx.ToFixedP(tx(pts[0][0]), ty(pts[0][1])))
			for _, pt := range pts[1:] {
				p.Line(rasterx.ToFixedP(tx(pt[0]), ty(pt[1])))
			}
			closed := strings.ToLower(s.Shape) == "polygon" || forFill
			p.Stop(closed)
		}
	case "path":
		emitSVGPathD(p, s.D, ox, oy, scale)
	}
}

func applyAlpha(c color.NRGBA, opacity float64) color.NRGBA {
	if opacity >= 1 {
		return c
	}
	if opacity <= 0 {
		c.A = 0
		return c
	}
	c.A = uint8(math.Round(float64(c.A) * opacity))
	return c
}

func parseSVGColor(raw string) (color.NRGBA, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "none" || s == "transparent" {
		return color.NRGBA{}, false
	}
	switch s {
	case "black":
		return color.NRGBA{0, 0, 0, 255}, true
	case "white":
		return color.NRGBA{255, 255, 255, 255}, true
	case "red":
		return color.NRGBA{255, 0, 0, 255}, true
	case "green":
		return color.NRGBA{0, 128, 0, 255}, true
	case "blue":
		return color.NRGBA{0, 0, 255, 255}, true
	case "yellow":
		return color.NRGBA{255, 255, 0, 255}, true
	case "gray", "grey":
		return color.NRGBA{128, 128, 128, 255}, true
	case "purple":
		return color.NRGBA{128, 0, 128, 255}, true
	case "orange":
		return color.NRGBA{255, 165, 0, 255}, true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		switch len(h) {
		case 3:
			r, err1 := strconv.ParseUint(string(h[0])+string(h[0]), 16, 8)
			g, err2 := strconv.ParseUint(string(h[1])+string(h[1]), 16, 8)
			b, err3 := strconv.ParseUint(string(h[2])+string(h[2]), 16, 8)
			if err1 == nil && err2 == nil && err3 == nil {
				return color.NRGBA{uint8(r), uint8(g), uint8(b), 255}, true
			}
		case 6:
			v, err := strconv.ParseUint(h, 16, 32)
			if err == nil {
				return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, true
			}
		case 8:
			v, err := strconv.ParseUint(h, 16, 32)
			if err == nil {
				return color.NRGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
			}
		}
	}
	if strings.HasPrefix(s, "rgb(") && strings.HasSuffix(s, ")") {
		parts := strings.Split(s[4:len(s)-1], ",")
		if len(parts) == 3 {
			r, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
			g, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
			b, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
			return color.NRGBA{uint8(clampInt(r, 0, 255)), uint8(clampInt(g, 0, 255)), uint8(clampInt(b, 0, 255)), 255}, true
		}
	}
	if strings.HasPrefix(s, "rgba(") && strings.HasSuffix(s, ")") {
		parts := strings.Split(s[5:len(s)-1], ",")
		if len(parts) == 4 {
			r, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
			g, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
			b, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
			af, _ := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			return color.NRGBA{uint8(clampInt(r, 0, 255)), uint8(clampInt(g, 0, 255)), uint8(clampInt(b, 0, 255)), uint8(math.Round(max(0, min(1, af)) * 255))}, true
		}
	}
	return color.NRGBA{}, false
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func parsePointsList(s string) [][2]float64 {
	nums := tokenizeNumbers(s)
	out := make([][2]float64, 0, len(nums)/2)
	for i := 0; i+1 < len(nums); i += 2 {
		out = append(out, [2]float64{nums[i], nums[i+1]})
	}
	return out
}

// tokenizeNumbers extracts floating-point numbers from SVG attribute strings.
func tokenizeNumbers(s string) []float64 {
	var out []float64
	i := 0
	n := len(s)
	for i < n {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			i++
			continue
		}
		start := i
		if c == '+' || c == '-' {
			i++
		}
		hasDot := false
		for i < n {
			ch := s[i]
			if ch >= '0' && ch <= '9' {
				i++
			} else if ch == '.' && !hasDot {
				hasDot = true
				i++
			} else {
				break
			}
		}
		if i < n && (s[i] == 'e' || s[i] == 'E') {
			i++
			if i < n && (s[i] == '+' || s[i] == '-') {
				i++
			}
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		if i == start {
			i++
			continue
		}
		if v, err := strconv.ParseFloat(s[start:i], 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

type pathToken struct {
	cmd byte
	num float64
}

func tokenizePathD(d string) []pathToken {
	var toks []pathToken
	i := 0
	n := len(d)
	for i < n {
		c := d[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			i++
			continue
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			toks = append(toks, pathToken{cmd: c})
			i++
			continue
		}
		start := i
		if c == '+' || c == '-' {
			i++
		}
		hasDot := false
		for i < n {
			ch := d[i]
			if ch >= '0' && ch <= '9' {
				i++
			} else if ch == '.' && !hasDot {
				hasDot = true
				i++
			} else {
				break
			}
		}
		if i < n && (d[i] == 'e' || d[i] == 'E') {
			i++
			if i < n && (d[i] == '+' || d[i] == '-') {
				i++
			}
			for i < n && d[i] >= '0' && d[i] <= '9' {
				i++
			}
		}
		if i == start {
			i++
			continue
		}
		if v, err := strconv.ParseFloat(d[start:i], 64); err == nil {
			toks = append(toks, pathToken{num: v})
		}
	}
	return toks
}

// emitSVGPathD feeds an SVG path data string into rasterx.Rasterx.
func emitSVGPathD(p rasterx.Rasterx, d string, ox, oy, scale float64) {
	toks := tokenizePathD(d)
	if len(toks) == 0 {
		return
	}
	tx := func(v float64) float64 { return (v - ox) * scale }
	ty := func(v float64) float64 { return (v - oy) * scale }

	var (
		idx         int
		cmd         byte
		cx, cy      float64
		sx, sy      float64
		lastCtrlX   float64
		lastCtrlY   float64
		prevCmd     byte
		inSubpath   bool
		needNumbers = func(count int) ([]float64, bool) {
			if idx+count > len(toks) {
				return nil, false
			}
			out := make([]float64, count)
			for k := 0; k < count; k++ {
				if toks[idx+k].cmd != 0 {
					return nil, false
				}
				out[k] = toks[idx+k].num
			}
			idx += count
			return out, true
		}
	)

	for idx < len(toks) {
		if toks[idx].cmd != 0 {
			cmd = toks[idx].cmd
			idx++
		}
		switch cmd {
		case 'M', 'm':
			vals, ok := needNumbers(2)
			if !ok {
				return
			}
			if inSubpath {
				p.Stop(false)
			}
			if cmd == 'm' {
				cx += vals[0]
				cy += vals[1]
			} else {
				cx, cy = vals[0], vals[1]
			}
			sx, sy = cx, cy
			p.Start(rasterx.ToFixedP(tx(cx), ty(cy)))
			inSubpath = true
			prevCmd = cmd
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
		case 'L', 'l':
			vals, ok := needNumbers(2)
			if !ok {
				return
			}
			if cmd == 'l' {
				cx += vals[0]
				cy += vals[1]
			} else {
				cx, cy = vals[0], vals[1]
			}
			p.Line(rasterx.ToFixedP(tx(cx), ty(cy)))
			prevCmd = cmd
		case 'H', 'h':
			vals, ok := needNumbers(1)
			if !ok {
				return
			}
			if cmd == 'h' {
				cx += vals[0]
			} else {
				cx = vals[0]
			}
			p.Line(rasterx.ToFixedP(tx(cx), ty(cy)))
			prevCmd = cmd
		case 'V', 'v':
			vals, ok := needNumbers(1)
			if !ok {
				return
			}
			if cmd == 'v' {
				cy += vals[0]
			} else {
				cy = vals[0]
			}
			p.Line(rasterx.ToFixedP(tx(cx), ty(cy)))
			prevCmd = cmd
		case 'C', 'c':
			vals, ok := needNumbers(6)
			if !ok {
				return
			}
			x1, y1, x2, y2, x, y := vals[0], vals[1], vals[2], vals[3], vals[4], vals[5]
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			p.CubeBezier(rasterx.ToFixedP(tx(x1), ty(y1)), rasterx.ToFixedP(tx(x2), ty(y2)), rasterx.ToFixedP(tx(x), ty(y)))
			lastCtrlX, lastCtrlY = x2, y2
			cx, cy = x, y
			prevCmd = cmd
		case 'S', 's':
			vals, ok := needNumbers(4)
			if !ok {
				return
			}
			x1, y1 := cx, cy
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				x1 = 2*cx - lastCtrlX
				y1 = 2*cy - lastCtrlY
			}
			x2, y2, x, y := vals[0], vals[1], vals[2], vals[3]
			if cmd == 's' {
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			p.CubeBezier(rasterx.ToFixedP(tx(x1), ty(y1)), rasterx.ToFixedP(tx(x2), ty(y2)), rasterx.ToFixedP(tx(x), ty(y)))
			lastCtrlX, lastCtrlY = x2, y2
			cx, cy = x, y
			prevCmd = cmd
		case 'Q', 'q':
			vals, ok := needNumbers(4)
			if !ok {
				return
			}
			x1, y1, x, y := vals[0], vals[1], vals[2], vals[3]
			if cmd == 'q' {
				x1 += cx
				y1 += cy
				x += cx
				y += cy
			}
			p.QuadBezier(rasterx.ToFixedP(tx(x1), ty(y1)), rasterx.ToFixedP(tx(x), ty(y)))
			lastCtrlX, lastCtrlY = x1, y1
			cx, cy = x, y
			prevCmd = cmd
		case 'T', 't':
			vals, ok := needNumbers(2)
			if !ok {
				return
			}
			x1, y1 := cx, cy
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				x1 = 2*cx - lastCtrlX
				y1 = 2*cy - lastCtrlY
			}
			x, y := vals[0], vals[1]
			if cmd == 't' {
				x += cx
				y += cy
			}
			p.QuadBezier(rasterx.ToFixedP(tx(x1), ty(y1)), rasterx.ToFixedP(tx(x), ty(y)))
			lastCtrlX, lastCtrlY = x1, y1
			cx, cy = x, y
			prevCmd = cmd
		case 'A', 'a':
			vals, ok := needNumbers(7)
			if !ok {
				return
			}
			nx, ny := vals[5], vals[6]
			if cmd == 'a' {
				nx += cx
				ny += cy
			}
			arcVals := []float64{vals[0] * scale, vals[1] * scale, vals[2], vals[3], vals[4], tx(nx), ty(ny)}
			rasterx.AddArc(arcVals, tx(cx), ty(cy), tx(nx), ty(ny), p)
			cx, cy = nx, ny
			prevCmd = cmd
		case 'Z', 'z':
			if inSubpath {
				p.Stop(true)
				inSubpath = false
			}
			cx, cy = sx, sy
			prevCmd = cmd
		default:
			return
		}
	}
	if inSubpath {
		p.Stop(false)
	}
}
