// Package object3l implements the Three-Layer Punch-Out Object model
// (bottom / lines / top + non-destructive punch: true) defined in
// docs/ANYMD_SPEC.md Section 5, plus SVG export/import and Excalidraw library splitting.
package object3l

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// PunchScope constants control which layers a punch: true shape cuts out.
const (
	PunchScopeBottom = "bottom"
	PunchScopeAll    = "all"
)

// Bounds describes an object's local coordinate box.
type Bounds struct {
	X float64 `yaml:"x" json:"x"`
	Y float64 `yaml:"y" json:"y"`
	W float64 `yaml:"w" json:"w"`
	H float64 `yaml:"h" json:"h"`
}

// Shape describes one primitive inside bottom, lines, or top.
type Shape struct {
	ID          string  `yaml:"id,omitempty" json:"id,omitempty"`
	Shape       string  `yaml:"shape" json:"shape"` // "ellipse" | "rect" | "circle" | "line" | "polygon" | "polyline" | "path" | "text"
	X           float64 `yaml:"x,omitempty" json:"x,omitempty"`
	Y           float64 `yaml:"y,omitempty" json:"y,omitempty"`
	W           float64 `yaml:"w,omitempty" json:"w,omitempty"`
	H           float64 `yaml:"h,omitempty" json:"h,omitempty"`
	RX          float64 `yaml:"rx,omitempty" json:"rx,omitempty"`
	RY          float64 `yaml:"ry,omitempty" json:"ry,omitempty"`
	CX          float64 `yaml:"cx,omitempty" json:"cx,omitempty"`
	CY          float64 `yaml:"cy,omitempty" json:"cy,omitempty"`
	R           float64 `yaml:"r,omitempty" json:"r,omitempty"`
	X1          float64 `yaml:"x1,omitempty" json:"x1,omitempty"`
	Y1          float64 `yaml:"y1,omitempty" json:"y1,omitempty"`
	X2          float64 `yaml:"x2,omitempty" json:"x2,omitempty"`
	Y2          float64 `yaml:"y2,omitempty" json:"y2,omitempty"`
	Points      string  `yaml:"points,omitempty" json:"points,omitempty"`
	D           string  `yaml:"d,omitempty" json:"d,omitempty"`
	Text        string  `yaml:"text,omitempty" json:"text,omitempty"`
	FontSize    float64 `yaml:"fontSize,omitempty" json:"fontSize,omitempty"`
	FontFamily  string  `yaml:"fontFamily,omitempty" json:"fontFamily,omitempty"`
	Fill        string  `yaml:"fill,omitempty" json:"fill,omitempty"`
	FillRule    string  `yaml:"fillRule,omitempty" json:"fillRule,omitempty"` // "evenodd" | "nonzero"
	Stroke      string  `yaml:"stroke,omitempty" json:"stroke,omitempty"`
	StrokeWidth float64 `yaml:"strokeWidth,omitempty" json:"strokeWidth,omitempty"`
	Opacity     float64 `yaml:"opacity,omitempty" json:"opacity,omitempty"` // 0 means 1.0 (opaque)
	Punch       bool    `yaml:"punch,omitempty" json:"punch,omitempty"`
	PunchScope  string  `yaml:"punchScope,omitempty" json:"punchScope,omitempty"` // "bottom" (default) | "all"
	// PunchDisabled records a toggled-off punch so toggling Punch Out is strictly non-destructive.
	PunchDisabled bool `yaml:"punchDisabled,omitempty" json:"punchDisabled,omitempty"`
}

// EffectivePunchScope returns "bottom" (default) or "all".
func (s Shape) EffectivePunchScope() string {
	if strings.EqualFold(strings.TrimSpace(s.PunchScope), PunchScopeAll) {
		return PunchScopeAll
	}
	return PunchScopeBottom
}

// Layers holds the three ordered rendering layers.
type Layers struct {
	Bottom []Shape `yaml:"bottom,omitempty" json:"bottom,omitempty"`
	Lines  []Shape `yaml:"lines,omitempty" json:"lines,omitempty"`
	Top    []Shape `yaml:"top,omitempty" json:"top,omitempty"`
}

// Object is a 3-layer punch-out vector object/stencil stored in YAML or inkObject3L JSON.
type Object struct {
	ID     string   `yaml:"id" json:"id"`
	Kind   string   `yaml:"kind,omitempty" json:"kind,omitempty"` // "object" | "stencil"
	Name   string   `yaml:"name,omitempty" json:"name,omitempty"`
	Tags   []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Bounds Bounds   `yaml:"bounds" json:"bounds"`
	Locked bool     `yaml:"locked,omitempty" json:"locked,omitempty"`
	Layers Layers   `yaml:"layers" json:"layers"`

	// raw preserves unknown top-level YAML keys on lossless round-trips.
	raw *yaml.Node
}

// Clone returns a deep copy of o.
func (o *Object) Clone() *Object {
	if o == nil {
		return nil
	}
	cp := *o
	cp.Tags = append([]string(nil), o.Tags...)
	cp.Layers.Bottom = append([]Shape(nil), o.Layers.Bottom...)
	cp.Layers.Lines = append([]Shape(nil), o.Layers.Lines...)
	cp.Layers.Top = append([]Shape(nil), o.Layers.Top...)
	cp.raw = nil
	return &cp
}

// HasActivePunch reports whether any shape currently has punch: true.
func (o *Object) HasActivePunch() bool {
	if o == nil {
		return false
	}
	for _, list := range [][]Shape{o.Layers.Bottom, o.Layers.Lines, o.Layers.Top} {
		for _, s := range list {
			if s.Punch {
				return true
			}
		}
	}
	return false
}

// NormalizeBounds ensures Bounds has positive width and height.
func (o *Object) NormalizeBounds() Bounds {
	b := o.Bounds
	if b.W > 0 && b.H > 0 {
		return b
	}
	return Bounds{X: b.X, Y: b.Y, W: max(b.W, 100), H: max(b.H, 100)}
}

// ParseYAML decodes a 3-layer object YAML document while preserving unknown keys.
func ParseYAML(data []byte) (*Object, error) {
	var obj Object
	if err := yaml.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse object3l yaml: %w", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err == nil && doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
		obj.raw = &doc
	}
	return &obj, nil
}

// LoadYAML reads and parses a 3-layer object YAML file from disk.
func LoadYAML(path string) (*Object, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseYAML(data)
}

// MarshalYAML encodes o as YAML while preserving any unknown top-level keys from ParseYAML.
func (o *Object) MarshalYAML() ([]byte, error) {
	// Re-encode known struct fields into a fresh node map, then merge into raw if present.
	knownBytes, err := yaml.Marshal(o)
	if err != nil {
		return nil, err
	}
	if o.raw == nil || o.raw.Kind != yaml.DocumentNode || len(o.raw.Content) == 0 || o.raw.Content[0].Kind != yaml.MappingNode {
		return knownBytes, nil
	}
	var knownDoc yaml.Node
	if err := yaml.Unmarshal(knownBytes, &knownDoc); err != nil || len(knownDoc.Content) == 0 {
		return knownBytes, nil
	}
	dst := o.raw.Content[0]
	src := knownDoc.Content[0]
	for i := 0; i+1 < len(src.Content); i += 2 {
		kNode, vNode := src.Content[i], src.Content[i+1]
		replaced := false
		for j := 0; j+1 < len(dst.Content); j += 2 {
			if dst.Content[j].Value == kNode.Value {
				dst.Content[j+1] = vNode
				replaced = true
				break
			}
		}
		if !replaced {
			dst.Content = append(dst.Content, kNode, vNode)
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(o.raw); err != nil {
		enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteYAML writes o atomically to path.
func WriteYAML(path string, o *Object) error {
	data, err := o.MarshalYAML()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".object3l-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// ParseJSON decodes a compact JSON representation (used for inkObject3L attributes).
func ParseJSON(s string) (*Object, error) {
	var obj Object
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

// EncodeJSON encodes o as compact JSON (for inkObject3L attributes).
func (o *Object) EncodeJSON() (string, error) {
	b, err := json.Marshal(o)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func safeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "obj"
	}
	return out
}
