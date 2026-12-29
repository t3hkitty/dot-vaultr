package vaultr

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"dot/internal/anymd"
)

// Stage directory names under a vault root (Section 6 of ANYMD_SPEC.md).
const (
	StageIncoming     = "incoming"
	StageStaging      = "staging"
	StageSidecarReady = "sidecar-ready"
)

// Pipeline executes the live 4-stage Vaultr ingestion and verified move flow
// guarded by .vaultr.lock. There are no dry-run modes; all operations run live.
type Pipeline struct {
	VaultRoot string
	Now       func() time.Time
}

// IngestOptions configures sidecar metadata and optional companion pairing.
type IngestOptions struct {
	Category     string
	Journal      string
	Kind         string
	Source       string
	Title        string
	Tags         []string
	PairBaseName string // If set, reuses this base filename to pair .md + .svg Leaves.
}

func (p *Pipeline) now() time.Time {
	if p.Now != nil {
		return p.Now().In(PacificLocation())
	}
	return time.Now().In(PacificLocation())
}

// moveFile performs a direct move via os.Rename; if crossing filesystems, it
// copies to dst, verifies byte size matches src, and deletes src.
func moveFile(src, dst string) error {
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	srcInfo, err := in.Stat()
	if err != nil {
		in.Close()
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, srcInfo.Mode().Perm())
	if err != nil {
		in.Close()
		return err
	}
	n, copyErr := io.Copy(out, in)
	in.Close()
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || n != srcInfo.Size() {
		_ = os.Remove(dst)
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		return fmt.Errorf("cross-device move size mismatch for %s: copied %d, want %d", src, n, srcInfo.Size())
	}
	return os.Remove(src)
}

func uniqueBase(dir, base, ext string) string {
	candidate := base
	for i := 2; i < 10000; i++ {
		_, errPayload := os.Stat(filepath.Join(dir, candidate+ext))
		_, errSidecar := os.Stat(filepath.Join(dir, candidate+".yaml"))
		if os.IsNotExist(errPayload) && os.IsNotExist(errSidecar) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}

// IngestFile runs the live 4-stage pipeline for srcPath into p.VaultRoot:
//  1. incoming/       — raw drop
//  2. staging/        — normalize YYYYMMDD-HHMM_slug, check free disk, detect MIME/ext
//  3. sidecar-ready/  — generate/validate lossless .yaml sidecar
//  4. Main Vault Pool — CSV diff (Path, Size), direct move, release lock, refresh index
func (p *Pipeline) IngestFile(srcPath string, opts IngestOptions) (*Leaf, *VaultIndex, error) {
	if p.VaultRoot == "" {
		return nil, nil, errors.New("vaultr: empty vault root")
	}
	lock, err := AcquireLock(p.VaultRoot)
	if err != nil {
		return nil, nil, err
	}
	defer lock.Release()

	incomingDir := filepath.Join(p.VaultRoot, StageIncoming)
	stagingDir := filepath.Join(p.VaultRoot, StageStaging)
	readyDir := filepath.Join(p.VaultRoot, StageSidecarReady)
	for _, d := range []string{incomingDir, stagingDir, readyDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, nil, err
		}
	}

	origInfo, err := os.Stat(srcPath)
	if err != nil {
		return nil, nil, err
	}
	if origInfo.IsDir() {
		return nil, nil, fmt.Errorf("vaultr: cannot ingest directory %s", srcPath)
	}

	// Check for an existing sibling .yaml sidecar beside srcPath.
	origSidecarPath := anymd.SidecarPath(srcPath)
	hasOrigSidecar := false
	if _, err := os.Stat(origSidecarPath); err == nil && filepath.Clean(origSidecarPath) != filepath.Clean(srcPath) {
		hasOrigSidecar = true
	}

	// Stage 1: incoming/ — raw drop (direct move).
	inPayload := filepath.Join(incomingDir, filepath.Base(srcPath))
	if err := moveFile(srcPath, inPayload); err != nil {
		return nil, nil, fmt.Errorf("stage 1 incoming move failed: %w", err)
	}
	var inSidecar string
	if hasOrigSidecar {
		inSidecar = filepath.Join(incomingDir, filepath.Base(origSidecarPath))
		if err := moveFile(origSidecarPath, inSidecar); err != nil {
			return nil, nil, fmt.Errorf("stage 1 incoming sidecar move failed: %w", err)
		}
	}

	// Stage 2: staging/ — verify free disk space, detect MIME/ext, normalize filename.
	freeBytes, err := FreeDiskBytes(p.VaultRoot)
	if err == nil {
		need := uint64(origInfo.Size())*2 + (1 << 20)
		if freeBytes < need {
			return nil, nil, fmt.Errorf("stage 2 staging: insufficient disk space (%d bytes free, need %d)", freeBytes, need)
		}
	}
	sample := readHead(inPayload, 512)
	ext, _ := DetectMIME(inPayload, sample)
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(inPayload))
	}

	now := p.now()
	var base string
	if opts.PairBaseName != "" {
		base = opts.PairBaseName
	} else {
		normName := NormalizeFilename(filepath.Base(inPayload), now)
		rawBase := strings.TrimSuffix(normName, filepath.Ext(normName))
		base = uniqueBase(p.VaultRoot, rawBase, ext)
	}
	stagedPayload := filepath.Join(stagingDir, base+ext)
	if err := moveFile(inPayload, stagedPayload); err != nil {
		return nil, nil, fmt.Errorf("stage 2 staging move failed: %w", err)
	}
	var stagedSidecar string
	if inSidecar != "" {
		stagedSidecar = filepath.Join(stagingDir, base+".yaml")
		if err := moveFile(inSidecar, stagedSidecar); err != nil {
			return nil, nil, fmt.Errorf("stage 2 staging sidecar move failed: %w", err)
		}
	}

	// Stage 3: sidecar-ready/ — generate/validate lossless .yaml sidecar.
	readyPayload := filepath.Join(readyDir, base+ext)
	if err := moveFile(stagedPayload, readyPayload); err != nil {
		return nil, nil, fmt.Errorf("stage 3 sidecar-ready move failed: %w", err)
	}
	readySidecar := filepath.Join(readyDir, base+".yaml")

	tax, err := anymd.LoadTaxonomy(p.VaultRoot)
	if err != nil {
		return nil, nil, err
	}
	var sc *anymd.Sidecar
	if stagedSidecar != "" {
		if err := moveFile(stagedSidecar, readySidecar); err != nil {
			return nil, nil, fmt.Errorf("stage 3 sidecar move failed: %w", err)
		}
		sc, err = anymd.LoadSidecar(readySidecar)
		if err != nil {
			return nil, nil, fmt.Errorf("stage 3 parse existing sidecar failed: %w", err)
		}
	} else if existingDest := filepath.Join(p.VaultRoot, base+".yaml"); opts.PairBaseName != "" {
		if parsed, err := anymd.LoadSidecar(existingDest); err == nil {
			sc = parsed
		}
	}
	if sc == nil {
		sc = anymd.NewSidecar(base, "", "", "leaf")
	}
	ts := now.Format(time.RFC3339)
	if sc.ID == "" {
		sc.ID = base
	}
	if opts.Title != "" {
		sc.Title = opts.Title
	} else if sc.Title == "" {
		sc.Title = HumanTitle(base)
	}
	if sc.Created == "" {
		sc.Created = ts
	}
	sc.Updated = ts
	if opts.Category != "" {
		sc.Category = opts.Category
	} else if sc.Category == "" {
		sc.Category = tax.ResolveCategory(sc, ext)
	}
	if opts.Journal != "" {
		sc.Journal = opts.Journal
	}
	if opts.Kind != "" {
		sc.Kind = opts.Kind
	} else if sc.Kind == "" {
		sc.Kind = "leaf"
	}
	if opts.Source != "" {
		sc.Source = opts.Source
	} else if sc.Source == "" {
		sc.Source = srcPath
	}
	if sc.Status == "" {
		sc.Status = "active"
	}
	for _, tg := range opts.Tags {
		tg = strings.TrimSpace(tg)
		if tg != "" && !slices.Contains(sc.Tags, tg) {
			sc.Tags = append(sc.Tags, tg)
		}
	}
	if err := anymd.WriteSidecar(readySidecar, sc); err != nil {
		return nil, nil, fmt.Errorf("stage 3 write sidecar failed: %w", err)
	}
	// Validate written sidecar round-trips cleanly.
	scBytes, err := os.ReadFile(readySidecar)
	if err != nil {
		return nil, nil, err
	}
	if _, err := anymd.ParseSidecar(scBytes); err != nil {
		return nil, nil, fmt.Errorf("stage 3 sidecar validation failed: %w", err)
	}

	// Stage 4: Main Vault Pool — CSV diff (Path, Size), direct move, release lock, refresh index.
	expected, err := SnapshotFiles([]string{readyPayload, readySidecar})
	if err != nil {
		return nil, nil, fmt.Errorf("stage 4 snapshot expected failed: %w", err)
	}
	diffTmpDir, err := os.MkdirTemp(p.VaultRoot, ".vaultr-tmp-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(diffTmpDir)
	if err := WriteManifestCSV(filepath.Join(diffTmpDir, "expected.csv"), expected); err != nil {
		return nil, nil, err
	}

	dstPayload := filepath.Join(p.VaultRoot, base+ext)
	dstSidecar := filepath.Join(p.VaultRoot, base+".yaml")
	if err := moveFile(readyPayload, dstPayload); err != nil {
		return nil, nil, fmt.Errorf("stage 4 payload commit failed: %w", err)
	}
	if err := moveFile(readySidecar, dstSidecar); err != nil {
		_ = moveFile(dstPayload, readyPayload)
		return nil, nil, fmt.Errorf("stage 4 sidecar commit failed: %w", err)
	}

	actual, err := SnapshotFiles([]string{dstPayload, dstSidecar})
	if err != nil {
		return nil, nil, fmt.Errorf("stage 4 snapshot actual failed: %w", err)
	}
	if err := VerifyCSVDiff(expected, actual); err != nil {
		_ = WriteDiffReportCSV(filepath.Join(p.VaultRoot, ".vaultr-diff-"+base+".csv"), expected, actual)
		return nil, nil, fmt.Errorf("stage 4 %w", err)
	}

	if err := lock.Release(); err != nil {
		return nil, nil, err
	}
	idx, err := ScanVault(p.VaultRoot)
	if err != nil {
		return nil, nil, err
	}
	return idx.ByBase[base], idx, nil
}

// MoveLeavesToVault performs a multi-step verified relocation of payloadPaths
// and an optional sidecarPath into targetVault: stages to a temp directory inside
// targetVault, checks automated CSV diff (Path, Size), commits direct moves to
// the target flat pool, deletes the temp directory and source files (zero
// duplicates), releases .vaultr.lock, and returns the refreshed VaultIndex.
func MoveLeavesToVault(payloadPaths []string, sidecarPath string, targetVault string, opts IngestOptions) (*Leaf, *VaultIndex, error) {
	if targetVault == "" {
		return nil, nil, errors.New("vaultr: target vault path is empty")
	}
	if len(payloadPaths) == 0 && sidecarPath == "" {
		return nil, nil, errors.New("vaultr: no files to move")
	}
	lock, err := AcquireLock(targetVault)
	if err != nil {
		return nil, nil, err
	}
	defer lock.Release()

	now := time.Now().In(PacificLocation())
	stageDir, err := os.MkdirTemp(targetVault, ".vaultr-move-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(stageDir)

	var allSrc []string
	var totalBytes int64
	for _, p := range payloadPaths {
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, nil, err
		}
		allSrc = append(allSrc, p)
		totalBytes += info.Size()
	}
	if sidecarPath != "" {
		if info, err := os.Stat(sidecarPath); err == nil {
			allSrc = append(allSrc, sidecarPath)
			totalBytes += info.Size()
		}
	}

	if freeBytes, err := FreeDiskBytes(targetVault); err == nil {
		need := uint64(totalBytes) + (1 << 20)
		if freeBytes < need {
			return nil, nil, fmt.Errorf("move to vault: insufficient disk space (%d bytes free, need %d)", freeBytes, need)
		}
	}

	// Determine target base filename (preserve existing timestamped base, else normalize).
	refPath := sidecarPath
	if len(payloadPaths) > 0 {
		refPath = payloadPaths[0]
	}
	primaryExt := strings.ToLower(filepath.Ext(refPath))
	normName := NormalizeFilename(filepath.Base(refPath), now)
	rawBase := strings.TrimSuffix(normName, filepath.Ext(normName))
	if opts.PairBaseName != "" {
		rawBase = opts.PairBaseName
	}
	base := uniqueBase(targetVault, rawBase, primaryExt)

	type pair struct {
		src    string
		staged string
		dst    string
		ext    string
	}
	var pairs []pair
	var stagedPaths []string
	for _, src := range allSrc {
		ext := strings.ToLower(filepath.Ext(src))
		staged := filepath.Join(stageDir, base+ext)
		dst := filepath.Join(targetVault, base+ext)
		// Move source into staging directory (direct move; if cross-device, verified copy+remove).
		if err := moveFile(src, staged); err != nil {
			return nil, nil, fmt.Errorf("stage move %s failed: %w", filepath.Base(src), err)
		}
		pairs = append(pairs, pair{src: src, staged: staged, dst: dst, ext: ext})
		stagedPaths = append(stagedPaths, staged)
	}

	// Ensure a validated .yaml sidecar exists in stageDir.
	stagedSidecar := filepath.Join(stageDir, base+".yaml")
	dstSidecar := filepath.Join(targetVault, base+".yaml")
	tax, err := anymd.LoadTaxonomy(targetVault)
	if err != nil {
		return nil, nil, err
	}
	var sc *anymd.Sidecar
	if _, err := os.Stat(stagedSidecar); err == nil {
		sc, err = anymd.LoadSidecar(stagedSidecar)
		if err != nil {
			return nil, nil, fmt.Errorf("parse moved sidecar: %w", err)
		}
	} else {
		sc = anymd.NewSidecar(base, HumanTitle(base), "", "leaf")
		pairs = append(pairs, pair{staged: stagedSidecar, dst: dstSidecar, ext: ".yaml"})
		stagedPaths = append(stagedPaths, stagedSidecar)
	}
	ts := now.Format(time.RFC3339)
	sc.ID = base
	if opts.Title != "" {
		sc.Title = opts.Title
	} else if sc.Title == "" {
		sc.Title = HumanTitle(base)
	}
	if sc.Created == "" {
		sc.Created = ts
	}
	sc.Updated = ts
	if opts.Category != "" {
		sc.Category = opts.Category
	} else if sc.Category == "" {
		sc.Category = tax.ResolveCategory(sc, primaryExt)
	}
	if opts.Journal != "" {
		sc.Journal = opts.Journal
	}
	if opts.Kind != "" {
		sc.Kind = opts.Kind
	} else if sc.Kind == "" {
		sc.Kind = "leaf"
	}
	if sc.Status == "" {
		sc.Status = "active"
	}
	for _, tg := range opts.Tags {
		tg = strings.TrimSpace(tg)
		if tg != "" && !slices.Contains(sc.Tags, tg) {
			sc.Tags = append(sc.Tags, tg)
		}
	}
	if err := anymd.WriteSidecar(stagedSidecar, sc); err != nil {
		return nil, nil, err
	}

	// Automated CSV diff verification before and after commit.
	expected, err := SnapshotFiles(stagedPaths)
	if err != nil {
		return nil, nil, err
	}
	if err := WriteManifestCSV(filepath.Join(stageDir, "expected.csv"), expected); err != nil {
		return nil, nil, err
	}
	var dstPaths []string
	for _, pr := range pairs {
		if err := moveFile(pr.staged, pr.dst); err != nil {
			return nil, nil, fmt.Errorf("commit move %s failed: %w", filepath.Base(pr.dst), err)
		}
		dstPaths = append(dstPaths, pr.dst)
	}
	actual, err := SnapshotFiles(dstPaths)
	if err != nil {
		return nil, nil, err
	}
	if err := VerifyCSVDiff(expected, actual); err != nil {
		return nil, nil, fmt.Errorf("move to vault %w", err)
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return nil, nil, err
	}
	if err := lock.Release(); err != nil {
		return nil, nil, err
	}
	idx, err := ScanVault(targetVault)
	if err != nil {
		return nil, nil, err
	}
	return idx.ByBase[base], idx, nil
}

func readHead(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	k, _ := f.Read(buf)
	return buf[:k]
}
