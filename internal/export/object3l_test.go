package export

import (
	"strings"
	"testing"

	"gioui.org/f32"

	"dot/internal/document"
	"dot/internal/object3l"
)

func TestItemsSVGEmitsMaskForPunchObject(t *testing.T) {
	obj := &object3l.Object{
		ID:     "glyph-o",
		Kind:   "object",
		Name:   "Glyph O",
		Bounds: object3l.Bounds{X: 0, Y: 0, W: 100, H: 120},
		Layers: object3l.Layers{
			Bottom: []object3l.Shape{
				{ID: "o-body", Shape: "ellipse", X: 0, Y: 0, W: 100, H: 120, Fill: "#6b4c9a"},
				{ID: "o-counter", Shape: "ellipse", X: 28, Y: 26, W: 44, H: 68, Punch: true, PunchScope: object3l.PunchScopeBottom},
			},
			Lines: []object3l.Shape{
				{ID: "o-outer-stroke", Shape: "ellipse", X: 0, Y: 0, W: 100, H: 120, Stroke: "#1f1b24", StrokeWidth: 4},
				{ID: "o-inner-stroke", Shape: "ellipse", X: 28, Y: 26, W: 44, H: 68, Stroke: "#1f1b24", StrokeWidth: 4},
			},
			Top: []object3l.Shape{
				{ID: "o-highlight", Shape: "path", D: "M 18 32 Q 28 14 48 14", Stroke: "#ffffff", StrokeWidth: 3, Opacity: 0.45},
			},
		},
	}
	el, err := object3l.NewElement(obj, document.Rect{Min: f32.Pt(10, 20), Max: f32.Pt(110, 140)})
	if err != nil {
		t.Fatalf("NewElement failed: %v", err)
	}
	svgBytes, err := ItemsSVG([]document.Item{el})
	if err != nil {
		t.Fatalf("ItemsSVG failed: %v", err)
	}
	svg := string(svgBytes)
	for _, want := range []string{
		`<mask id="mask-glyph-o">`,
		`fill="#ffffff"`,
		`fill="#000000"`,
		`<g data-layer="bottom" mask="url(#mask-glyph-o)">`,
		`<g data-layer="lines" fill="none">`,
		`<g data-layer="top">`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("ItemsSVG output missing %q:\n%s", want, svg)
		}
	}
}
