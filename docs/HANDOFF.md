# manga2pdf — Engineering Record

**Last updated:** 2026-10-31
**Workflow stage:** Stages 2–5 delivered; first acceptance cycle closed. The Go
rewrite is implemented, tested and building for four targets.

This is the technical documentation that travels with the code: approved
decisions, the research behind them, what was measured, and what is known to be
wrong. **It is not the session handoff** — the current state of work, open
problems and next tasks live in the owner's Obsidian vault. The rules every
session works under are in [`AGENTS.md`](../AGENTS.md).

See §11 for what shipped and what was measured, §12 for the first acceptance
cycle.

---

## 1. Product

`manga2pdf` converts folders of manga scans into PDFs, one PDF per volume.

**Primary use case:** preparing downloaded manga for reading on tablets and e-readers. The owner reads on an iPad.

**Owner's environment:** Arch Linux with a tiling window manager (primary, and planned for a second laptop); Fedora 44 / GNOME / Wayland (the machine this research ran on). macOS is a secondary target.

**Core scenarios (terminal-first):**
1. Launch from a terminal.
2. Interactively pick a directory or a `.cbz` archive.
3. Volumes and pages are detected automatically.
4. Review the detected structure.
5. Select which volumes to convert.
6. Preview pages inline when the terminal supports it.
7. Choose the output directory.
8. Convert, with progress.
9. Cancel mid-run.
10. Review results and errors.

Full keyboard navigation is required. Mouse is optional and must never be necessary. The UI must survive terminal resize.

---

## 2. Current state of the original CLI

`manga2pdf.sh` v1.5 — 126 lines of bash wrapping an embedded Python heredoc that calls `img2pdf`. On `main` at commit `4babba2`. **Unmodified by any of this work.**

`tests/test_manga2pdf.sh` — 9 tests, all passing in ~3.1 s. These are the **regression contract**: whatever replaces the implementation must keep them green.

### Audit findings (Stage 1, all reproduced, not inferred)

| ID | Defect | Evidence |
|---|---|---|
| D1a | One unreadable page aborts the entire run (`set -e`); remaining volumes never processed | Vol01 ok, Vol02 garbage, Vol03 never ran |
| D1b | A 0-byte PDF is left on disk — `open(out,"wb")` truncates before `img2pdf.convert()` is evaluated | `Vol02.pdf` = 0 bytes |
| D2 | Name collision: a subfolder named like its parent silently overwrites the other volume's PDF | two volumes → one `Coll.pdf` |
| D3 | No overwrite protection; reruns clobber existing PDFs silently | verified |
| D4 | Peak RSS ≈ 2.1–2.3× volume size, because `convert()` returns the whole PDF as bytes | 685 MB for a 320 MB volume |
| D5 | Format filter narrower than `img2pdf` supports (`.gif .bmp .tiff .avif` rejected) | verified each |
| D6 | No CBZ/CBR support | 0 references in source |
| D7 | `python3` on PATH is mise 3.12.4, which lacks PyGObject | verified |

Things the original does **well** and that must be preserved: natural sort (`ch10` after `ch9`), `nullglob`, paths passed as argv (safe for spaces), and the root-images-alongside-volumes case.

---

## 3. Agreed direction

**Go CLI + TUI is the product.** A separate GUI may come later if the project gains users; the core must not block that, but no GUI architecture is to be built speculatively (YAGNI).

Decided and confirmed by the owner:
- Go as the implementation language.
- A shared Go **Conversion Core** used by both CLI and TUI.
- The Core must not depend on any TUI framework.
- The existing CLI entry point and its 9 tests must keep working.

### How this direction was reached

Stage 2 originally converged on **Python + PySide6** (Qt GUI). That recommendation was then re-opened by the owner with a Go validation spike, and the product direction changed to terminal-first. The Python/Qt work is superseded but its measurements remain valid and are recorded in §5.4 for reference.

---

## 4. Approved design concept — "Ink & Paper" v1

**Status: APPROVED as Design Concept v1** (2026-10-30). This is a concept approval, **not a UI/UX freeze.** Once a working TUI exists it will be tested in a real terminal and the layout, navigation, animation, element behaviour and visual detail will be refined.

**Prototype (6 screens):** https://claude.ai/artifact/6aYRmV56T4A8qJez3LYzP2
Screens: conversion plan (two-pane home), source browser, page preview across three render tiers, converting with animation, finished-with-warnings, and a visual identity sheet.

**Direction:** black ink, warm paper white, one vermilion "seal" accent. Reads as manga without anime decoration and degrades to 16 colours.

| token | hex | role |
|---|---|---|
| ink | `#14141b` | background |
| panel | `#1a1a24` | surface |
| line | `#2e2e3d` | borders |
| paper | `#d8d6c8` | text |
| dim | `#8a8898` | secondary |
| vermilion | `#e8593c` | accent / selection |
| amber | `#e2a33f` | progress / warning |
| jade | `#58bf9a` | success |

**Mascot:** a 12×5-cell pixel cat with four poses (idle / working / done / warning), living in the status area. Inspired by the owner's own `Pixel Cat Manga Portal.png`.

**Animation rules (from the concept sheet):** every animation is optional (`--no-anim` plus a config key); animation stops when the pane is unfocused; never animate over an error; 12 fps ceiling; redraw only the dirty region; degrade to 16 colours and ASCII on poor terminals; colour is never the only signal.

The owner has explicitly asked **not** to impose artificial limits on creativity, animation or terminal capabilities. Propose improvements; agree fundamental changes first.

---

## 5. Research results

All measurements were taken on Fedora 44, go1.26.3, 8 CPU, 15 GB RAM, Wayland/GNOME, glibc 2.43, unless stated.

### 5.1 Go conversion engine — `pdfcpu` v0.16.4

**Verdict: pdfcpu is suitable.** It matches `img2pdf` on output fidelity and beats it on speed and cancellation.

| Check | Python `img2pdf` | Go `pdfcpu` |
|---|---|---|
| Page count / order | 30, correct | 30, correct (hash sequence verified per page) |
| JPEG passthrough | 28/30 byte-identical | **28/30 byte-identical — same hashes** |
| Grayscale JPEG | `/DCTDecode` | `/DCTDecode` + `/DeviceGray`, passthrough |
| CMYK JPEG | passthrough | passthrough (`/DeviceCMYK`) |
| 16-bit PNG depth | preserved | preserved |
| `qpdf --check` | PASSED | PASSED |
| poppler (`pdfinfo`) | 30 pages | 30 pages |
| Output size (30 pages) | 11,188,951 B | 11,187,657 B |
| 450 pages / 320 MB | 0.55–0.86 s (stream) | **0.42–0.75 s** |
| Peak RSS, same | 364–370 MB | 409–447 MB |
| One 7000×9900 page | 41 MB / 0.03 s | **16 MB / 0.01 s** |
| Corrupt page | names + skips (per-page strategy only) | names + skips, finishes the volume |
| Volume with no usable pages | needs an explicit guard | refuses correctly |
| Cancellation latency | 250 ms | **1.75 ms**, no residue |
| Per-page progress | needs per-page assembly | **free** via an `io.Reader` wrapper |

Two behavioural notes:
- **Per-image cancellation is built into pdfcpu** — `appendImportedImages` calls `contextutil.Check(c)` inside the image loop. No workaround needed.
- **Per-page progress** is obtained by passing instrumented `io.Reader`s to `api.ImportImages`; 450/450 callbacks fired in strict page order. No page-by-page assembly, no performance penalty.
- **MediaBox differs:** pdfcpu assumes 72 DPI, `img2pdf` assumes 96. Configurable via `pdfcpu.Import.DPI`. **Decide a default during implementation.**

**Backward compatibility proven:** the Go PoC behind a 10-line `manga2pdf.sh` shim passes **all 9 existing CLI tests**. (The root-images-alongside-volumes case had to be implemented; it is in the preserved source.)

Go format support: `bmp, gif, jpeg, png, tiff, webp` (stdlib + `golang.org/x/image`).

### 5.2 ICC profiles — SOLVED

pdfcpu drops embedded ICC profiles on import (`/DeviceRGB` instead of `/ICCBased`). This is **recoverable** using pdfcpu's own public object model: extract the profile from the JPEG's APP2 segments, insert it as a stream, set `/ColorSpace` to `[/ICCBased ref]`.

Verified end to end:
```
source profile : 588 bytes
pdfcpu as-is   : /DeviceRGB — profile LOST
after iccfix   : /ICCBased N=3, 588 bytes, byte-identical: True
                 image stream still passthrough: /DCTDecode
qpdf --check   : PASSED
```
~90 lines. In production this should run **inline during conversion**, not as a post-pass, to avoid a read/write cycle. Preserved at `docs/_spikes/icc/iccfix.go`.

### 5.3 AVIF — SOLVED, but it costs size

`github.com/gen2brain/avif` v0.6.0 builds with `CGO_ENABLED=0` — it carries libavif as WASM and runs it on `wazero` (pure Go). Decoding verified on a real AVIF file.

**Cost: ~9 MB added to the binary.** This is a scope decision, not free. **Open question — see §7.**

### 5.4 Superseded: Python/Qt measurements (kept for reference)

- Conversion strategies on 450 pages / 320 MB: streaming `img2pdf.convert(outputstream=)` 0.56 s / 370 MB; per-page + pikepdf 1.08 s / 364 MB with 250 ms cancellation and per-page progress.
- GTK4+libadwaita vs Qt6/PySide6: startup 428 vs 298 ms (Wayland), RSS 134 vs 103 MB; GTK X11 backend deprecated for GTK5; libadwaita integrates poorly outside GNOME; PyGObject has no binary wheel.
- PyInstaller froze PySide6 with **zero hook fixes**: onedir 178–201 MiB / 206 ms startup; onefile 80.3 MiB / 947 ms (it unpacks 200 MB to `/tmp` on every launch). glibc floor was 2.43 — set by the build host, not by Python.
- Qt runs headless via `QT_QPA_PLATFORM=offscreen`; GTK4 cannot initialise without a display.

### 5.5 TUI framework — recommendation: **raw `tcell/v2`**

Not Bubble Tea. Reasoning, in the order that decided it:

**1. Raw escape passthrough (the decisive criterion for an image pane).**
`tcell` ships `Screen.Tty()` and `Screen.LockRegion(x,y,w,h,lock)`; locked cells report `Dirty() == false` so the renderer never paints over them. The doc comment names the use case explicitly. Verified at byte level on a pty: APC (kitty) and DCS (sixel) each emitted once and **never overwritten for the whole run, including across SIGWINCH**. Same result from inside a `tview` `SetDrawFunc`.

Bubble Tea v2 also passes APC/DCS through (its `ultraviolet` renderer deliberately allows string-type sequences), **but**:
- **OSC is dropped by design → iTerm2 inline images are a hard blocker in Bubble Tea.**
- The payload lives *in a cell*, so it is subject to the diff: the APC was **not re-emitted after a resize**. A terminal that dropped the image on resize would show nothing. Workaround exists (perturb the cell) but it is a workaround.

**2. Cost at 60 fps, 120×40** (pty runs, n=1 each; benchmarks `GOMAXPROCS=1 -count=8`, minimum reported):

| | compose+show | CPU (1 core) | RSS | stripped binary | modules |
|---|---|---|---|---|---|
| tcell | **1.26 ms** | **20.2 %** | 10.4 MB | 2.84 MB | 16 |
| tview | 1.81 ms | 26.4 % | 10.3 MB | 3.19 MB | 18 |
| Bubble Tea (lipgloss) | 6.82 ms | 66.0 % | 16.3 MB | 3.83 MB | 28 |
| Bubble Tea (canvas) | 3.93 ms | 47.1 % | 15.5 MB | — | — |

All three hit 60 fps and stayed responsive to input. The overhead does not buy visuals — the pixel art and palette were identical in all three prototypes.

**3. Architecture fit.** Custom layout, pixel art, an animated mascot and custom indicators are per-cell drawing. `tcell` *is* a per-cell API. Bubble Tea's model is "build a styled string, let the framework parse it back into cells" — you would serialize pixel art to ANSI so the framework can deserialize it.

**4. API stability.** `tcell` has been on v2 since 2020 with an additive API. Bubble Tea v2 went 6 betas → 2 rcs → 11 v2.0.x releases → v2.1.1, and its load-bearing renderer dependency `charmbracelet/ultraviolet` **has no tagged release at all** — the passthrough behaviour above lives in an untagged module.

**Import-path trap, verified directly:**
```
go list  github.com/charmbracelet/bubbletea/v2 → v2.1.1   (misleading)
go build github.com/charmbracelet/bubbletea/v2 → FAILS
   module declares its path as: charm.land/bubbletea/v2
```
Charm moved to a vanity domain mid-major-version. `charm.land/bubbletea/v2` builds.

**`tview` keeps a place** as a drop-in for boring sub-panels (list, input, modal) — it is tcell underneath, so `Tty()` and `LockRegion` work identically. Its liability: animation goes through `QueueUpdateDraw`, which shares a queue with input events. Starvation risk is **reasoned from architecture, not measured**.

**Cost of the recommendation, honestly:** you write the layout yourself. The two-pane + reflow + bordered panes came to ~120 lines of offset arithmetic.

**`vaxis` was NOT evaluated** — it is the one Go library with native kitty-graphics and sixel support built in. If the image pane turns out to dominate the product, it deserves an evaluation.

### 5.6 Terminal image preview

**Strategy: ship the Unicode cell-art renderer as the real renderer; treat every pixel protocol as an optional upgrade.**

**Priority order:** kitty graphics → iTerm2 OSC 1337 → sixel → Unicode cell art. Inside tmux, demote to sixel-or-fallback.

**Detection**, in order: (1) if `$TMUX` is set, ask the tmux binary, never query in-band; (2) env hints (`KITTY_WINDOW_ID`, `GHOSTTY_RESOURCES_DIR`, `WEZTERM_PANE`, `TERM_PROGRAM`, `TERM`); (3) one batched tty query ending with DA1 as a sentinel.

**It cannot hang, structurally:** termios `VMIN=0, VTIME=1` makes `read(2)` unable to block beyond 100 ms — no leaked goroutine wedged in a syscall. DA1 is answered by effectively every terminal, so it terminates the batch early. Restore termios with `defer`. Every failure path returns the half-block tier.
Probe cost measured: konsole **416 ms**, gnome-terminal 218 ms, tmux 217 ms, no tty 0 ms. If 400 ms at startup is too slow, render the fallback immediately and upgrade the pane when the probe returns.

**tmux (Fedora 44, tmux 3.8) — all verified:**
- `#{sixel_support}` = 1 — this build **has** sixel.
- `image_support` empty — **no kitty graphics**; it is on tmux master, in no release through 3.8.
- `allow-passthrough` defaults to **off**.
- **DA1 inside tmux lies**: tmux answers for itself, returning its own sixel flag, not the outer terminal's capability. XTVERSION returns `tmux 3.8`, not the real terminal.
- **The fix:** read `#{client_termtype}` (returned `Konsole 26.08.1`) and `#{client_termfeatures}` (returned `…RGB,sixel,title`). tmux has already probed the outer terminal.
- Cell-size replies are only honest **when a client is attached**; detached, tmux fabricates `80x24`.

**Cell pixel size lookup chain — the fallback is necessary, verified:** `TIOCGWINSZ` ws_xpixel/ws_ypixel (konsole works; **GNOME Terminal returns zero**) → `CSI 16 t` → `CSI 14 t` ÷ grid (**this is what saves VTE** — it answered 720×480 → 9×20, matching konsole) → assume 8×17. Never divide by zero.

**On SIGWINCH:** re-read `TIOCGWINSZ`, **re-query `CSI 16t`/`CSI 14t`** (cell pixel size changes on font-size *and* monitor-DPI change), delete old placements by ID, recompute fit, rescale from the original decoded image. Debounce ~100 ms — a drag-resize produces a storm. Skipping the cell-size re-query is the classic bug where the image creeps out of the pane.

**Clearing:** kitty has real delete commands (`a=d`, `d=i` keeps data, `d=I` frees it); iTerm2 has none (images are cell-attached — erase the cells); sixel erase semantics are per-terminal and buggy, budget for a full pane repaint; cell art clears like text.

**Library:** `github.com/BourgeoisBear/rasterm` v1.1.2 for kitty/iTerm2/sixel encoding. MIT. **CGO-free status compile-verified here**: builds with `CGO_ENABLED=0`, dependencies are only `x/sys` and `x/term`, no `import "C"`; `KittyWriteImage` and `ItermWriteImage` both encode successfully.
**Avoid:** `ploMP4/chafa-go` (GPL-3.0, `dlopen`s libchafa — incompatible with a static binary); `floatpane/termimage` (contradictory CGO claims); `srlehn/termimg` (self-described experimental, 45 dependencies including X11 and audio).

**The cell-art fallback should be hand-rolled.** Every existing Go option, including `charmbracelet/x/mosaic`, picks glyphs by luminance thresholding, which thickens manga line art. The spike's renderer uses exact glyph selection (enumerate all subpixel partitions, minimise luma-weighted squared error), averages in **linear light**, and downscales with CatmullRom. Quality by RMSE (lower better):

| mode | 60×45 | 100×70 |
|---|---|---|
| half | 0.178 | 0.164 |
| quadrant | 0.162 | 0.146 |
| **sextant** | **0.150** | **0.136** |

Use sextants when the font has U+1FB00–1FB3B, quadrants otherwise. Watch the encoding holes at masks 21/42 (left/right half block live in Block Elements, not the sextant range) — getting this wrong garbles every glyph above 21.

> ### ⚠ Layout constraint — decide before the layout is fixed
> **~100 columns is the threshold where a manga page becomes *readable* rather than merely *recognisable*.** Measured by rendering the ANSI back to PNG and inspecting it:
> - 40×30 — panel layout only
> - 60×45 — layout, bubbles, screentone clear; **dialogue not readable**
> - 80×56 — dialogue borderline
> - **100×70 — dialogue readable**
>
> On a typical 200-column terminal, a half-width preview pane lands right at the edge. CJK glyphs are denser than Latin and will likely need **more** than 100 columns. This is a layout requirement, not a tuning problem — gamma and auto-contrast did not fix 60×45.

Render performance: 35–58 ms per render for JPEG, 180–340 ms for a 16-bit grayscale PNG, dominated by CatmullRom. Cache the decoded image as RGBA once and rescale from that.

**Verified locally:** Konsole 26.08.1 answers the kitty graphics query `OK` **and** DA1 sixel (handshake only — rendering not tested). GNOME Terminal / VTE 0.84.1: neither kitty nor sixel, zero `TIOCGWINSZ` pixels, `CSI 14t` works.

**NOT verified — no such software on this machine:** kitty, WezTerm, Ghostty, foot, Alacritty, iTerm2, Apple Terminal, Windows Terminal. **macOS entirely untested.** Kitty-through-tmux-passthrough untested.

> **Superseded 2026-10-31 (§14.3):** "whether any protocol actually renders" is
> no longer untested. Kitty graphics and sixel were both driven to a real
> Konsole 26.08.1 and screenshotted, as raw escapes and through the finished
> preview screen. iTerm2 remains untested for want of the software.

### 5.7 Cross-platform distribution

`CGO_ENABLED=0` cross-compilation of the conversion core, all succeeded:

| target | size | format |
|---|---|---|
| linux/amd64 | 10.7 MB | ELF, **statically linked** |
| linux/arm64 | 9.9 MB | ELF, statically linked |
| darwin/amd64 | 10.9 MB | Mach-O |
| darwin/arm64 | 10.1 MB | **Mach-O 64-bit arm64** |
| windows/amd64 | 10.9 MB | PE |

> **These binaries were BUILT, not RUN.** No macOS machine was available. Do not claim macOS support until someone executes one. The Go toolchain producing a valid Mach-O is necessary but not sufficient.

The CLI binary needs no system libraries at all (fully static). **A TUI binary will too** — `tcell` is pure Go. This is the key advantage over the Python/Qt path, which could never produce a static binary.

---

## 6. Decisions made

| Area | Decision | Status |
|---|---|---|
| Language | Go | owner-approved |
| Architecture | Shared Conversion Core; CLI + TUI on top; Core framework-agnostic | owner-approved |
| PDF engine | `pdfcpu` v0.16.4 | validated, recommended |
| ICC profiles | Restore inline during conversion | solved, recommended |
| AVIF | `gen2brain/avif`, CGO-free, +9 MB | solved; **inclusion is an open question** |
| TUI framework | raw `tcell/v2`, `tview` for sub-panels | **recommended, needs approval** |
| Image preview | cell art as the real renderer; kitty/iTerm2/sixel as upgrades; `rasterm` for encoding | **recommended, needs approval** |
| Visual concept | Ink & Paper v1 | owner-approved (concept, not a freeze) |
| CBZ | in MVP | owner-approved earlier |
| CBR | deferred | owner-approved earlier |
| Tablet downscaling | deferred to a later version | owner-approved earlier |
| CLI compatibility | `manga2pdf.sh <dir>` keeps working; 9 tests stay green | owner-approved |

---

## 7. Open questions — require owner approval

**Still open:**

1. **AVIF in the MVP?** It works CGO-free via `gen2brain/avif` but adds ~9 MB
   to every binary. Manga is rarely AVIF. Not implemented.
2. **MediaBox DPI.** The output uses pdfcpu's default (72). The owner's
   reference PDFs use img2pdf's 96 DPI convention, which changes the page box
   but not the pixels. Nobody has reported a problem on the iPad, so this is
   recorded rather than changed.
3. **macOS verification.** The binaries build and are genuine Mach-O; no Mac
   has run one. Shipping them as build-only is honest but unproven.

**Answered since this list was written:**

| Question | Answer |
|---|---|
| TUI framework | raw `tcell/v2` — owner-approved |
| Preview pane width | compact preview only; no full-width reading mode — owner-approved |
| MVP scope freeze | Stage 2 approved as specified |
| `.gitignore`, preserved spikes | committed |

---

## 8. Next steps

Stages 2–5 are delivered and the first acceptance cycle is closed, so the plan
this section once held is history. What remains is in §11 (*Next*), §12
(*Still open after this cycle*) and §7 (*Still open*).

The live task list — what is being worked on now and what comes after — is in
the Obsidian handoff, not here.

---

## 9. Working agreement

The permanent rules — role and autonomy, the workflow, what needs approval, the
dependency rules, git conventions, how the owner's files are handled, and the
language of communication — live in **[`AGENTS.md`](../AGENTS.md)** at the
repository root. That file is the entry point for every session; this document
is the engineering record behind it.

Two points worth repeating here because they shaped what is written below:

- **Measure, do not estimate.** Every number in §5 and §11 was produced by
  running something. Where a claim is documented rather than verified, it says
  so.
- **Built is not running.** The macOS binaries in `dist/` have never been
  executed, and nothing in this document claims otherwise.

---

## 10. Artifacts and preserved code

**Prototypes (hosted):**
- TUI concept, 6 screens — https://claude.ai/artifact/6aYRmV56T4A8qJez3LYzP2
- Superseded Qt GUI concept, 7 screens — https://claude.ai/artifact/7K3cnuSz5oDhVLsNosz5YD

**Preserved spike sources** — in this repo under `docs/_spikes/`. These are **spike artifacts, not product code**; they exist so the next session does not have to re-derive the findings.

| path | what it proves |
|---|---|
| `go-core/goconv.go` | Go CLI PoC — scan, natural sort, volume detection, per-page error isolation; passes all 9 existing tests behind a shim |
| `go-core/cancel_test.go` | cancellation latency 1.75 ms, no residue |
| `go-core/progress_test.go` | per-page progress via `io.Reader` instrumentation, 450/450 in order |
| `icc/iccfix.go` | ICC profile restoration, byte-identical |
| `termgraphics/probe.go` | terminal capability detection that cannot hang |
| `termgraphics/cellart.go` | the cell-art fallback renderer (exact glyph selection, linear light, sextants) |
| `tui/tc.go`, `tui/tv.go`, `tui/bt.go` | the three TUI prototypes the comparison is based on |
| `tui/harness.py` | pty driver: raw byte capture, programmatic keys, real SIGWINCH, CPU/RSS sampling |
| `impl.py`, `validate.py` | PDF equivalence harness — page order, geometry, embedded-stream hashes |

**Test data:** `Omoide Emanon/` — 174 MB, 77 real manga pages, kept in the working tree for development testing and excluded via `.gitignore`.

**Lost with the session:** the scratchpad at `/tmp/claude-1000/<session-id>/scratchpad/` held build outputs, fixtures and raw measurement logs. Everything load-bearing has been copied into `docs/_spikes/`; the rest is reproducible from the commands in this document.


---

## 11. Implementation status (2026-10-31)

Stage 2 was approved and Stages 3-5 were carried out on branch `feat/go-rewrite`.

### What exists

| package | role |
|---|---|
| `internal/core` | scan, plan, convert, compression profiles, SSIM gate. No UI dependencies. |
| `internal/cli` | the command line |
| `internal/tui` | the terminal interface (tcell) |
| `cmd/manga2pdf` | one binary: a source argument converts, no argument opens the interface |
| `manga2pdf.sh` | wrapper preserving the original invocation and exit codes |

### Decisions taken during implementation

- **Resampling keys off the short edge, not the long one.** Keying off the long
  edge shrank an ordinary 1280x1830 page to 840 px wide — a third of the
  horizontal resolution that carries lettering. Floor: 1000 px short edge.
- **Profiles enforce their quality rather than assume it.** Every lossy
  candidate is scored with SSIM against its source and rejected below the
  profile's target. A quality number alone proves nothing: jpegli's scale is not
  libjpeg's, and palette thinning has no quality number at all.
- **Candidates climb a ladder, most aggressive first**, stopping at the first
  that clears the bar, so each page is compressed as hard as it individually
  tolerates.
- **Which ladder runs depends on the source.** An already-quantised palette page
  is larger as a JPEG at every quality setting, so that path is skipped for it.
  Palette thinning is the only lever that helps such pages.
- **Pages encode in parallel** over a bounded pool (4 workers — the bound is
  really a memory bound). A 77-page volume went from 87 s to 17 s.
- **`ErrNoImages` is a distinct sentinel** so the CLI can exit zero on a source
  with nothing convertible, which is what the original did and what its test
  suite asserts.

### Measured on the real corpus (77 pages, 39.9 MB)

| profile | output | vs the reference PDF | time | peak RSS |
|---|---|---|---|---|
| original | 41.6 MB | 104% | 5.6 s | 367 MB |
| balanced | 38.1 MB | 95% | 17.1 s | 566 MB |
| compact | 28.9 MB | 72% | 20.5 s | 726 MB |

Legibility was checked by rendering the same Cyrillic dialogue page from each
profile and comparing: balanced is indistinguishable from the source, compact is
slightly bolder but sharp.

### Tests

- 30 Go tests across core and TUI, `-race` clean, `go vet` clean.
- The original nine-test shell suite passes unchanged.
- `TestProfiles_MeetTheirQualityTargetsOnRealManga` calibrates against the real
  manga in the working tree and skips when it is absent.
- The TUI is driven headless through tcell's simulation screen, and was also
  driven end to end in a real terminal through tmux.

### Known limitations

- **Peak RSS is high** — 726 MB for a 40 MB volume on the compact profile.
  pdfcpu holds the whole document in memory, and parallel encoding adds to it.
  A much larger volume could be uncomfortable on a small machine.
- **`original` is ~4% larger than img2pdf's output** on palette PNG sources
  (41.6 vs 39.9 MB). pdfcpu's Flate is slightly less efficient there. Both are
  lossless; only the container differs.
- **ICC profiles are not yet restored.** pdfcpu drops them on import; the fix is
  proven in `docs/_spikes/icc/iccfix.go` but is not wired into the pipeline.
- **macOS binaries are built but never executed.** No Mac was available.
- **Archive pages have no thumbnails** in the interface — they would need the
  zip reopened per page.
- The interface has the approved layout and the mascot, but not yet the full
  animation set from the identity sheet.

### Next

1. Restore ICC profiles inline during conversion.
2. Reduce peak memory — stream pages into the PDF instead of buffering a volume.
3. Thumbnails for archive sources.
4. Verify a macOS binary actually runs.
5. The remaining animations and transitions from the identity sheet.

---

## 12. Acceptance cycle 1 (2026-10-31)

Manual acceptance testing of the implemented TUI found four defects. All four
had a single chain of causes behind them, and the fixes are below.

### What actually went wrong

The source that was converted was the **repository root**, not the manga
folder. Everything else follows from that:

- The output folder is `<source>-PDF`, so the PDFs went to
  `/home/cosmo/Git/manga2pdf-PDF` — a sibling of the repository, outside it,
  and nowhere the deleting was happening. Deleting the PDFs that *were* visible
  therefore changed nothing, which made a correct collision check look like a
  stuck cache.
- `Pixel Cat Manga Portal.png` sits loose in that root. Images lying directly
  in the source root become a volume named after the folder, so the logo became
  `manga2pdf.pdf`. The scanner was doing exactly what it was written to do; the
  rule was wrong, not the code.
- The collision message read `use --force to replace it` — a command-line flag
  offered to someone in an interface that has no command line. There was no way
  to act on it at all, which is what made this a blocker rather than a nuisance.
- The result screen counted a skipped *volume* among skipped *pages*, and
  printed `DONE` over a run that wrote nothing.

### Fixes

| | |
|---|---|
| **Output name carries the quality** | `Vol01_balanced.pdf`. The same volume converts twice without the second result replacing the first. `--names plain` keeps the original names; the compatibility wrapper passes it. |
| **Collisions are a question, not a refusal** | `core.Conflict` is `Skip`, `Replace` or `Rename`. The interface asks once, up front, listing how many files are in the way: `r` replace · `k` keep both · `s` skip · `esc` cancel. Nothing is ever overwritten without that answer. |
| **The output folder is editable in place** | `o` turns the OUTPUT row into a field: `tab` completes an existing path, `^w` goes up a level, `~` expands. `core.CheckOutput` says whether the folder exists, will be created, or cannot be used — by trying a write, not by reading mode bits — and the row shows that before anything starts. |
| **The plan names every file it would write** | Each volume shows `→ Vol01_compact.pdf`, marked when that file is already there, so the question at the end is never a surprise. |
| **Loose root images are offered, not assumed** | A volume built from images lying directly in the source root alongside volume folders starts unselected, and the screen says why. This is a structural rule — manga pages are free to be named `logo.png`, so no name heuristic would be safe. The command line still converts everything under the folder it was given, which is its documented contract and the ninth legacy test. |
| **The result screen states the outcome** | `core.Outcome` is `Complete`, `Partial` or `Nothing`, and the heading says which. Volumes and pages are counted apart, and conflicts apart from failures. |
| **A rescan on the way back to the plan** | `n` after a conversion rescans the source, so files added or deleted since are picked up. Selections and the chosen output folder survive the rescan. |

### Two fixes that were not in the report

- The event loop ignored its context, so with the output field open there was
  no key that could end the interface. A cancelled context now posts a quit
  event.
- The command line's per-page counter rewrites its own line, which in a
  redirected log became one line per page. It reports once per volume when
  stdout is not a terminal.

### Verification

- 24 new tests: 16 in `internal/core/output_test.go` (naming, conflict
  policies, the result model, the output check, the scanner rule) and 8 in
  `internal/tui/acceptance_test.go` (each reported defect driven through the
  interface as keystrokes).
- 56 Go tests in all — 43 in core, 13 in the interface. `-race` clean,
  `go vet` clean.
- The nine legacy shell tests still pass, unchanged.
- The whole flow was driven in a real terminal through tmux: convert → convert
  again → the question → keep both → skip → `NOTHING WRITTEN` → edit the output
  folder → create it → convert into it.
- Real manga unchanged: balanced 38.1 MB, compact 28.9 MB on part 1 — the same
  numbers as before the change.

### Still open after this cycle

- A folder containing `.cbz` files alongside extracted folders converts only
  the folders; archives are volumes only when one is opened directly. Nobody
  has asked for the other behaviour, so it is recorded rather than changed.
- Everything in §11's limitations stands: peak memory, ICC, the unexecuted
  macOS binaries, archive thumbnails, the remaining animations.

---

## 13. Phase A — technical reliability (2026-10-31)

Approved as the first of three phases: reliability, then functional UX, then
visual polish. The owner's instruction for this phase was explicit about
priorities — **conversion and compression speed come first, minimal memory
does not**; no arbitrary RAM target was to be adopted, and a strategy was to
be derived from measurement.

### 13.1 ICC profiles — integrated

pdfcpu's image import drops an embedded ICC profile and writes `/DeviceRGB`.
The profile is now carried from the source page into the PDF image object.

Both halves had to move into one place:

- The profile belongs to the **source**, so it survives a profile re-encoding
  the pixels. A page converted at `compact` still gets the colour management
  the scan declared.
- Attaching happens **while the page is built**, not as a pass over the
  finished file. `api.ImportImages` was replaced by the same sequence it runs
  internally — `CreateContextWithXRefTable`, `CreateImageResources`,
  `AppendPageTree`, `api.Write` — with the profile inserted between embedding
  and page assembly. The alternative, patching afterwards, costs a full read
  and write of the PDF.

**The profile is attached only when its declared colour space has the same
component count as the image.** A three-component profile on a one-component
image is not a partial loss, it is a wrong instruction: the page would be
rendered wrong rather than merely unmanaged. Greyscale conversion inside the
lossy profiles is exactly the case this guards.

Sources: JPEG `APP2` (reassembled across chunks) and PNG `iCCP` (zlib, read
through a 16 MB limit so a crafted file cannot ask for unbounded memory).
Exif-only profiles are not read; no page in the corpus has one.

Verified end to end on a real manga page carrying a real 2576-byte profile:
poppler reports colour space `icc`, the profile is byte-identical inside the
PDF, and the image stream is still `jpeg` — the passthrough guarantee holds.
**The owner's corpus itself carries no profiles** (163 pages, zero), so this
is proven by test and by injection, not by his own files.

### 13.2 Page geometry — 96 DPI restored

Measured, not assumed:

| | page box for an 800×1007 px page |
|---|---|
| the original tool (`img2pdf`) | 600 × 755.25 pt |
| pdfcpu as it was being used | 800 × 1007 pt |

pdfcpu's `Pos: Full` writes the pixel count straight into the MediaBox, which
*is* 72 DPI, and ignores its own `DPI` setting on that path. The owner's
reference PDFs are 600 × 755.25. The pages themselves declare nothing: JFIF
`units=0` means the density numbers are an aspect ratio, so `img2pdf` fell
back to its 96 DPI default.

Decision: **honour what the image declares, fall back to 96.** 72 bought
nothing and made every page 33% larger in physical size than the owner's own
reference. Declared resolutions now read from JFIF `APP0` (dots per inch and
dots per centimetre) and PNG `pHYs`.

The box is computed from the **source** dimensions, so a resampled page keeps
the physical size of the page it came from: profiles stay interchangeable on a
reader that honours page size. Confirmed against the owner's reference:
identical `600 x 755.25 pts`, poppler reports 96×96 ppi.

### 13.3 Resource strategy — measured, not targeted

The study lives in `internal/core/perf_test.go` and runs on the owner's real
volume with `-perf`. Each configuration runs in a process of its own, because
peak RSS is a high-water mark that never comes back down.

77 pages / 39.9 MB, compact profile, 8 cores:

| workers | wall | CPU | peak RSS |
|---|---|---|---|
| 1 | 18.3 s | 18.7 s | 452 MB |
| 2 | 16.5 s | 24.8 s | 674 MB |
| 4 | **14.0 s** | 30.1 s | 757 MB |
| 6 | 13.8 s | 38.8 s | 908 MB |
| 8 | 14.0 s | 45.2 s | 1327 MB |

**Four workers is the knee.** Past it wall time is flat inside measurement
noise while CPU rises by half and footprint by three quarters.

Garbage-collector headroom is not a speed lever here — GOGC 50/100/200/400 all
land within 6% of each other on wall time while the peak ranges 641 MB to
1844 MB. The default is left alone.

A soft limit is nearly free where it matters: `GOMEMLIMIT=512MiB` at four
workers ran within 1% of unconstrained time at 521 MB peak. At 256 MiB the
limit is below the live working set, so it stops holding the peak down and
only makes the collector thrash (296 cycles against 33) — useful as survival,
not as a target.

Passthrough (`original`) peaks at ~350 MB and is indifferent to worker count:
that is the floor, made of the PDF under construction and the finished pages
waiting to enter it, not of encoding.

**The policy that follows**, in `internal/core/resources.go`:

- Workers default to `min(GOMAXPROCS, 4)` — the measured knee, not the core
  count.
- The budget is 70% of the kernel's `MemAvailable`. It only ever *lowers* the
  worker count: `(budget − 350 MB) / 100 MB`, floor 1. An unknown amount of
  memory is not a reason to run slowly, so an unreadable `/proc/meminfo`
  (every non-Linux target) leaves everything at the fast setting.
- The binary sets a soft heap limit to the same budget, and never overrides a
  `GOMEMLIMIT` the user set. On the development machine the limit lands far
  above the working set and never engages.

### 13.4 The encoding ladder — 32% faster, byte-identical output

A CPU profile showed the compact profile spending 34% of its time in
`compress/flate` and 16% in greyscale conversion. The corpus is 72 PNG to 5
JPEG, so the palette ladder dominates, and it was paying twice for nothing:

- Every candidate was **encoded, then decoded again** so the quality gate
  could score it. PNG is lossless, so the decoded candidate is pixel for pixel
  the image that was encoded. The gate now scores the reduced image directly
  and encodes only what passes.
- `grayOf` went through `At()` per pixel. An indexed page has at most 256
  distinct colours, so the luma of each is now computed once into a lookup
  table — bit-identical by construction. A JPEG's `Y` plane *is* this luma, so
  it is copied rather than reconstructed through RGB.

| compact, 4 workers | wall | CPU |
|---|---|---|
| before | 20.6 s | 56.7 s |
| after | 14.0 s | 30.1 s |

**Equivalence was proven, not assumed**: a throw-away test ran the old ladder
and the new one over every page of the real corpus at both lossy profiles —
141 page/profile pairs, zero differences in the chosen bytes.

Output sizes against the calibration baseline: original +0.00%, balanced
+0.09%, compact +0.20%. `TestProfileOutputSizesHaveNotDrifted` now fails on
more than 5% drift in either direction.

Conversion is deterministic in content: two runs of the same volume produce
byte-identical image streams; the 68 bytes that differ are pdfcpu's `/ID` and
creation date in the trailer.

### 13.5 Cancellation and leftovers

Measured in the product, not in the spike — cancel to return:

| profile | latency |
|---|---|
| original | 0.36 ms |
| balanced | 123 ms |
| compact | 99 ms |

The bound is one page's encoding, which is where the workers check. Locked by
`TestCancellationRespondsPromptly` at a deliberately loose 2 s, and by
`TestCancellationKeepsVolumesAlreadyWritten`: cancelling means stop, not undo,
so a volume already written stays on disk and in the report.

Two leftover defects, both found by observation rather than by review:

- **SIGHUP was not handled.** Closing a terminal or ending a tmux session
  hangs up every process in it; the run died mid-write and left the `.partial`
  file behind. Found by doing exactly that while taking screenshots. Now
  cancels like Ctrl-C, verified against the real binary: output directory
  empty, exit code 1.
- **An orphaned `.partial` was never cleaned up by anyone.** A run killed
  outright cannot run its own cleanup. `Convert` now sweeps them before it
  starts — restricted to regular files in its own output folder whose names
  begin with a volume name from this plan and end in `.pdf.partial`. A blanket
  `*.partial` sweep would be a cheaper rule and a worse one: the working tree
  holds the owner's manga and PDFs.

### 13.6 State after Phase A

`go vet` clean, `go test -race ./...` clean, 75 Go tests, the nine legacy shell
tests unchanged and passing.

Answered since §7 was written:

| Question | Answer |
|---|---|
| MediaBox DPI 72 vs 96 | 96, with declared resolutions honoured — §13.2 |
| ICC restoration | integrated inline — §13.1 |
| Peak memory | characterised and governed by policy, not by a target — §13.3 |

Still open, unchanged: AVIF (deferred beyond this MVP by the owner), macOS
binaries built but never executed, `.cbz` beside extracted folders.

New and recorded rather than fixed:

- **`internal/core/perf_test.go` is a measurement harness, not a guard.** It
  does not run without `-perf` and asserts nothing; the guards are the size
  baseline and the SSIM targets.
- **The memory policy is Linux-only.** `MemAvailable` has no portable
  equivalent; on macOS nothing is constrained, which is what the code did
  before the policy existed.
- **Peak RSS still scales with volume size**, because the finished pages and
  the PDF under construction both hold them. The overlap was halved — the
  pages are released as they enter the document — but removing the term
  entirely would mean streaming into a PDF writer that does not keep the
  document in memory, which pdfcpu is not.

---

## 14. Phase B — functional UX

Six screens, built in order. B0 (the adaptive frame) and B1 (the source
browser) have shipped; B2–B6 have not.

### 14.1 B0 — the frame adapts to the terminal and to real names

Two defects that had been there from the first draft, both found by running
the interface rather than by a test:

- **Every width was counted in bytes.** That puts a truncation boundary
  through the middle of a character, and draws a pane at half the width a CJK
  name actually occupies. All measurement now goes through
  `runewidth.StringWidth` (`internal/tui/layout.go`), and the cursor in
  `App.text` advances by the width of what was drawn.
- **Truncating the tail made volumes indistinguishable.**
  `omoide_emanon_part1_[kumo]` and `omoide_emanon_part2_[kumo]` rendered as
  the same row, which makes the list unusable for the one thing it is for.

The geometry is computed per repaint from the terminal size and from what is
being shown (`planLayout`, `browseLayout`): the left pane asks for the width
its longest name and largest count need, clamped by a floor, a share of the
window, and what the right pane must keep. The thumbnail is the largest ladder
entry that still fills the grid. The key bar drops hints that do not fit but
never the way out.

Verified live at 60x18, 80x24, 115x32 and 200x50, and in tests through the
simulation screen at the same sizes.

### 14.2 B1 — the source browser

Two panes: the listing, and what was found inside the row under the cursor —
`DETECTED STRUCTURE` and `WILL PRODUCE`, as in the concept.

**Nothing on the screen waits on the disk.** Describing a folder means
walking it, which is anything from instant to seconds on a network share, so
it happens off the event loop under rules `internal/tui/scanner.go` exists to
keep:

| rule | how |
|---|---|
| moving the cursor returns at once | `look` only reads what is already known and schedules the rest |
| passing through a listing starts nothing | a 120 ms rest, restarted on each move; key auto-repeat delivers rows every ~30 ms |
| one walk at a time | a single worker owns the walking — a property of the shape, not of the timing |
| an abandoned walk stops | its context is cancelled when the cursor leaves; `core.Scan` notices between directories |
| a late answer is thrown away | a sequence number retires it; filing it would caption the wrong folder |
| answers go out of date | 30 s, because what the pane shows is what the next screen converts |
| memory is bounded | at most 64 plans, oldest dropped |

The 30-second lifetime is the one that matters for correctness rather than
for feel. `Enter` **takes over** the description the browser already built
instead of walking the folder again, so a stale description would convert a
volume as it was — missing pages that arrived since. The cache exists so that
moving down a listing and back up does not walk the same folders twice, and
that happens in seconds.

`Enter` on a folder that has not been described yet does not scan on the event
loop. The open is remembered, the browser stays put showing the spinner it was
already showing, and the transition happens when the answer lands. Moving on
abandons it.

**The listing's metadata column is one directory read per visible row**
(`internal/tui/shapes.go`), never a walk: folders, or pages, or an archive's
size. Only the rows about to be drawn are asked about, so a folder of a
thousand entries costs what the few dozen on screen cost.

**New in core**, because the browser must not keep its own idea of these:

- `Volume.Chapters()` — the sub-folders the pages came from, in reading order.
- `Volume.Unreadable()` — pages that cannot become a PDF page. A zero-byte
  file is the case that happens: an interrupted download. The structure tree
  marks the volume `⚠` and the produced tree says `1 page skipped`, and the
  page count under `WILL PRODUCE` is what the file will hold, not what the
  folder holds.
- `core.IsPage`, `core.IsArchive` — so the browser and the converter cannot
  disagree about what counts as a page.

**Name shortening now compares each name with the one most like it**
(`distinguishing` in `layout.go`) rather than with all of them at once. A
listing holds `notes` beside two volumes that differ in their last character;
a rule about what every name shares gives up the moment one unrelated name
joins the list, and both volumes render as the same row again.

Known and deliberate:

- The size under `WILL PRODUCE` is the **source** size, labelled as such in
  the column legend. The output size is not knowable before converting, and a
  figure derived from a measured ratio would be a guess presented as a fact.
- Unreadable is a structural test — a zero-byte file — not a decode. Scanning
  reads directory metadata only; opening every page to find out whether it
  decodes would cost as much as converting.

### 14.3 B3 — the three-tier page preview

`p` on the plan screen opens one page as large as the terminal can show it,
drawn with the best of four renderers the terminal turns out to support. The
point of the screen is judging readability — a profile's SSIM target says a
page is close to its source, and this says whether the lettering can still be
read — so the page is shown as it is. No contrast stretching, no sharpening: a
preview that flatters the page answers the wrong question.

**`internal/tui/termimg` is the whole of it**, and it depends on nothing from
the interface, so the probe and the renderers are testable without a terminal
and reusable by a third front end.

#### What was verified, and how

The research in §5.6 ended with "whether any protocol actually *renders* is
untested". It is no longer.

| | how | result |
|---|---|---|
| the probe | run in a real tty and inside tmux | matches §5.6 exactly: tmux answers XTVERSION as itself, reports its own sixel build, and leaves `client_termtype` empty when detached — so the policy chooses cells |
| kitty graphics | driven to Konsole 26.08.1, screenshotted | renders, sharp, full colour |
| sixel | same | renders; 64 greys, no banding, screentone intact |
| cells | reconstructed back into a PNG at a terminal's cell size | panel layout and bubbles clear at 100 columns; dialogue readable at 3× zoom |
| the preview screen | the whole interface driven in Konsole by `TestLiveHere` | the page sits inside the frame, `t` cycles renderers, the old image is removed with no ghost, a resize removes it and redraws |

Three harnesses exist for this and are skipped unless asked for: `TestProbeHere`
(what is this terminal), `TestShowHere` (draw a page here), `TestContactSheet`
(draw a page back into a PNG), and `TestLiveHere` in `internal/tui` (run the
whole interface on this terminal, pressing a given list of keys).

#### Decisions

**kitty is encoded here rather than by `rasterm`.** Without `q=2` the terminal
answers every transmission with `ESC _ G i=… ; OK ESC \`, and that answer
arrives on the tty *as input*. In a full-screen interface tcell is reading the
tty and would make what sense it could of it — so an image appearing would
press keys. Verified in Konsole: the reply is there without the flag and gone
with it. `rasterm`'s API fixes the control fields, so the forty lines are
written out.

**`rasterm` v1.1.2 is kept for sixel and iTerm2.** Still the latest release;
MIT; it adds exactly one module and no new transitive ones (`golang.org/x/term`
was already there through tcell). Its sixel encoder is the part worth not
writing. Its own capability checks are not used — they read environment
variables only, and say so in their comments.

**The cells tier draws quadrants, not half blocks.** Block Elements have been
in Unicode since 1.0, so quadrants are exactly as safe as half blocks and
measurably closer to the page (rms 0.1776 against 0.1959 on a real page at
100 columns). Sextants are closer again (0.1623) but come from Unicode 13, and
a page drawn in tofu is worse than a slightly coarser one; they wait for the
font-coverage detection in C3.

**A grey page gets the whole sixel table as greys.** Sixel is paletted, and a
manga page has no colour to spend the table on; 64 greys is below what a scan's
own noise shows and a quarter the bytes of a full table. Only a page with real
colour in it pays for a colour cube, and that one is dithered.

**The probe runs before the screen starts.** Two readers on one tty means the
replies go to whichever wins, so it is asked while the program still owns the
terminal — a fifth of a second at worst, once. On a resize the cell size is
re-read from `TIOCGWINSZ` through tcell's own tty rather than re-queried, for
the same reason. Skipping that re-read is the classic bug where the image
creeps out of its pane.

**Placement.** The image is written straight to the tty *after* tcell has
painted, into a region locked with `LockRegion` so tcell leaves it alone from
then on. kitty is told to delete its image by id; sixel and iTerm2 have no such
command, so the cells they covered are repainted instead.

Cost: the binary grew 104 KB, about one per cent.

Known and deliberate:

- **Under tmux the pixel protocols are not used**, even with
  `allow-passthrough` on, because tmux does not redraw or scroll them
  correctly. Sixel is the exception and only when the tmux server was built
  with it *and* tmux's own probe of the outer terminal reports it. Cycling by
  hand does not offer kitty or iTerm2 in there: a switch that produces garbage
  is not a choice.
- **iTerm2 is still unverified** — there is no such software on this machine,
  on either platform.
- **Reading a page out of an archive opens the archive for that page.**
  Converting does not; it reads a whole volume in order. A preview reads
  whatever the reader is looking at, one page at a time and at human speed.

### 14.4 Staleness, measured properly

`Plan.Stale()` first watched directory time stamps alone. Asked to check what
that actually caught, it caught less than it looked like:

- **A page rewritten in place was invisible.** 67 bytes replaced by 4096 under
  the same name: the directory's time was unmoved and the plan went on saying
  67. Worse, a page truncated to nothing stayed unflagged — so the plan
  promised a page the conversion was about to skip.
- **A directory's time stamp is written from a coarse clock.** Measured here:
  **200 of 200** create-and-remove pairs left it unmoved. A page appearing or
  disappearing within a tick of the scan was simply not seen, and the test that
  claimed otherwise was passing on timing.

So the check is now two things, neither of them a guess:

| what can change | how it is caught |
|---|---|
| which pages there are | every watched directory is **counted** again — one directory read, and no clock involved |
| what each page is | every page's size and time stamp, compared with the scan's |
| a page's content, with size and time stamp both unchanged | **not caught**, deliberately: telling that apart means reading every page to hash it, which costs what converting costs, and nothing that happens on a disk by itself preserves both |

**This is exactly as strong as scanning the source again**, because a scan
reads nothing about a page that is not compared here: a path, a size and a
time stamp. Measured on the real 77-page volume it costs **110 µs** against
**269 µs** to rescan — the same answer for 40% of the work, paid once, when a
front end asks.

### 14.5 `--tui`

`manga2pdf --tui <source>` opens the interface on a source instead of
converting it. A source on its own still converts: that is the original tool's
whole behaviour and the nine shell tests are its contract.

It exists because there was no way to open the interface on a particular
volume, which made testing the interface against real manga awkward — and
awkward enough that it was done wrong, converting a volume by accident. The
quality and the output folder are chosen on screen, so the conversion options
are not read when it is passed.

### 14.6 B2 — the conversion plan

The screen that was already there, told to say the things the concept's first
board says and the things the owner asked for.

**What will be lost is said twice.** A volume with a page that cannot be read
carries `⚠` in the list, where the choice is made, and the pages pane names the
page — `⚠ 003.jpg unreadable — will be skipped`. One column in the list carries
one mark, and a page that will be lost outranks a file that will be asked
about: the second is a question, the first is a loss.

**The source row describes the source and the summary describes the output.**
`3 volumes · 412 pages · 287 MB` for what was found, and under the list
`selected 3 of 4` with `output 412 pages · 287 MB` for what was chosen. They
were previously one row that mixed the two, counting all the volumes but only
the selected pages.

**The pages pane says what the volume is made of** — `Ch001 … Ch012 · 148
pages` — from `Volume.Chapters()`. The volume's name is on the left and lit up,
so the room goes to the chapters rather than repeating it.

**The notes on the right of the grid are placed most important first**, each
from the edge inward, and what no longer fits is dropped. A page that will be
lost is therefore never the one that falls off; the renderer the preview would
use yields to it.

#### Thumbnails: quadrants, archives, and three measurements

They are drawn with the cell renderer from B3 rather than their own half-block
code. Three things came out of that:

**Archives now have thumbnails at all.** They went through `core.ReadPage`, so
a `.cbz` is no longer a grid of empty placeholders — which is what the owner's
own `.zip` volumes showed until now.

**Resampling was costing two thirds of a second a thumbnail.** A filter's cost
grows with how far it reaches, and reducing a scanned page to twenty cells
makes it reach across hundreds of source pixels per output pixel. Halving the
image down first — a handful of passes over ever-smaller images, the whole
chain about twice the first — leaves the filter a reduction it can do in one
reach. Laying the image out flat before halving matters as much: reading a
pixel out of a JPEG's three planes converts it from Y′CbCr every time, four
times per output pixel.

| per thumbnail | before | after |
|---|---|---|
| turning a 1280×1885 JPEG into cells | 143 ms | 20 ms |
| a 4045×1800 JPEG | 397 ms | 67 ms |
| a 1280×1830 palette PNG | 40 ms | 31 ms |

**Decoding is now what is left**, and it is not ours: 86–254 ms for a JPEG
against under ten for a palette PNG. A screenful of twelve is therefore a
second or two of placeholders built one at a time, which is the first
impression of the plan screen — so they are built on four workers and measured
at **442–483 ms**. The cost is memory, briefly: a 4045×1800 page is about 11 MB
decoded and 29 MB again while it is laid out flat, so four at once can hold
something over a hundred megabytes for a moment. That is the trade this product
has already chosen.

#### Two tests that were passing on timing

Both were waiting for a word that appears before the work behind it finishes.
One counted half-block runs to decide whether a wider terminal drew more pages,
which counted how many thumbnails had finished decoding; the other waited for
`of 4 shown`, which `4 of 4 shown` satisfies while the filter is still being
typed. They are now waits on a condition, through `waitUntil`, and the suite
was run ten times over to say so.

Also recorded, because it looks like a failure and is not: **`go test -race
./internal/core` takes about 616 s and so exceeds Go's default 600 s test
timeout.** It needs `-timeout 30m`.

### 14.7 B4 — converting

The screen that is up for as long as the work takes, so it answers the
questions a wait produces: where are we, how much longer, and is anything
going wrong.

**The queue says what became of each volume, while the run is still going.**
That needed one addition to core — `Options.OnVolume`, called once as each
volume finishes with nil when it was written and the reason when it was not.
A front end cannot work this out from `Progress`: that says which volume is
being written, not what became of the ones behind it, and a volume shown as
done when it failed is the screen telling the reader they have a book they do
not have. Three states are distinguished, because they are three different
things: written, failed, and left alone because the file was already there.

**The clock is the rate so far**, which is the only rate anyone has. It settles
within a few pages, it is marked `~`, and at the first moment — when there is
nothing to divide by — there is no figure rather than an invented one.

**Two bars, not one**: this volume and the whole run answer different questions
— whether this file is nearly written, and whether the wait is nearly over.
The run's progress counts volumes that failed as behind us, because they are.

**The composition** is the mascot, a belt carrying pages, and the stack they
land in, which fills as the volume does so the picture and the bar say the same
thing. It is the only part of the screen that is decoration, so it is what a
small terminal loses first — the pieces drop from the right, the mascot last,
because it is the one that says the program is alive. `a` stops it, and the key
bar says when it is stopped: a still picture otherwise looks like a program
that has.

**The storyboard** is drawn under the composition when the window is tall and
wide enough. In the concept it is a sheet for the eye rather than a control,
and it is here for the same reason — it says at a glance that the picture is a
loop of six frames and not a program that has stopped. **It is the one element
of B4 whose place in a running screen rather than a design sheet is a judgement
call, and it is put to the owner as such.**

Tested by building the state and drawing it, rather than by racing a real
conversion to catch it mid-flight — the screen is a function of that state and
nothing else, and three tests in this package had already been caught waiting
on work they could not see finish.

### 14.8 B5 — results, the error log, and retrying

**Every volume that was asked for appears, whatever became of it.** The list
is built by pairing what the conversion reported with the order the reader
chose, so a volume that failed is in its place with the reason beside it
rather than missing — which is the version of this screen that makes the
reader open a folder and count.

Four states, four marks: written whole, written with pages left out, could not
be converted, left alone because a file was already there.

**Sizes are given both ways and growth is reported as clearly as saving.** The
lossless profile wraps the pages untouched and the PDF around them is not free,
so a volume can come out larger — measured on the owner's corpus at 43.6 MB
from 41.8 MB. A screen that only knows how to say "saves 6%" says nothing at
all in that case. Each row carries `104.0 MB → 98.0 MB` and `-6%` or `+4%`, and
the summary says it in words.

**The elapsed time is said at the precision it deserves.** A conversion that
finished in four tenths of a second reported as `00:00` reads as a clock that
is not working, so under ten seconds it is `0.4 s`, under a minute `43 s`, and
beyond that `01:12`.

**`e` opens the error log** — every page and volume that did not make it, with
the reason in full and, where something was in the way, the path of the file
that was. The results screen has room for the first of them; a run over a
library can leave dozens.

**`r` retries what was left out**, and only that. The source is scanned afresh
first, because the usual reason a page could not be read is that it was still
being downloaded. The volumes that came out whole are left unticked, so nothing
that worked is touched — and where a file is already in place the ordinary
`ALREADY THERE` question is asked before anything is replaced. Verified end to
end: two torn pages, retry, and the conflict dialog offering replace, keep both,
skip and cancel.

The storyboard strip is **gone from the running converting screen** on the
owner's decision: the six-frame loop stays as the animation and as the visual
documentation of it, but the reader sees the composition, not a demonstration
of its frames.

### 14.9 B6 — the terminal report

`?` from any screen, `esc` back to where it was opened. The sixth of the
agreed screens, and the one the others need: a preview that silently picks the
wrong renderer is a bug report nobody can write, because the reader can see
that it looks wrong and has no way to say anything more than that.

Five sections, built entirely from what the probe already collected:

| | |
|---|---|
| **RENDERER** | what is in use, whether that was automatic or chosen by hand, what else is available and how to cycle it — and what a renderer that was asked for fell back from |
| **TERMINAL** | what it calls itself (XTVERSION, not `TERM` — that names the terminfo entry rather than the program), the cell size and where the figure came from, colour, the window in cells and pixels, and each protocol separately |
| **TMUX** | only inside it: the outer terminal as tmux reports it, tmux's own conclusions about it, whether this tmux has sixel, whether passthrough is on, and the rule that follows |
| **CONVERSION** | cpus, workers, the headroom the machine reported and the soft limit derived from it — because "why is this slow" is a question about those numbers |
| **the evidence** | the terminal's reply verbatim, and `Caps.Why` line by line |

Two things came out of running it on a real terminal:

**The raw reply had a byte in it that was not text.** The report writes the
terminal's answer back to the terminal, so every byte of it has to be safe to
draw: a control character in there is a report about the terminal that breaks
the terminal. `printable` now renders ESC as `\e` and anything else outside
ordinary text as `\xNN`.

**`TERM` said `xterm-256color` while XTVERSION said `Konsole 26.08.1`.** The
second is the better evidence and is what the report shows; `TERM` appears only
when nothing better is available, labelled as such.

`core.Workers` and `core.Headroom` were exported for the conversion section.
They are the figures the resource policy in §13.3 derives its decisions from,
and a limit shown without the figure it came from explains nothing.

### 14.10 A dropped event left the interface stuck

Found by the race detector on the way to handing Phase B over, and it is not a
test artefact: **the event that says a conversion has finished was posted with
its error discarded.** tcell drops an event when its queue is full and says so
in the return value; the interface threw that away. A dropped one leaves the
screen on `CONVERTING` for ever, with every volume marked done, the work
finished and nothing moving.

It needs the queue to fill, which needs the event loop to fall behind, which
the race detector produces reliably and a slow machine or a long volume would
produce eventually. The converting screen makes it likelier: it animates, so
every tick is a repaint as well.

Most events can be dropped — another tick comes in a twelfth of a second, and
the next progress report supersedes the last. The ones that cannot are the end
of a run, the end of a volume, and the signal to quit, and those now retry for
a couple of seconds before giving up. Giving up is right: by then either the
queue has drained or there is no interface left to tell.

The regression test is on the delivery itself rather than on the screen,
because the screen only reproduces it under `-race`: a screen that refuses
twenty events in a row still receives the one that matters, and one that
refuses for ever does not hold the goroutine.
