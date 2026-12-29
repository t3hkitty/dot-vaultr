package anymd

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestSidecarRoundTripPreservesUnknownKeys(t *testing.T) {
	input := `# header comment
id: "20261228-1504_sample-book"
title: "Sample Book"
created: "2026-12-28T15:04:00-08:00"
updated: "2026-12-28T15:04:00-08:00"
category: "ebooks"
journal: "tbr-pile"
tags: ["cheek-kiss", "shifters"]
kind: "leaf"
source: ""
assets: []
status: "active"
custom_scalar: "keep-me"
custom_count: 42
custom_list:
  - alpha
  - beta
custom_map:
  koreader_md5: "abc123"
  rating: 5
`
	sc, err := ParseSidecar([]byte(input))
	if err != nil {
		t.Fatalf("ParseSidecar failed: %v", err)
	}
	if sc.ID != "20261228-1504_sample-book" || sc.Category != "ebooks" || sc.Journal != "tbr-pile" {
		t.Fatalf("unexpected parsed fields: %+v", sc)
	}
	if !reflect.DeepEqual(sc.Tags, []string{"cheek-kiss", "shifters"}) {
		t.Fatalf("unexpected tags: %v", sc.Tags)
	}

	// Update a known field; raw tags must stay untouched.
	sc.Title = "Sample Book (Revised)"
	sc.Updated = "2026-12-28T16:00:00-08:00"

	// Expand tags via taxonomy and ensure raw sc.Tags is unaffected.
	tax := DefaultTaxonomy("meow-vault")
	eff := tax.ExpandTags(sc.Tags)
	if !slices.Contains(eff, "romance") || !slices.Contains(eff, "affection") {
		t.Fatalf("expected effective tags to include romance & affection, got %v", eff)
	}
	if slices.Contains(sc.Tags, "romance") {
		t.Fatalf("ExpandTags mutated raw sidecar tags: %v", sc.Tags)
	}

	outPath := filepath.Join(t.TempDir(), "sample.yaml")
	if err := WriteSidecar(outPath, sc); err != nil {
		t.Fatalf("WriteSidecar failed: %v", err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	reloaded, err := ParseSidecar(data)
	if err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}
	if reloaded.Title != "Sample Book (Revised)" {
		t.Fatalf("title not updated: %q", reloaded.Title)
	}
	if !reflect.DeepEqual(reloaded.Tags, []string{"cheek-kiss", "shifters"}) {
		t.Fatalf("raw tags altered on round-trip: %v", reloaded.Tags)
	}

	raw := string(data)
	for _, want := range []string{"custom_scalar", "keep-me", "custom_count", "42", "custom_list", "alpha", "beta", "custom_map", "koreader_md5", "abc123", "rating"} {
		if !contains(raw, want) {
			t.Errorf("round-trip lost unknown content %q in:\n%s", want, raw)
		}
	}
}

func TestTaxonomyImpliesCyclesAndMultiHome(t *testing.T) {
	yamlData := `version: 1
vault: "meow-vault"
defaults:
  uncategorized_tab: "inbox"
  match_case: false
categories:
  - id: "ebooks"
    label: "Ebooks"
    color: "#8e6ec8"
    match_ext: [".epub", ".pdf"]
    subtabs:
      - id: "romance"
        label: "Romance"
        includes: ["cheek-kiss", "slow-burn", "bl", "mm"]
      - id: "litrpg"
        label: "LitRPG"
        includes: ["system", "quick-transmigration", "progression"]
      - id: "fantasy"
        label: "Fantasy"
        includes: ["urban-fantasy", "paranormal", "shifters"]
  - id: "notes"
    label: "Notes"
    color: "#5b8ec9"
    match_ext: [".md"]
    subtabs:
      - id: "writing"
        label: "Writing"
        includes: ["stanzas", "draft"]
      - id: "dev"
        label: "Dev"
        includes: ["anymd", "go"]
  - id: "art"
    label: "Art"
    color: "#c97a9e"
    match_ext: [".svg", ".dott", ".png"]
    subtabs:
      - id: "stencils"
        label: "Stencils"
        includes: ["stencil", "glyph", "punch"]
implies:
  cheek-kiss: ["affection", "romance"]
  quick-transmigration: ["litrpg", "system"]
  loop-a: ["loop-b", "self-a"]
  loop-b: ["loop-a"]
  self-a: ["self-a"]
  bl: ["romance", "lgbtq"]
`
	tax, err := ParseTaxonomy([]byte(yamlData))
	if err != nil {
		t.Fatalf("ParseTaxonomy failed: %v", err)
	}

	// Recursive implies + cycle guard.
	raw := []string{"Cheek-Kiss", "loop-a", "quick-transmigration", "Shifters"}
	rawCopy := slices.Clone(raw)
	eff := tax.ExpandTags(raw)
	if !reflect.DeepEqual(raw, rawCopy) {
		t.Fatalf("ExpandTags mutated input slice: got %v, want %v", raw, rawCopy)
	}
	for _, want := range []string{"Cheek-Kiss", "affection", "romance", "loop-a", "loop-b", "self-a", "quick-transmigration", "litrpg", "system", "Shifters"} {
		if !slices.Contains(eff, want) {
			t.Errorf("effective tags %v missing %q", eff, want)
		}
	}
	if len(eff) != 10 {
		t.Errorf("expected no duplicates in effective tags, got %d: %v", len(eff), eff)
	}

	// Evaluation order: category override > match_ext > uncategorized_tab.
	scOverride := &Sidecar{Category: "notes", Tags: []string{"draft", "go"}}
	if got := tax.ResolveCategory(scOverride, ".epub"); got != "notes" {
		t.Errorf("expected sidecar category override 'notes', got %q", got)
	}
	resMulti := tax.Evaluate(scOverride, ".epub")
	if !reflect.DeepEqual(resMulti.SubtabIDs, []string{"writing", "dev"}) {
		t.Errorf("expected multi-home subtabs [writing dev], got %v", resMulti.SubtabIDs)
	}

	// match_ext fallback when sidecar category is empty.
	scExt := &Sidecar{Tags: []string{"bl", "quick-transmigration"}}
	resExt := tax.Evaluate(scExt, ".EPUB")
	if resExt.CategoryID != "ebooks" {
		t.Errorf("expected match_ext category 'ebooks', got %q", resExt.CategoryID)
	}
	if !reflect.DeepEqual(resExt.SubtabIDs, []string{"romance", "litrpg"}) {
		t.Errorf("expected multi-home subtabs [romance litrpg], got %v", resExt.SubtabIDs)
	}

	// uncategorized_tab fallback.
	if got := tax.ResolveCategory(&Sidecar{}, ".bin"); got != "inbox" {
		t.Errorf("expected fallback 'inbox', got %q", got)
	}
}

func contains(hay, needle string) bool {
	return len(hay) >= len(needle) && (hay == needle || indexString(hay, needle) >= 0)
}

func indexString(hay, needle string) int {
	for i := 0; i+len(needle) <= len(hay); i++ {
		if hay[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
