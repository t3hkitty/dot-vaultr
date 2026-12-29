package object3l

import (
	"encoding/json"
	"fmt"
	"strings"
)

type excalidrawLib struct {
	Type         string                `json:"type"`
	Version      int                   `json:"version"`
	LibraryItems []excalidrawLibItem   `json:"libraryItems"`
	Library      [][]excalidrawElement `json:"library"` // v1 format
}

type excalidrawLibItem struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Elements []excalidrawElement `json:"elements"`
}

type excalidrawElement struct {
	ID              string      `json:"id"`
	Type            string      `json:"type"`
	X               float64     `json:"x"`
	Y               float64     `json:"y"`
	Width           float64     `json:"width"`
	Height          float64     `json:"height"`
	StrokeColor     string      `json:"strokeColor"`
	BackgroundColor string      `json:"backgroundColor"`
	StrokeWidth     float64     `json:"strokeWidth"`
	Opacity         float64     `json:"opacity"` // 0–100 in Excalidraw
	Points          [][]float64 `json:"points"`
	Text            string      `json:"text"`
	FontSize        float64     `json:"fontSize"`
}

// ParseExcalidrawLib splits an .excalidrawlib JSON document (v1 or v2) into
// individual 3-layer stencil Objects (one object per library entry).
func ParseExcalidrawLib(data []byte) ([]*Object, error) {
	var lib excalidrawLib
	if err := json.Unmarshal(data, &lib); err != nil {
		return nil, fmt.Errorf("parse excalidrawlib: %w", err)
	}
	var items []excalidrawLibItem
	if len(lib.LibraryItems) > 0 {
		items = lib.LibraryItems
	} else {
		for i, els := range lib.Library {
			items = append(items, excalidrawLibItem{
				ID:       fmt.Sprintf("excalidraw-item-%d", i+1),
				Name:     fmt.Sprintf("Stencil %d", i+1),
				Elements: els,
			})
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("excalidrawlib contains no library items")
	}

	var out []*Object
	for i, it := range items {
		if len(it.Elements) == 0 {
			continue
		}
		minX, minY := 1e18, 1e18
		maxX, maxY := -1e18, -1e18
		expand := func(x, y float64) {
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
		for _, el := range it.Elements {
			expand(el.X, el.Y)
			expand(el.X+el.Width, el.Y+el.Height)
			for _, pt := range el.Points {
				if len(pt) >= 2 {
					expand(el.X+pt[0], el.Y+pt[1])
				}
			}
		}
		if maxX <= minX {
			maxX = minX + 100
		}
		if maxY <= minY {
			maxY = minY + 100
		}

		name := strings.TrimSpace(it.Name)
		if name == "" {
			name = fmt.Sprintf("Stencil %d", i+1)
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = fmt.Sprintf("stencil-%d", i+1)
		}
		obj := &Object{
			ID:   safeID(id),
			Kind: "stencil",
			Name: name,
			Tags: []string{"stencil", "excalidraw"},
			Bounds: Bounds{
				X: 0,
				Y: 0,
				W: maxX - minX,
				H: maxY - minY,
			},
		}
		for j, el := range it.Elements {
			op := 1.0
			if el.Opacity > 0 && el.Opacity < 100 {
				op = el.Opacity / 100.0
			}
			fill := ""
			if el.BackgroundColor != "" && !strings.EqualFold(el.BackgroundColor, "transparent") {
				fill = el.BackgroundColor
			}
			stroke := el.StrokeColor
			if stroke == "" {
				stroke = "#1f1b24"
			}
			sw := el.StrokeWidth
			if sw <= 0 {
				sw = 2
			}
			sid := fmt.Sprintf("el-%d", j+1)
			x := el.X - minX
			y := el.Y - minY
			switch el.Type {
			case "rectangle":
				if fill != "" {
					obj.Layers.Bottom = append(obj.Layers.Bottom, Shape{ID: sid + "-fill", Shape: "rect", X: x, Y: y, W: el.Width, H: el.Height, Fill: fill, Opacity: op})
				}
				obj.Layers.Lines = append(obj.Layers.Lines, Shape{ID: sid, Shape: "rect", X: x, Y: y, W: el.Width, H: el.Height, Stroke: stroke, StrokeWidth: sw, Opacity: op})
			case "ellipse":
				if fill != "" {
					obj.Layers.Bottom = append(obj.Layers.Bottom, Shape{ID: sid + "-fill", Shape: "ellipse", X: x, Y: y, W: el.Width, H: el.Height, Fill: fill, Opacity: op})
				}
				obj.Layers.Lines = append(obj.Layers.Lines, Shape{ID: sid, Shape: "ellipse", X: x, Y: y, W: el.Width, H: el.Height, Stroke: stroke, StrokeWidth: sw, Opacity: op})
			case "diamond":
				pts := fmt.Sprintf("%s,%s %s,%s %s,%s %s,%s",
					fmtF(x+el.Width/2), fmtF(y),
					fmtF(x+el.Width), fmtF(y+el.Height/2),
					fmtF(x+el.Width/2), fmtF(y+el.Height),
					fmtF(x), fmtF(y+el.Height/2))
				if fill != "" {
					obj.Layers.Bottom = append(obj.Layers.Bottom, Shape{ID: sid + "-fill", Shape: "polygon", Points: pts, Fill: fill, Opacity: op})
				}
				obj.Layers.Lines = append(obj.Layers.Lines, Shape{ID: sid, Shape: "polygon", Points: pts, Stroke: stroke, StrokeWidth: sw, Opacity: op})
			case "line", "arrow", "freedraw":
				if len(el.Points) >= 2 {
					var b strings.Builder
					for k, pt := range el.Points {
						if len(pt) < 2 {
							continue
						}
						if k > 0 {
							b.WriteByte(' ')
						}
						fmt.Fprintf(&b, "%s,%s", fmtF(x+pt[0]), fmtF(y+pt[1]))
					}
					obj.Layers.Lines = append(obj.Layers.Lines, Shape{ID: sid, Shape: "polyline", Points: b.String(), Stroke: stroke, StrokeWidth: sw, Opacity: op})
				}
			case "text":
				fs := el.FontSize
				if fs <= 0 {
					fs = 14
				}
				obj.Layers.Top = append(obj.Layers.Top, Shape{ID: sid, Shape: "text", X: x, Y: y + fs, Text: el.Text, FontSize: fs, Fill: stroke, Opacity: op})
			}
		}
		out = append(out, obj)
	}
	return out, nil
}
