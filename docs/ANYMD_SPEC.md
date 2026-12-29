# AnyMD Lossless Specification (`ANYMD_SPEC.md`)

**Version:** `1.0.0`
**Date:** `2026-12-28`
**Status:** Canonical Handoff Contract for **Vaultr** (and future frontends such as a forked `dot` / Go + Gio viewer)

## 1. Core Principles (Non-Negotiable)
1. **Plain Files First:** Primary content lives as human-readable `.md`, `.yaml`, `.svg`, `.epub`, `.pdf`, or raster files—never locked inside opaque databases.
2. **Flat-Pool Storage, Dynamic UI:** Physical location on disk is decoupled from UI organization. Vaultr treats a vault directory as a flat pool of Leaves and builds hierarchy dynamically from YAML sidecars and `_taxonomy.yaml`.
3. **Move Over Copy:** File routing moves files directly rather than duplicating them, minimizing duplicates at every step.
4. **Live Execution Default:** Automation and ingestion pipelines execute directly (no default dry-run toggles). Multi-step moves stage to a temp directory, verify `Path` and `Size` via automated CSV diff, commit to the destination, and delete the temp folder once the diff passes.
5. **Lossless Portability:** Any archive bundle (`.anymdz`) is a standard 7-Zip / ZIP container preserving original files and `.yaml` sidecars unmodified.

## 2. Conceptual Hierarchy

| Tier | UI Role | On-Disk Representation | Example |
| :--- | :--- | :--- | :--- |
| **Vault** | Top-level workspace switcher | Root directory containing `_taxonomy.yaml` | `M:\meow-vault\`, `Z:\kittlib\` |
| **Bookcase** | Manila hanging folder tabs (top-level category grouping) | Logical grouping via `category:` sidecar field (optional physical shelf folder) | `ebooks`, `notes`, `art`, `code` |
| **Journal** | Visual card grid (project / notebook grouping) | Logical grouping via `journal:` sidecar field (or folder / `.dott` / `.anymdz` bundle on export) | `arts-training`, `tbr-pile` |
| **Leaf** | Openable tab or split-view page | Single file (`.md`, `.svg`, `.epub`, `.pdf`, `.png`, etc.) + matching `.yaml` sidecar | `20261228-1504_stanzas.md` |

## 3. File Naming & Sidecar Schema
- **Timestamp Prefix:** `YYYYMMDD-HHMM` (Pacific Time local, e.g., `20261228-1504_title-slug.md`).
- **Sidecar Pairing:** Exact base filename match (e.g., `20261228-1504_sample-book.epub` + `20261228-1504_sample-book.yaml`).
- **Paired Canvas Overlay:** A `.md` Leaf may pair with a `.svg` Leaf sharing the same base filename.

```yaml
id: "20261228-1504_sample-book"
title: "Sample Book"
created: "2026-12-28T15:04:00-08:00"
updated: "2026-12-28T15:04:00-08:00"
category: "ebooks"
journal: "tbr-pile"
tags: ["cheek-kiss", "shifters"]
kind: "leaf"                      # "leaf" | "object" | "stencil" | "journal-meta"
source: ""
assets: []
status: "active"                  # "inbox" | "active" | "archived"
```

## 4. Dynamic Taxonomy (`_taxonomy.yaml`)

```yaml
version: 1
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
        includes: ["cheek-kiss", "slow-burn", "friends-to-lovers", "fluff", "bl", "mm"]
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
        includes: ["stanzas", "world-bible", "draft", "micro-story"]
      - id: "dev"
        label: "Dev"
        includes: ["anymd", "vaultr", "go", "blueprint"]

  - id: "art"
    label: "Art"
    color: "#c97a9e"
    match_ext: [".svg", ".dott", ".png"]
    subtabs:
      - id: "stencils"
        label: "Stencils"
        includes: ["stencil", "glyph", "punch"]
      - id: "sketches"
        label: "Sketches"
        includes: ["character", "paperdoll", "doodle"]

implies:
  cheek-kiss: ["affection", "romance"]
  slow-burn: ["romance"]
  friends-to-lovers: ["romance"]
  bl: ["romance", "lgbtq"]
  mm: ["romance", "lgbtq"]
  quick-transmigration: ["litrpg", "system"]
  glyph: ["stencil"]
```

**Indexer Evaluation Order:**
1. Resolve Category Tab from sidecar `category:` -> fallback `match_ext` -> fallback `defaults.uncategorized_tab`.
2. Expand `effective_tags` recursively via `implies` in memory with a `visited` cycle guard. Never mutate raw `tags:` on disk.
3. Match all `subtabs` under the active category where `effective_tags` intersects `includes` (multi-home allowed).

## 5. Three-Layer Punch-Out Object Schema

```yaml
id: "20261228-1504_glyph-o"
kind: "object"
name: "Glyph O"
tags: ["stencil", "glyph"]
bounds: { x: 0, y: 0, w: 100, h: 120 }
locked: false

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
      punchScope: "bottom" # "bottom" (default) | "all"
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
```

- **Canvas:** Render `bottom` onto an object-local offscreen buffer; apply `punch: true` via `destination-out` compositing; draw `lines` and `top` above.
- **SVG Export:** Emit `<mask id="mask-<id>">` (white full-bounds `<rect>` + `#000000` punch shapes) on `<g data-layer="bottom" mask="url(#mask-<id>)">`, then `<g data-layer="lines" fill="none">`, then `<g data-layer="top">`.
- **Optional:** `fillRule` (`"evenodd"` | `"nonzero"`).

## 6. Vaultr Ingestion Pipeline

4-stage single-flight pipeline guarded by `.vaultr.lock`:
1. `incoming/` — Raw drops
2. `staging/` — Normalize filename (`YYYYMMDD-HHMM_slug`), verify free disk space, detect MIME/ext
3. `sidecar-ready/` — Generate/validate `.yaml` sidecar (preserving unknown keys on round-trip)
4. Main Vault Pool — CSV diff (`Path`, `Size`), direct move, release `.vaultr.lock`, refresh in-memory `_taxonomy.yaml` index
