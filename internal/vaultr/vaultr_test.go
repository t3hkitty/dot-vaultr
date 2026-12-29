package vaultr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dot/internal/anymd"
)

func TestNormalizeFilenamePacificTime(t *testing.T) {
	// 2026-12-28 23:04:00 UTC == 2026-12-28 15:04:00 PST (-08:00)
	now := time.Date(2026, 12, 28, 23, 4, 0, 0, time.UTC)
	got := NormalizeFilename("My Cool Diagram: v1?.SVG", now)
	want := "20261228-1504_my-cool-diagram-v1.svg"
	if got != want {
		t.Fatalf("NormalizeFilename = %q, want %q", got, want)
	}
	// Already prefixed filename must not get double-prefixed.
	got2 := NormalizeFilename("20261201-0930_Existing Note.md", now)
	want2 := "20261201-0930_existing-note.md"
	if got2 != want2 {
		t.Fatalf("double-prefix guard failed: got %q, want %q", got2, want2)
	}
}

func TestSingleFlightLock(t *testing.T) {
	vault := t.TempDir()
	lock1, err := AcquireLock(vault)
	if err != nil {
		t.Fatalf("first AcquireLock failed: %v", err)
	}
	if _, err := AcquireLock(vault); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked on second acquire, got %v", err)
	}
	if err := lock1.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	lock2, err := AcquireLock(vault)
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	_ = lock2.Release()
}

func TestPipelineIngestAndLeafPairing(t *testing.T) {
	vault := t.TempDir()
	drop := t.TempDir()

	// Write canonical taxonomy.
	if err := anymd.WriteTaxonomy(vault, anymd.DefaultTaxonomy("test-vault")); err != nil {
		t.Fatal(err)
	}

	mdSrc := filepath.Join(drop, "Stanzas Draft.md")
	mdContent := "---\ncustom: preserved\n---\n# Stanzas\nHello world\n"
	if err := os.WriteFile(mdSrc, []byte(mdContent), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sibling sidecar with unknown key.
	mdSidecarSrc := filepath.Join(drop, "Stanzas Draft.yaml")
	if err := os.WriteFile(mdSidecarSrc, []byte("tags: [\"stanzas\"]\njournal: \"poetry\"\nextra_key: \"keep-vaultr\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &Pipeline{
		VaultRoot: vault,
		Now:       func() time.Time { return time.Date(2026, 12, 28, 23, 4, 0, 0, time.UTC) },
	}
	mdLeaf, idx, err := p.IngestFile(mdSrc, IngestOptions{})
	if err != nil {
		t.Fatalf("IngestFile(.md) failed: %v", err)
	}
	// Source files must be moved, not copied.
	if _, err := os.Stat(mdSrc); !os.IsNotExist(err) {
		t.Errorf("expected source .md to be removed after direct move")
	}
	if _, err := os.Stat(mdSidecarSrc); !os.IsNotExist(err) {
		t.Errorf("expected source .yaml to be removed after direct move")
	}
	// Lock must be released.
	if _, err := os.Stat(filepath.Join(vault, LockFileName)); !os.IsNotExist(err) {
		t.Errorf("expected .vaultr.lock to be released")
	}
	if mdLeaf.CategoryID != "notes" {
		t.Errorf("expected notes category, got %q", mdLeaf.CategoryID)
	}
	rawSC, err := os.ReadFile(mdLeaf.SidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawSC), "extra_key") || !strings.Contains(string(rawSC), "keep-vaultr") {
		t.Errorf("unknown sidecar key lost during ingestion:\n%s", string(rawSC))
	}

	// Pair an .svg Leaf with the same BaseName.
	svgSrc := filepath.Join(drop, "overlay.svg")
	if err := os.WriteFile(svgSrc, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	paired, idx2, err := p.IngestFile(svgSrc, IngestOptions{PairBaseName: mdLeaf.BaseName, Tags: []string{"glyph"}})
	if err != nil {
		t.Fatalf("IngestFile(.svg pair) failed: %v", err)
	}
	if !paired.IsPair() {
		t.Fatalf("expected paired .md + .svg leaf, got %+v", paired)
	}
	if len(idx.Leaves) != 1 || len(idx2.Leaves) != 1 {
		t.Errorf("expected 1 paired leaf in vault, got %d / %d", len(idx.Leaves), len(idx2.Leaves))
	}
	// glyph implies stencil -> must appear in Stencils index without mutating raw tags.
	if len(idx2.Stencils) != 1 {
		t.Errorf("expected paired leaf with glyph tag to appear in Stencils, got %d", len(idx2.Stencils))
	}

	// Test Journal grouping.
	groups, ungrouped := idx2.GroupByJournal(idx2.Leaves)
	if len(groups) != 1 || groups[0].Name != "poetry" || len(ungrouped) != 0 {
		t.Errorf("unexpected journal grouping: groups=%+v ungrouped=%d", groups, len(ungrouped))
	}

	// Test MoveLeavesToVault leaves zero duplicates in source vault and cleans temp dir.
	target := t.TempDir()
	moved, targetIdx, err := MoveLeavesToVault([]string{paired.PairedMDPath, paired.PairedSVGPath}, paired.SidecarPath, target, IngestOptions{})
	if err != nil {
		t.Fatalf("MoveLeavesToVault failed: %v", err)
	}
	if !moved.IsPair() {
		t.Errorf("moved leaf lost .md+.svg pairing: %+v", moved)
	}
	for _, oldPath := range []string{paired.PairedMDPath, paired.PairedSVGPath, paired.SidecarPath} {
		if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
			t.Errorf("lingering duplicate left at %s", oldPath)
		}
	}
	if len(targetIdx.Leaves) != 1 {
		t.Errorf("expected 1 leaf in target vault, got %d", len(targetIdx.Leaves))
	}
	entries, _ := os.ReadDir(target)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".vaultr-move-") {
			t.Errorf("temp move dir not cleaned up: %s", e.Name())
		}
	}
}

func TestCSVDiffMismatch(t *testing.T) {
	expected := []FileRecord{{Path: "a.md", Size: 10}, {Path: "b.yaml", Size: 20}}
	actual := []FileRecord{{Path: "a.md", Size: 11}}
	err := VerifyCSVDiff(expected, actual)
	if err == nil {
		t.Fatal("expected VerifyCSVDiff error for size mismatch and missing file")
	}
	if !strings.Contains(err.Error(), "size mismatch") || !strings.Contains(err.Error(), "missing b.yaml") {
		t.Fatalf("unexpected error: %v", err)
	}
}
