// Package anymd implements lossless AnyMD YAML sidecar read/write and
// _taxonomy.yaml dynamic category, tag implication, and sub-tab evaluation
// per docs/ANYMD_SPEC.md v1.0.0.
package anymd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Sidecar represents a Leaf's paired .yaml sidecar metadata while preserving
// all unknown YAML keys, nested structures, and comments on round-trips.
type Sidecar struct {
	ID       string
	Title    string
	Created  string
	Updated  string
	Category string
	Journal  string
	Tags     []string
	Kind     string // "leaf" | "object" | "stencil" | "journal-meta"
	Source   string
	Assets   []string
	Status   string // "inbox" | "active" | "archived"

	// raw retains the parsed yaml.DocumentNode (whose Content[0] is the root MappingNode)
	// so unknown keys and ordering survive round-trips losslessly.
	raw *yaml.Node
}

// SidecarPath returns the paired .yaml sidecar path for a given leaf file path
// by replacing its extension with ".yaml" (exact base filename match).
func SidecarPath(leafPath string) string {
	ext := filepath.Ext(leafPath)
	return strings.TrimSuffix(leafPath, ext) + ".yaml"
}

// NewSidecar initializes a Sidecar with sane defaults and an empty YAML mapping AST.
func NewSidecar(id, title, category, kind string) *Sidecar {
	if kind == "" {
		kind = "leaf"
	}
	return &Sidecar{
		ID:       id,
		Title:    title,
		Category: category,
		Tags:     []string{},
		Kind:     kind,
		Assets:   []string{},
		Status:   "active",
		raw: &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		},
	}
}

// ParseSidecar decodes YAML bytes into a Sidecar without losing unknown keys.
func ParseSidecar(data []byte) (*Sidecar, error) {
	s := &Sidecar{
		raw: &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		},
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return s, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse sidecar yaml: %w", err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return s, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("parse sidecar yaml: root node must be a mapping, got kind %d", root.Kind)
	}
	s.raw = &doc
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i].Value
		v := root.Content[i+1]
		switch k {
		case "id":
			s.ID = scalarString(v)
		case "title":
			s.Title = scalarString(v)
		case "created":
			s.Created = scalarString(v)
		case "updated":
			s.Updated = scalarString(v)
		case "category":
			s.Category = scalarString(v)
		case "journal":
			s.Journal = scalarString(v)
		case "tags":
			s.Tags = nodeStringSlice(v)
		case "kind":
			s.Kind = scalarString(v)
		case "source":
			s.Source = scalarString(v)
		case "assets":
			s.Assets = nodeStringSlice(v)
		case "status":
			s.Status = scalarString(v)
		}
	}
	return s, nil
}

// LoadSidecar reads and parses a sidecar .yaml file from disk.
func LoadSidecar(path string) (*Sidecar, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSidecar(data)
}

// MarshalYAMLBytes updates known fields in-place inside s.raw and serializes
// the YAML document without removing or modifying unknown keys.
// Raw Tags are written verbatim; expanded effective tags are never written here.
func (s *Sidecar) MarshalYAMLBytes() ([]byte, error) {
	if s.raw == nil || s.raw.Kind != yaml.DocumentNode || len(s.raw.Content) == 0 || s.raw.Content[0].Kind != yaml.MappingNode {
		s.raw = &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	}
	root := s.raw.Content[0]

	setString := func(key, val string, omitIfEmpty bool) {
		if omitIfEmpty && val == "" && !hasMapKey(root, key) {
			return
		}
		setMapScalar(root, key, val)
	}
	setSlice := func(key string, vals []string) {
		setMapStringSlice(root, key, vals)
	}

	setString("id", s.ID, false)
	setString("title", s.Title, false)
	setString("created", s.Created, true)
	setString("updated", s.Updated, true)
	setString("category", s.Category, true)
	setString("journal", s.Journal, true)
	setSlice("tags", s.Tags)
	setString("kind", s.Kind, false)
	setString("source", s.Source, false)
	setSlice("assets", s.Assets)
	setString("status", s.Status, false)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(s.raw); err != nil {
		enc.Close()
		return nil, fmt.Errorf("encode sidecar yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close sidecar yaml encoder: %w", err)
	}
	return buf.Bytes(), nil
}

// WriteSidecar atomically writes s as YAML to path using a temp file in the
// same directory followed by os.Rename.
func WriteSidecar(path string, s *Sidecar) error {
	data, err := s.MarshalYAMLBytes()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sidecar-*.tmp")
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

// RawNode returns the underlying yaml.DocumentNode for callers that need
// to inspect or preserve custom extension fields without losing AST fidelity.
func (s *Sidecar) RawNode() *yaml.Node { return s.raw }

func scalarString(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

func nodeStringSlice(n *yaml.Node) []string {
	if n == nil || n.Tag == "!!null" {
		return []string{}
	}
	if n.Kind == yaml.ScalarNode {
		if strings.TrimSpace(n.Value) == "" {
			return []string{}
		}
		return []string{n.Value}
	}
	if n.Kind != yaml.SequenceNode {
		return []string{}
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		if item.Kind == yaml.ScalarNode && item.Tag != "!!null" {
			out = append(out, item.Value)
		}
	}
	return out
}

func hasMapKey(m *yaml.Node, key string) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return true
		}
	}
	return false
}

func setMapScalar(m *yaml.Node, key, val string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			n := m.Content[i+1]
			n.Kind = yaml.ScalarNode
			n.Tag = "!!str"
			n.Value = val
			if n.Style == 0 {
				n.Style = yaml.DoubleQuotedStyle
			}
			n.Content = nil
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: val, Style: yaml.DoubleQuotedStyle},
	)
}

func setMapStringSlice(m *yaml.Node, key string, vals []string) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range vals {
		seq.Content = append(seq.Content, &yaml.Node{
			Kind:  yaml.ScalarNode,
			Tag:   "!!str",
			Value: v,
			Style: yaml.DoubleQuotedStyle,
		})
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = seq
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		seq,
	)
}
