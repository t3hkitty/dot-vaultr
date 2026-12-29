package object3l

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// ExportSVG emits a standalone SVG document for obj matching ANYMD_SPEC.md Section 5.
func ExportSVG(obj *Object) string {
	b := obj.NormalizeBounds()
	var s strings.Builder
	fmt.Fprintf(&s, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="%s %s %s %s">`+"\n",
		fmtF(b.W), fmtF(b.H), fmtF(b.X), fmtF(b.Y), fmtF(b.W), fmtF(b.H))
	s.WriteString(ExportSVGGroup(obj, b.X, b.Y, b.W, b.H))
	s.WriteString("</svg>\n")
	return s.String()
}

// ExportSVGGroup emits the 3-layer SVG <defs>/<mask> + bottom/lines/top <g> block
// positioned into (x, y, w, h).
func ExportSVGGroup(obj *Object, x, y, w, h float64) string {
	if obj == nil {
		return ""
	}
	b := obj.NormalizeBounds()
	id := safeID(obj.ID)
	var bottomPunches, allPunches []Shape
	collect := func(list []Shape) {
		for _, sh := range list {
			if sh.Punch {
				if sh.EffectivePunchScope() == PunchScopeAll {
					allPunches = append(allPunches, sh)
				} else {
					bottomPunches = append(bottomPunches, sh)
				}
			}
		}
	}
	collect(obj.Layers.Bottom)
	collect(obj.Layers.Lines)
	collect(obj.Layers.Top)

	var s strings.Builder
	maskBottomID := "mask-" + id
	maskAllID := "mask-" + id + "-all"
	if len(bottomPunches) > 0 || len(allPunches) > 0 {
		s.WriteString("<defs>\n")
		if len(bottomPunches) > 0 {
			writeMaskDef(&s, maskBottomID, b, bottomPunches)
		}
		if len(allPunches) > 0 {
			writeMaskDef(&s, maskAllID, b, allPunches)
		}
		s.WriteString("</defs>\n")
	}

	transform := ""
	if w > 0 && h > 0 && (x != b.X || y != b.Y || w != b.W || h != b.H) {
		sx, sy := w/b.W, h/b.H
		transform = fmt.Sprintf(` transform="translate(%s %s) scale(%s %s)"`, fmtF(x-b.X*sx), fmtF(y-b.Y*sy), fmtF(sx), fmtF(sy))
	}
	if len(allPunches) > 0 {
		fmt.Fprintf(&s, `<g id="%s" data-object3l="1" mask="url(#%s)"%s>`+"\n", xmlEsc(id), xmlEsc(maskAllID), transform)
	} else {
		fmt.Fprintf(&s, `<g id="%s" data-object3l="1"%s>`+"\n", xmlEsc(id), transform)
	}

	if len(bottomPunches) > 0 {
		fmt.Fprintf(&s, `<g data-layer="bottom" mask="url(#%s)">`+"\n", xmlEsc(maskBottomID))
	} else {
		s.WriteString(`<g data-layer="bottom">` + "\n")
	}
	for _, sh := range obj.Layers.Bottom {
		if sh.Punch {
			continue
		}
		writeSVGShape(&s, sh, false, false)
	}
	s.WriteString("</g>\n")

	s.WriteString(`<g data-layer="lines" fill="none">` + "\n")
	for _, sh := range obj.Layers.Lines {
		if sh.Punch {
			continue
		}
		writeSVGShape(&s, sh, true, false)
	}
	s.WriteString("</g>\n")

	s.WriteString(`<g data-layer="top">` + "\n")
	for _, sh := range obj.Layers.Top {
		if sh.Punch {
			continue
		}
		writeSVGShape(&s, sh, false, false)
	}
	s.WriteString("</g>\n")
	s.WriteString("</g>\n")
	return s.String()
}

func writeMaskDef(s *strings.Builder, maskID string, b Bounds, punches []Shape) {
	pad := max(b.W, b.H) * 0.25
	fmt.Fprintf(s, `<mask id="%s">`+"\n", xmlEsc(maskID))
	fmt.Fprintf(s, `<rect x="%s" y="%s" width="%s" height="%s" fill="#ffffff"/>`+"\n",
		fmtF(b.X-pad), fmtF(b.Y-pad), fmtF(b.W+2*pad), fmtF(b.H+2*pad))
	for _, p := range punches {
		writeSVGShape(s, p, false, true)
	}
	s.WriteString("</mask>\n")
}

func writeSVGShape(s *strings.Builder, sh Shape, linesLayer bool, asMask bool) {
	var attrs strings.Builder
	if sh.ID != "" && !asMask {
		fmt.Fprintf(&attrs, ` id="%s"`, xmlEsc(sh.ID))
	}
	if asMask {
		attrs.WriteString(` fill="#000000"`)
	} else if linesLayer {
		if sh.Stroke != "" {
			fmt.Fprintf(&attrs, ` stroke="%s"`, xmlEsc(sh.Stroke))
		}
		if sh.StrokeWidth > 0 {
			fmt.Fprintf(&attrs, ` stroke-width="%s"`, fmtF(sh.StrokeWidth))
		}
	} else {
		if sh.Fill != "" {
			fmt.Fprintf(&attrs, ` fill="%s"`, xmlEsc(sh.Fill))
		} else if sh.Stroke != "" && strings.ToLower(sh.Shape) != "text" {
			attrs.WriteString(` fill="none"`)
		}
		if sh.FillRule != "" {
			fmt.Fprintf(&attrs, ` fill-rule="%s"`, xmlEsc(sh.FillRule))
		}
		if sh.Stroke != "" {
			fmt.Fprintf(&attrs, ` stroke="%s"`, xmlEsc(sh.Stroke))
		}
		if sh.StrokeWidth > 0 {
			fmt.Fprintf(&attrs, ` stroke-width="%s"`, fmtF(sh.StrokeWidth))
		}
	}
	if sh.Opacity > 0 && sh.Opacity < 1 {
		fmt.Fprintf(&attrs, ` opacity="%s"`, fmtF(sh.Opacity))
	}

	switch strings.ToLower(strings.TrimSpace(sh.Shape)) {
	case "ellipse":
		rx, ry := sh.RX, sh.RY
		cx, cy := sh.CX, sh.CY
		if sh.W > 0 || sh.H > 0 {
			rx = sh.W / 2
			ry = sh.H / 2
			cx = sh.X + rx
			cy = sh.Y + ry
		}
		fmt.Fprintf(s, `<ellipse cx="%s" cy="%s" rx="%s" ry="%s"%s/>`+"\n", fmtF(cx), fmtF(cy), fmtF(rx), fmtF(ry), attrs.String())
	case "circle":
		r := sh.R
		cx, cy := sh.CX, sh.CY
		if r <= 0 && (sh.W > 0 || sh.H > 0) {
			r = min(sh.W, sh.H) / 2
			cx = sh.X + sh.W/2
			cy = sh.Y + sh.H/2
		}
		fmt.Fprintf(s, `<circle cx="%s" cy="%s" r="%s"%s/>`+"\n", fmtF(cx), fmtF(cy), fmtF(r), attrs.String())
	case "rect":
		extra := ""
		if sh.RX > 0 {
			extra += fmt.Sprintf(` rx="%s"`, fmtF(sh.RX))
		}
		if sh.RY > 0 {
			extra += fmt.Sprintf(` ry="%s"`, fmtF(sh.RY))
		}
		fmt.Fprintf(s, `<rect x="%s" y="%s" width="%s" height="%s"%s%s/>`+"\n", fmtF(sh.X), fmtF(sh.Y), fmtF(sh.W), fmtF(sh.H), extra, attrs.String())
	case "line":
		fmt.Fprintf(s, `<line x1="%s" y1="%s" x2="%s" y2="%s"%s/>`+"\n", fmtF(sh.X1), fmtF(sh.Y1), fmtF(sh.X2), fmtF(sh.Y2), attrs.String())
	case "polygon":
		fmt.Fprintf(s, `<polygon points="%s"%s/>`+"\n", xmlEsc(sh.Points), attrs.String())
	case "polyline":
		fmt.Fprintf(s, `<polyline points="%s"%s/>`+"\n", xmlEsc(sh.Points), attrs.String())
	case "path":
		fmt.Fprintf(s, `<path d="%s"%s/>`+"\n", xmlEsc(sh.D), attrs.String())
	case "text":
		fs := sh.FontSize
		if fs <= 0 {
			fs = 12
		}
		ff := sh.FontFamily
		if ff == "" {
			ff = "Sans"
		}
		fmt.Fprintf(s, `<text x="%s" y="%s" font-family="%s" font-size="%s"%s>%s</text>`+"\n",
			fmtF(sh.X), fmtF(sh.Y), xmlEsc(ff), fmtF(fs), attrs.String(), xmlEsc(sh.Text))
	}
}

// SVGImportResult holds parsed primitives, 3-layer punch objects, and fallback flag.
type SVGImportResult struct {
	ViewBox             Bounds
	Shapes              []Shape
	Objects             []*Object
	Texts               []Shape
	NeedsRasterFallback bool
	FallbackReasons     []string
}

// ParseSVG parses an SVG document (including Google Drawings exports with <g transform>,
// <mask>, fill-rule="evenodd" compound paths, and basic primitives).
func ParseSVG(data []byte) (*SVGImportResult, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	res := &SVGImportResult{ViewBox: Bounds{X: 0, Y: 0, W: 100, H: 100}}

	type styleState struct {
		fill, stroke, fillRule string
		strokeWidth            float64
		opacity                float64
		maskID                 string
		tx, ty, sx, sy         float64
	}
	stack := []styleState{{opacity: 1, sx: 1, sy: 1}}
	cur := func() styleState { return stack[len(stack)-1] }

	masks := map[string][]Shape{}
	inDefs := 0
	curMaskID := ""
	inClipPath := false
	hasClipPath := false
	hasText := false
	reasonSet := map[string]bool{}
	addReason := func(r string) {
		if !reasonSet[r] {
			reasonSet[r] = true
			res.FallbackReasons = append(res.FallbackReasons, r)
			res.NeedsRasterFallback = true
		}
	}

	var curText *Shape
	var textBuf strings.Builder

	getAttr := func(attrs []xml.Attr, name string) string {
		for _, a := range attrs {
			if strings.EqualFold(a.Name.Local, name) {
				return a.Value
			}
		}
		return ""
	}
	parseInlineStyle := func(styleStr string, st *styleState) {
		for _, decl := range strings.Split(styleStr, ";") {
			kv := strings.SplitN(decl, ":", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			switch k {
			case "fill":
				st.fill = v
			case "fill-rule":
				st.fillRule = v
			case "stroke":
				st.stroke = v
			case "stroke-width":
				st.strokeWidth = parseDim(v)
			case "opacity":
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					st.opacity *= f
				}
			}
		}
	}
	mergeStyle := func(base styleState, attrs []xml.Attr) styleState {
		st := base
		if v := getAttr(attrs, "fill"); v != "" {
			st.fill = v
		}
		if v := getAttr(attrs, "fill-rule"); v != "" {
			st.fillRule = v
		}
		if v := getAttr(attrs, "stroke"); v != "" {
			st.stroke = v
		}
		if v := getAttr(attrs, "stroke-width"); v != "" {
			st.strokeWidth = parseDim(v)
		}
		if v := getAttr(attrs, "opacity"); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				st.opacity *= f
			}
		}
		if v := getAttr(attrs, "mask"); v != "" {
			st.maskID = extractURLID(v)
		}
		if v := getAttr(attrs, "clip-path"); v != "" {
			hasClipPath = true
		}
		if v := getAttr(attrs, "style"); v != "" {
			parseInlineStyle(v, &st)
		}
		if tr := getAttr(attrs, "transform"); tr != "" {
			tx, ty, sx, sy, hasRot := parseSimpleTransform(tr)
			if hasRot {
				addReason("transform-rotate-matrix")
			}
			st.tx += tx * st.sx
			st.ty += ty * st.sy
			st.sx *= sx
			st.sy *= sy
		}
		return st
	}

	shapeCounter := 0
	nextID := func(prefix string) string {
		shapeCounter++
		return fmt.Sprintf("%s-%d", prefix, shapeCounter)
	}

	var maskedGroups = map[string]*Object{}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse svg: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			tag := strings.ToLower(el.Name.Local)
			switch tag {
			case "svg":
				if vb := getAttr(el.Attr, "viewBox"); vb != "" {
					nums := tokenizeNumbers(vb)
					if len(nums) == 4 && nums[2] > 0 && nums[3] > 0 {
						res.ViewBox = Bounds{X: nums[0], Y: nums[1], W: nums[2], H: nums[3]}
					}
				} else {
					w := parseDim(getAttr(el.Attr, "width"))
					h := parseDim(getAttr(el.Attr, "height"))
					if w > 0 && h > 0 {
						res.ViewBox = Bounds{X: 0, Y: 0, W: w, H: h}
					}
				}
				stack = append(stack, mergeStyle(cur(), el.Attr))
			case "defs":
				inDefs++
				stack = append(stack, cur())
			case "mask":
				curMaskID = getAttr(el.Attr, "id")
				stack = append(stack, cur())
			case "clippath":
				inClipPath = true
				hasClipPath = true
				stack = append(stack, cur())
			case "filter":
				addReason("filter")
			case "lineargradient", "radialgradient":
				addReason("gradient")
			case "pattern":
				addReason("pattern")
			case "use":
				addReason("use")
			case "image":
				addReason("image")
			case "foreignobject":
				addReason("foreignObject")
			case "style":
				addReason("style")
			case "g":
				st := mergeStyle(cur(), el.Attr)
				stack = append(stack, st)
			case "path", "rect", "ellipse", "circle", "line", "polygon", "polyline":
				st := mergeStyle(cur(), el.Attr)
				if inClipPath {
					stack = append(stack, st)
					continue
				}
				sh := buildShapeFromSVG(tag, el.Attr, st, nextID(tag))
				if curMaskID != "" {
					// Inside <mask>: dark fills (#000 / black) represent punch cutouts.
					if isMaskCutoutColor(sh.Fill) {
						sh.Punch = true
						sh.PunchScope = PunchScopeBottom
						masks[curMaskID] = append(masks[curMaskID], sh)
					}
					stack = append(stack, st)
					continue
				}
				if inDefs > 0 {
					stack = append(stack, st)
					continue
				}
				// Compound evenodd path with multiple M...Z subpaths -> 3-layer punch object.
				if tag == "path" && strings.EqualFold(sh.FillRule, "evenodd") {
					subs := splitSubpaths(sh.D)
					if len(subs) >= 2 {
						obj := compoundSubpathsToObject(sh, subs, res.ViewBox)
						res.Objects = append(res.Objects, obj)
						stack = append(stack, st)
						continue
					}
				}
				if st.maskID != "" {
					obj := maskedGroups[st.maskID]
					if obj == nil {
						obj = &Object{
							ID:     "svg-mask-" + safeID(st.maskID),
							Kind:   "object",
							Name:   "Masked Shape",
							Bounds: res.ViewBox,
						}
						for _, mp := range masks[st.maskID] {
							mpCopy := mp
							mpCopy.Punch = true
							mpCopy.PunchScope = PunchScopeBottom
							obj.Layers.Bottom = append(obj.Layers.Bottom, mpCopy)
						}
						maskedGroups[st.maskID] = obj
						res.Objects = append(res.Objects, obj)
					}
					if sh.Fill != "" && !strings.EqualFold(sh.Fill, "none") {
						bsh := sh
						bsh.Stroke = ""
						bsh.StrokeWidth = 0
						obj.Layers.Bottom = append(obj.Layers.Bottom, bsh)
					}
					if sh.Stroke != "" && !strings.EqualFold(sh.Stroke, "none") && sh.StrokeWidth > 0 {
						lsh := sh
						lsh.Fill = ""
						obj.Layers.Lines = append(obj.Layers.Lines, lsh)
					}
					stack = append(stack, st)
					continue
				}
				res.Shapes = append(res.Shapes, sh)
				stack = append(stack, st)
			case "text":
				hasText = true
				st := mergeStyle(cur(), el.Attr)
				fs := parseDim(getAttr(el.Attr, "font-size"))
				if fs <= 0 {
					fs = 14
				}
				tsh := &Shape{
					ID:         nextID("text"),
					Shape:      "text",
					X:          parseDim(getAttr(el.Attr, "x"))*st.sx + st.tx,
					Y:          parseDim(getAttr(el.Attr, "y"))*st.sy + st.ty,
					FontSize:   fs * max(st.sx, st.sy),
					FontFamily: getAttr(el.Attr, "font-family"),
					Fill:       defaultColor(st.fill, "#1f1b24"),
					Opacity:    st.opacity,
				}
				curText = tsh
				textBuf.Reset()
				stack = append(stack, st)
			case "tspan":
				if curText != nil && textBuf.Len() > 0 {
					textBuf.WriteByte('\n')
				}
				stack = append(stack, mergeStyle(cur(), el.Attr))
			default:
				stack = append(stack, cur())
			}
		case xml.CharData:
			if curText != nil && inDefs == 0 {
				textBuf.Write(el)
			}
		case xml.EndElement:
			tag := strings.ToLower(el.Name.Local)
			if tag == "defs" && inDefs > 0 {
				inDefs--
			}
			if tag == "mask" {
				curMaskID = ""
			}
			if tag == "clippath" {
				inClipPath = false
			}
			if tag == "text" && curText != nil {
				curText.Text = strings.TrimSpace(textBuf.String())
				if curText.Text != "" && inDefs == 0 {
					res.Texts = append(res.Texts, *curText)
				}
				curText = nil
				textBuf.Reset()
			}
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}

	if hasClipPath && hasText {
		addReason("clipPath+text")
	}
	return res, nil
}

// RasterizeSVGFallback renders an SVG into a high-DPI PNG. It prefers host
// high-fidelity SVG renderers (resvg, rsvg-convert, inkscape) when installed;
// otherwise it uses oksvg/rasterx and overlays parsed <text> elements so
// Google Drawings labels are never silently dropped.
func RasterizeSVGFallback(svgData []byte, maxDim int) ([]byte, error) {
	if maxDim <= 0 {
		maxDim = 1600
	}
	if pngBytes, ok := rasterizeWithCLI(svgData, maxDim); ok {
		return pngBytes, nil
	}
	parsed, parseErr := ParseSVG(svgData)
	icon, okErr := oksvg.ReadIconStream(bytes.NewReader(svgData))
	var w, h float64
	if okErr == nil && icon.ViewBox.W > 0 && icon.ViewBox.H > 0 {
		w, h = icon.ViewBox.W, icon.ViewBox.H
	} else if parseErr == nil && parsed.ViewBox.W > 0 && parsed.ViewBox.H > 0 {
		w, h = parsed.ViewBox.W, parsed.ViewBox.H
	} else {
		w, h = 512, 512
	}
	scale := float64(maxDim) / max(w, h)
	iw := max(1, int(math.Round(w*scale)))
	ih := max(1, int(math.Round(h*scale)))
	rgba := image.NewRGBA(image.Rect(0, 0, iw, ih))

	if okErr == nil {
		icon.SetTarget(0, 0, float64(iw), float64(ih))
		icon.Draw(rasterx.NewDasher(iw, ih, rasterx.NewScannerGV(iw, ih, rgba, rgba.Bounds())), 1.0)
	}
	if parseErr == nil {
		// Draw any 3-layer objects and text elements that oksvg skips.
		ox, oy := parsed.ViewBox.X, parsed.ViewBox.Y
		if okErr != nil {
			for _, sh := range parsed.Shapes {
				drawShape(rgba, sh, ox, oy, scale, false)
			}
			for _, obj := range parsed.Objects {
				if sub, err := Render(obj, scale); err == nil {
					for yy := 0; yy < sub.Bounds().Dy(); yy++ {
						for xx := 0; xx < sub.Bounds().Dx(); xx++ {
							rgba.Set(xx+int((obj.Bounds.X-ox)*scale), yy+int((obj.Bounds.Y-oy)*scale), sub.At(xx, yy))
						}
					}
				}
			}
		}
		for _, tsh := range parsed.Texts {
			drawShape(rgba, tsh, ox, oy, scale, false)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func rasterizeWithCLI(svgData []byte, maxDim int) ([]byte, bool) {
	tmpDir, err := os.MkdirTemp("", "dot-svg-*")
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(tmpDir)
	inPath := tmpDir + "/in.svg"
	outPath := tmpDir + "/out.png"
	if err := os.WriteFile(inPath, svgData, 0o600); err != nil {
		return nil, false
	}
	dim := strconv.Itoa(maxDim)
	candidates := []struct {
		bin  string
		args []string
	}{
		{"resvg", []string{"--width", dim, inPath, outPath}},
		{"rsvg-convert", []string{"-w", dim, "-o", outPath, inPath}},
		{"inkscape", []string{inPath, "--export-type=png", "--export-filename=" + outPath, "--export-width=" + dim}},
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c.bin); err != nil {
			continue
		}
		if err := exec.Command(c.bin, c.args...).Run(); err == nil {
			if out, err := os.ReadFile(outPath); err == nil && len(out) > 0 {
				return out, true
			}
		}
	}
	return nil, false
}

func buildShapeFromSVG(tag string, attrs []xml.Attr, st struct {
	fill, stroke, fillRule string
	strokeWidth            float64
	opacity                float64
	maskID                 string
	tx, ty, sx, sy         float64
}, id string) Shape {
	get := func(name string) string {
		for _, a := range attrs {
			if strings.EqualFold(a.Name.Local, name) {
				return a.Value
			}
		}
		return ""
	}
	sh := Shape{
		ID:          id,
		Shape:       tag,
		Fill:        st.fill,
		FillRule:    st.fillRule,
		Stroke:      st.stroke,
		StrokeWidth: st.strokeWidth * max(st.sx, st.sy),
		Opacity:     st.opacity,
	}
	switch tag {
	case "rect":
		sh.X = parseDim(get("x"))*st.sx + st.tx
		sh.Y = parseDim(get("y"))*st.sy + st.ty
		sh.W = parseDim(get("width")) * st.sx
		sh.H = parseDim(get("height")) * st.sy
		sh.RX = parseDim(get("rx")) * st.sx
		sh.RY = parseDim(get("ry")) * st.sy
	case "ellipse":
		sh.CX = parseDim(get("cx"))*st.sx + st.tx
		sh.CY = parseDim(get("cy"))*st.sy + st.ty
		sh.RX = parseDim(get("rx")) * st.sx
		sh.RY = parseDim(get("ry")) * st.sy
		sh.X, sh.Y = sh.CX-sh.RX, sh.CY-sh.RY
		sh.W, sh.H = sh.RX*2, sh.RY*2
	case "circle":
		sh.CX = parseDim(get("cx"))*st.sx + st.tx
		sh.CY = parseDim(get("cy"))*st.sy + st.ty
		sh.R = parseDim(get("r")) * max(st.sx, st.sy)
		sh.X, sh.Y = sh.CX-sh.R, sh.CY-sh.R
		sh.W, sh.H = sh.R*2, sh.R*2
	case "line":
		sh.X1 = parseDim(get("x1"))*st.sx + st.tx
		sh.Y1 = parseDim(get("y1"))*st.sy + st.ty
		sh.X2 = parseDim(get("x2"))*st.sx + st.tx
		sh.Y2 = parseDim(get("y2"))*st.sy + st.ty
	case "polygon", "polyline":
		rawPts := parsePointsList(get("points"))
		var b strings.Builder
		for i, pt := range rawPts {
			if i > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "%s,%s", fmtF(pt[0]*st.sx+st.tx), fmtF(pt[1]*st.sy+st.ty))
		}
		sh.Points = b.String()
	case "path":
		sh.D = get("d")
		if st.tx != 0 || st.ty != 0 || st.sx != 1 || st.sy != 1 {
			sh.D = transformPathD(sh.D, st.tx, st.ty, st.sx, st.sy)
		}
	}
	return sh
}

func splitSubpaths(d string) []string {
	var subs []string
	var cur strings.Builder
	for i := 0; i < len(d); i++ {
		c := d[i]
		if (c == 'M' || c == 'm') && cur.Len() > 0 {
			if s := strings.TrimSpace(cur.String()); s != "" {
				subs = append(subs, s)
			}
			cur.Reset()
		}
		cur.WriteByte(c)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		subs = append(subs, s)
	}
	return subs
}

func compoundSubpathsToObject(sh Shape, subs []string, vb Bounds) *Object {
	obj := &Object{
		ID:     safeID(sh.ID),
		Kind:   "object",
		Name:   "Compound Punch Path",
		Bounds: vb,
	}
	// First subpath forms the base fill; subsequent subpaths act as punch: true holes.
	outer := Shape{
		ID:       sh.ID + "-outer",
		Shape:    "path",
		D:        subs[0],
		Fill:     defaultColor(sh.Fill, "#6b4c9a"),
		FillRule: "evenodd",
		Opacity:  sh.Opacity,
	}
	obj.Layers.Bottom = append(obj.Layers.Bottom, outer)
	if sh.Stroke != "" && !strings.EqualFold(sh.Stroke, "none") && sh.StrokeWidth > 0 {
		obj.Layers.Lines = append(obj.Layers.Lines, Shape{
			ID:          sh.ID + "-outer-stroke",
			Shape:       "path",
			D:           subs[0],
			Stroke:      sh.Stroke,
			StrokeWidth: sh.StrokeWidth,
		})
	}
	for i, sub := range subs[1:] {
		obj.Layers.Bottom = append(obj.Layers.Bottom, Shape{
			ID:         fmt.Sprintf("%s-hole-%d", sh.ID, i+1),
			Shape:      "path",
			D:          sub,
			Punch:      true,
			PunchScope: PunchScopeBottom,
		})
		if sh.Stroke != "" && !strings.EqualFold(sh.Stroke, "none") && sh.StrokeWidth > 0 {
			obj.Layers.Lines = append(obj.Layers.Lines, Shape{
				ID:          fmt.Sprintf("%s-hole-stroke-%d", sh.ID, i+1),
				Shape:       "path",
				D:           sub,
				Stroke:      sh.Stroke,
				StrokeWidth: sh.StrokeWidth,
			})
		}
	}
	return obj
}

func parseSimpleTransform(tr string) (tx, ty, sx, sy float64, hasRot bool) {
	sx, sy = 1, 1
	s := strings.TrimSpace(tr)
	for len(s) > 0 {
		open := strings.IndexByte(s, '(')
		closeIdx := strings.IndexByte(s, ')')
		if open < 0 || closeIdx < open {
			break
		}
		fn := strings.ToLower(strings.TrimSpace(s[:open]))
		nums := tokenizeNumbers(s[open+1 : closeIdx])
		switch fn {
		case "translate":
			if len(nums) >= 1 {
				tx += nums[0]
			}
			if len(nums) >= 2 {
				ty += nums[1]
			}
		case "scale":
			if len(nums) >= 1 {
				sx *= nums[0]
				if len(nums) >= 2 {
					sy *= nums[1]
				} else {
					sy *= nums[0]
				}
			}
		case "matrix":
			if len(nums) == 6 {
				if math.Abs(nums[1]) > 1e-4 || math.Abs(nums[2]) > 1e-4 {
					hasRot = true
				}
				sx *= nums[0]
				sy *= nums[3]
				tx += nums[4]
				ty += nums[5]
			}
		case "rotate", "skewx", "skewy":
			hasRot = true
		}
		s = strings.TrimSpace(s[closeIdx+1:])
	}
	return tx, ty, sx, sy, hasRot
}

func transformPathD(d string, tx, ty, sx, sy float64) string {
	toks := tokenizePathD(d)
	var b strings.Builder
	var cmd byte
	i := 0
	writePt := func(x, y float64, rel bool) {
		if rel {
			fmt.Fprintf(&b, " %s %s", fmtF(x*sx), fmtF(y*sy))
		} else {
			fmt.Fprintf(&b, " %s %s", fmtF(x*sx+tx), fmtF(y*sy+ty))
		}
	}
	for i < len(toks) {
		if toks[i].cmd != 0 {
			cmd = toks[i].cmd
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte(cmd)
			i++
			continue
		}
		switch cmd {
		case 'M', 'L', 'T':
			if i+1 >= len(toks) {
				return b.String()
			}
			writePt(toks[i].num, toks[i+1].num, false)
			i += 2
		case 'm', 'l', 't':
			if i+1 >= len(toks) {
				return b.String()
			}
			writePt(toks[i].num, toks[i+1].num, true)
			i += 2
		case 'H':
			fmt.Fprintf(&b, " %s", fmtF(toks[i].num*sx+tx))
			i++
		case 'h':
			fmt.Fprintf(&b, " %s", fmtF(toks[i].num*sx))
			i++
		case 'V':
			fmt.Fprintf(&b, " %s", fmtF(toks[i].num*sy+ty))
			i++
		case 'v':
			fmt.Fprintf(&b, " %s", fmtF(toks[i].num*sy))
			i++
		case 'C', 'c':
			if i+5 >= len(toks) {
				return b.String()
			}
			rel := cmd == 'c'
			writePt(toks[i].num, toks[i+1].num, rel)
			writePt(toks[i+2].num, toks[i+3].num, rel)
			writePt(toks[i+4].num, toks[i+5].num, rel)
			i += 6
		case 'S', 's', 'Q', 'q':
			if i+3 >= len(toks) {
				return b.String()
			}
			rel := cmd == 's' || cmd == 'q'
			writePt(toks[i].num, toks[i+1].num, rel)
			writePt(toks[i+2].num, toks[i+3].num, rel)
			i += 4
		default:
			fmt.Fprintf(&b, " %s", fmtF(toks[i].num))
			i++
		}
	}
	return b.String()
}

func isMaskCutoutColor(raw string) bool {
	c, ok := parseSVGColor(raw)
	if !ok {
		return false
	}
	// Black / dark colors in SVG <mask> punch out pixels.
	return c.A > 0 && (int(c.R)+int(c.G)+int(c.B))/3 < 128
}

func extractURLID(s string) string {
	idx := strings.Index(s, "#")
	if idx < 0 {
		return ""
	}
	rest := s[idx+1:]
	if end := strings.IndexAny(rest, ")\"' "); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}

func parseDim(s string) float64 {
	s = strings.TrimSpace(s)
	for _, suf := range []string{"px", "pt", "mm", "cm", "in"} {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSuffix(s, suf)
			break
		}
	}
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func defaultColor(c, fallback string) string {
	if strings.TrimSpace(c) == "" {
		return fallback
	}
	return c
}

func fmtF(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
