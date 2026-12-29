// Package vaultr implements the flat-pool vault scanner, single-flight
// .vaultr.lock 4-stage ingestion pipeline, Pacific Time naming, and CSV-diff
// verified moves per docs/ANYMD_SPEC.md v1.0.0.
package vaultr

import (
	"bytes"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var tsPrefixRe = regexp.MustCompile(`^\d{8}-\d{4}_`)

// PacificLocation returns the local Pacific Time location, falling back to
// fixed PST (-08:00) if system tzdata is unavailable.
func PacificLocation() *time.Location {
	if loc, err := time.LoadLocation("America/Los_Angeles"); err == nil {
		return loc
	}
	return time.FixedZone("PST", -8*3600)
}

// Slugify converts an arbitrary filename stem into a clean lowercase slug
// safe on both Windows and POSIX filesystems.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "untitled"
	}
	if len(out) > 80 {
		out = strings.Trim(out[:80], "-")
		if out == "" {
			return "untitled"
		}
	}
	return out
}

// NormalizeFilename formats origName as YYYYMMDD-HHMM_slug.<ext> in Pacific Time.
// If origName already begins with a YYYYMMDD-HHMM_ prefix, it preserves that
// timestamp prefix to avoid double-prefixing on re-ingestion.
func NormalizeFilename(origName string, now time.Time) string {
	base := filepath.Base(origName)
	ext := strings.ToLower(filepath.Ext(base))
	stem := strings.TrimSuffix(base, filepath.Ext(base))

	var prefix string
	if tsPrefixRe.MatchString(stem) {
		prefix = stem[:14] // "YYYYMMDD-HHMM_"
		stem = stem[14:]
	} else {
		prefix = now.In(PacificLocation()).Format("20060102-1504") + "_"
	}
	return prefix + Slugify(stem) + ext
}

// HumanTitle derives a readable display title from a filename or slug.
func HumanTitle(name string) string {
	stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	if tsPrefixRe.MatchString(stem) {
		stem = stem[14:]
	}
	stem = strings.NewReplacer("-", " ", "_", " ").Replace(stem)
	stem = strings.Join(strings.Fields(stem), " ")
	if stem == "" {
		return "Untitled"
	}
	return stem
}

// DetectMIME detects the normalized lowercase extension and MIME type from
// filename extension plus initial file bytes.
func DetectMIME(path string, sample []byte) (ext string, mimeType string) {
	ext = strings.ToLower(filepath.Ext(path))
	trimmed := bytes.TrimSpace(sample)
	switch ext {
	case ".md", ".markdown":
		return ".md", "text/markdown; charset=utf-8"
	case ".svg":
		return ".svg", "image/svg+xml"
	case ".dott":
		return ".dott", "application/x-dott"
	case ".xopp":
		return ".xopp", "application/x-xopp"
	case ".yaml", ".yml":
		return ".yaml", "application/yaml"
	case ".epub":
		return ".epub", "application/epub+zip"
	case ".pdf":
		return ".pdf", "application/pdf"
	case ".png":
		return ".png", "image/png"
	case ".jpg", ".jpeg":
		return ext, "image/jpeg"
	case ".gif":
		return ".gif", "image/gif"
	}
	if bytes.HasPrefix(trimmed, []byte("<svg")) || (bytes.HasPrefix(trimmed, []byte("<?xml")) && bytes.Contains(bytes.ToLower(trimmed), []byte("<svg"))) {
		return ".svg", "image/svg+xml"
	}
	if len(sample) > 0 {
		detected := http.DetectContentType(sample)
		if detected == "application/pdf" {
			return ".pdf", detected
		}
		return ext, detected
	}
	return ext, "application/octet-stream"
}
