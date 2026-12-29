package object3l

import (
	"image/color"
	"strings"
	"testing"

	"gioui.org/f32"

	"dot/internal/document"
)

const glyphOYAML = `id: "20261228-1504_glyph-o"
kind: "object"
name: "Glyph O"
tags: ["stencil", "glyph"]
bounds: { x: 0, y: 0, w: 100, h: 120 }
locked: false
custom_note: "keep-unknown-key"

layers:
  bottom:
    - id: "o-body"
      shape: "ellipse"
      x: 0
      y: 0
      w: 100
      h: 120
      fill: "#6b4c9a"
    - id: "o-counter"
      shape: "ellipse"
      x: 28
      y: 26
      w: 44
      h: 68
      punch: true
      punchScope: "bottom"
  lines:
    - id: "o-outer-stroke"
      shape: "ellipse"
      x: 0
      y: 0
      w: 100
      h: 120
      stroke: "#1f1b24"
      strokeWidth: 4
    - id: "o-inner-stroke"
      shape: "ellipse"
      x: 28
      y: 26
      w: 44
      h: 68
      stroke: "#1f1b24"
      strokeWidth: 4
  top:
    - id: "o-highlight"
      shape: "path"
      d: "M 18 32 Q 28 14 48 14"
      stroke: "#ffffff"
      strokeWidth: 3
      opacity: 0.45
`

func TestGlyphOYAMLRoundTrip(t *testing.T) {
	obj, err := ParseYAML([]byte(glyphOYAML))
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}
	if obj.ID != "20261228-1504_glyph-o" || obj.Name != "Glyph O" || len(obj.Layers.Bottom) != 2 || len(obj.Layers.Lines) != 2 || len(obj.Layers.Top) != 1 {
		t.Fatalf("unexpected parsed Glyph O: %+v", obj)
	}
	if !obj.Layers.Bottom[1].Punch || obj.Layers.Bottom[1].EffectivePunchScope() != PunchScopeBottom {
		t.Fatalf("expected punch: true bottom scope, got %+v", obj.Layers.Bottom[1])
	}
	out, err := obj.MarshalYAML()
	if err != nil {
		t.Fatalf("MarshalYAML failed: %v", err)
	}
	if !strings.Contains(string(out), "custom_note") || !strings.Contains(string(out), "keep-unknown-key") {
		t.Errorf("MarshalYAML dropped unknown key:\n%s", string(out))
	}
}

func TestRenderDestinationOutTransparency(t *testing.T) {
	obj, err := ParseYAML([]byte(glyphOYAML))
	if err != nil {
		t.Fatal(err)
	}
	img, err := Render(obj, 1.0)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	pad := int(strokePad(obj))
	// Center of counter hole (50, 60) must be completely transparent (alpha == 0).
	hole := img.RGBAAt(50+pad, 60+pad)
	if hole.A != 0 {
		t.Errorf("expected transparent punch hole at center (alpha=0), got %+v", hole)
	}
	// Body ring at (14, 60) must be opaque purple (#6b4c9a).
	ring := img.RGBAAt(14+pad, 60+pad)
	if ring.A < 250 || ring.R < 90 || ring.B < 140 {
		t.Errorf("expected filled purple body ring at (14,60), got %+v", ring)
	}
}

func TestExportSVGMasks(t *testing.T) {
	obj, err := ParseYAML([]byte(glyphOYAML))
	if err != nil {
		t.Fatal(err)
	}
	svg := ExportSVG(obj)
	checks := []string{
		`<mask id="mask-20261228-1504_glyph-o">`,
		`fill="#ffffff"`,
		`fill="#000000"`,
		`<g data-layer="bottom" mask="url(#mask-20261228-1504_glyph-o)">`,
		`<g data-layer="lines" fill="none">`,
		`<g data-layer="top">`,
	}
	for _, want := range checks {
		if !strings.Contains(svg, want) {
			t.Errorf("ExportSVG missing %q in:\n%s", want, svg)
		}
	}
}

func TestParseSVGCompoundEvenOddAndFallback(t *testing.T) {
	// Google Drawings style compound evenodd path.
	compoundSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200">
	  <g transform="translate(10 10)">
	    <path fill="#6b4c9a" fill-rule="evenodd" stroke="#1f1b24" stroke-width="2"
	      d="M 10 10 L 110 10 L 110 110 L 10 110 Z M 30 30 L 90 30 L 90 90 L 30 90 Z"/>
	  </g>
	</svg>`
	res, err := ParseSVG([]byte(compoundSVG))
	if err != nil {
		t.Fatalf("ParseSVG compound failed: %v", err)
	}
	if len(res.Objects) != 1 || !res.Objects[0].HasActivePunch() {
		t.Fatalf("expected 1 3-layer punch object from compound evenodd path, got %+v", res.Objects)
	}

	// Complex SVG with gradient + text must flag high-fidelity fallback.
	complexSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 200">
	  <defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/></linearGradient></defs>
	  <rect x="0" y="0" width="300" height="200" fill="url(#g)"/>
	  <text x="20" y="40" font-size="20">Hello Google Drawings</text>
	</svg>`
	res2, err := ParseSVG([]byte(complexSVG))
	if err != nil {
		t.Fatalf("ParseSVG complex failed: %v", err)
	}
	if !res2.NeedsRasterFallback {
		t.Fatalf("expected NeedsRasterFallback=true for gradient SVG")
	}
	if len(res2.Texts) != 1 || res2.Texts[0].Text != "Hello Google Drawings" {
		t.Fatalf("expected parsed <text>, got %+v", res2.Texts)
	}
	pngBytes, err := RasterizeSVGFallback([]byte(complexSVG), 300)
	if err != nil || len(pngBytes) < 100 {
		t.Fatalf("RasterizeSVGFallback failed: len=%d err=%v", len(pngBytes), err)
	}
}

func TestFromItemsPunchOutAndToggle(t *testing.T) {
	outer := &document.Stroke{
		Shape:  "Rectangle",
		Color:  color.NRGBA{0x1f, 0x1b, 0x24, 0xff},
		Fill:   color.NRGBA{0x6b, 0x4c, 0x9a, 0xff},
		Width:  3,
		Points: []f32.Point{f32.Pt(0, 0), f32.Pt(100, 0), f32.Pt(100, 100), f32.Pt(0, 100), f32.Pt(0, 0)},
	}
	inner := &document.Stroke{
		Shape:  "Ellipse",
		Color:  color.NRGBA{0x1f, 0x1b, 0x24, 0xff},
		Fill:   color.NRGBA{0xff, 0xff, 0xff, 0xff},
		Width:  3,
		Points: []f32.Point{f32.Pt(30, 30), f32.Pt(70, 30), f32.Pt(70, 70), f32.Pt(30, 70), f32.Pt(30, 30)},
	}
	obj, rect, err := FromItemsPunchOut([]document.Item{outer, inner})
	if err != nil {
		t.Fatalf("FromItemsPunchOut failed: %v", err)
	}
	if !obj.HasActivePunch() {
		t.Fatalf("expected active punch on created 3-layer object")
	}
	el, err := NewElement(obj, rect)
	if err != nil {
		t.Fatalf("NewElement failed: %v", err)
	}
	parsed, ok := FromElement(el)
	if !ok || !parsed.HasActivePunch() {
		t.Fatalf("FromElement round-trip failed")
	}
	toggledOff, active := TogglePunchOnObject(parsed)
	if active || toggledOff.HasActivePunch() {
		t.Fatalf("expected punch toggled off non-destructively")
	}
	toggledOn, active2 := TogglePunchOnObject(toggledOff)
	if !active2 || !toggledOn.HasActivePunch() {
		t.Fatalf("expected punch toggled back on")
	}
}

func TestParseExcalidrawLib(t *testing.T) {
	v2 := `{
	  "type": "excalidrawlib",
	  "version": 2,
	  "libraryItems": [
	    {
	      "id": "box1",
	      "name": "Callout Box",
	      "elements": [
	        {"id": "r1", "type": "rectangle", "x": 10, "y": 20, "width": 120, "height": 60, "strokeColor": "#000", "backgroundColor": "#e6e6fa", "strokeWidth": 2, "opacity": 100},
	        {"id": "t1", "type": "text", "x": 20, "y": 35, "width": 80, "height": 20, "text": "Hi", "fontSize": 16, "strokeColor": "#000"}
	      ]
	    },
	    {
	      "id": "oval1",
	      "name": "Node",
	      "elements": [
	        {"id": "e1", "type": "ellipse", "x": 0, "y": 0, "width": 80, "height": 80, "strokeColor": "#222", "backgroundColor": "#fff", "strokeWidth": 2, "opacity": 100}
	      ]
	    }
	  ]
	}`
	objs, err := ParseExcalidrawLib([]byte(v2))
	if err != nil {
		t.Fatalf("ParseExcalidrawLib v2 failed: %v", err)
	}
	if len(objs) != 2 || objs[0].Name != "Callout Box" || objs[1].Name != "Node" {
		t.Fatalf("unexpected v2 objects: %+v", objs)
	}
	if objs[0].Kind != "stencil" || len(objs[0].Layers.Top) != 1 {
		t.Fatalf("expected stencil with text in top layer, got %+v", objs[0])
	}

	v1 := `{"type":"excalidrawlib","version":1,"library":[[{"type":"rectangle","x":0,"y":0,"width":50,"height":50,"strokeColor":"#000"}]]}`
	objsV1, err := ParseExcalidrawLib([]byte(v1))
	if err != nil || len(objsV1) != 1 {
		t.Fatalf("ParseExcalidrawLib v1 failed: objs=%d err=%v", len(objsV1), err)
	}
}
