package vaultr

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// FileRecord captures the Path and Size used by automated CSV diff verification.
type FileRecord struct {
	Path string
	Size int64
}

// SnapshotDir lists regular files directly inside dir sorted by relative Path,
// skipping .vaultr.lock and temporary CSV diff files.
func SnapshotDir(dir string) ([]FileRecord, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var recs []FileRecord
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == LockFileName || strings.HasPrefix(name, ".vaultr-diff-") || strings.HasSuffix(name, ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		recs = append(recs, FileRecord{Path: name, Size: info.Size()})
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Path < recs[j].Path })
	return recs, nil
}

// SnapshotFiles records basename and size for an explicit list of file paths.
func SnapshotFiles(paths []string) ([]FileRecord, error) {
	recs := make([]FileRecord, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		recs = append(recs, FileRecord{Path: filepath.Base(p), Size: info.Size()})
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Path < recs[j].Path })
	return recs, nil
}

// WriteManifestCSV writes records with header Path,Size.
func WriteManifestCSV(path string, recs []FileRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.Write([]string{"Path", "Size"}); err != nil {
		f.Close()
		return err
	}
	for _, r := range recs {
		if err := w.Write([]string{r.Path, strconv.FormatInt(r.Size, 10)}); err != nil {
			f.Close()
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// VerifyCSVDiff checks that every expected (Path, Size) exists in actual with
// the exact same byte size.
func VerifyCSVDiff(expected, actual []FileRecord) error {
	actualMap := make(map[string]int64, len(actual))
	for _, r := range actual {
		actualMap[r.Path] = r.Size
	}
	var mismatches []string
	for _, e := range expected {
		gotSize, ok := actualMap[e.Path]
		if !ok {
			mismatches = append(mismatches, fmt.Sprintf("missing %s (expected %d bytes)", e.Path, e.Size))
			continue
		}
		if gotSize != e.Size {
			mismatches = append(mismatches, fmt.Sprintf("size mismatch %s: got %d, want %d", e.Path, gotSize, e.Size))
		}
	}
	if len(mismatches) > 0 {
		return fmt.Errorf("csv diff verification failed: %s", strings.Join(mismatches, "; "))
	}
	return nil
}

// WriteDiffReportCSV writes an audit report comparing expected and actual records.
func WriteDiffReportCSV(path string, expected, actual []FileRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.Write([]string{"Path", "ExpectedSize", "ActualSize", "Status"}); err != nil {
		f.Close()
		return err
	}
	actualMap := make(map[string]int64, len(actual))
	for _, r := range actual {
		actualMap[r.Path] = r.Size
	}
	seen := make(map[string]bool, len(expected))
	for _, e := range expected {
		seen[e.Path] = true
		actualSize, ok := actualMap[e.Path]
		status := "OK"
		actualStr := strconv.FormatInt(actualSize, 10)
		if !ok {
			status = "MISSING"
			actualStr = ""
		} else if actualSize != e.Size {
			status = "SIZE_MISMATCH"
		}
		_ = w.Write([]string{e.Path, strconv.FormatInt(e.Size, 10), actualStr, status})
	}
	for _, a := range actual {
		if !seen[a.Path] {
			_ = w.Write([]string{a.Path, "", strconv.FormatInt(a.Size, 10), "EXTRA"})
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
