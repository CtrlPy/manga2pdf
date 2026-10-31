# manga2pdf — Engineering Handoff

**Last updated:** 2026-10-31
**Workflow stage:** Stage 2 approved; Stages 3-5 delivered. The Go rewrite is
implemented, tested and building for four targets.

See §11 for what shipped, what was measured, and what is still open.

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

**NOT verified — no such software on this machine:** kitty, WezTerm, Ghostty, foot, Alacritty, iTerm2, Apple Terminal, Windows Terminal. **macOS entirely untested.** Kitty-through-tmux-passthrough untested. Whether any protocol actually *renders* (as opposed to the correct bytes reaching the tty) is untested.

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

1. **TUI framework.** Approve raw `tcell/v2`? Or evaluate `vaxis` first (native kitty+sixel, not evaluated in this spike)?
2. **AVIF in MVP?** It works CGO-free but adds ~9 MB to every binary. Manga is rarely AVIF.
3. **Preview pane width.** The ~100-column readability threshold affects the approved two-pane layout. Options: make the preview pane expandable to near-full width on demand, accept "recognisable but not readable" at default width, or target a wider default.
4. **MediaBox DPI default** — 72 (pdfcpu) or 96 (img2pdf-compatible)?
5. **MVP scope freeze** — the 10 scenarios in §1 as-is, or trimmed for a first release?
6. **macOS** — build-only (honest, shippable) or block until someone verifies execution?
7. **`.gitignore`** — created this session, **not committed**. Also: commit the preserved spike sources in `docs/_spikes/`?

---

## 8. Next steps

1. Owner reviews this handoff and the consolidated findings; approves or amends the open questions in §7.
2. **Approval Gate 2** — the final Stage 2 technical specification is approved.
3. Stage 3 — baseline protection and test contracts: keep the 9 bash tests green, add Go unit tests for scan/sort/name-dedup/conversion/error-isolation, and tests for the agreed CLI behaviour changes (D1–D3, D5).
4. Stage 4 — autonomous implementation of Core → CLI → TUI.
5. Stage 5 — verification and final handoff.

**Do not start Stage 3 before the owner approves.**

---

## 9. Working agreement

**Owner controls:** product requirements, fundamental architecture, technology stack, UX/UI design, public behaviour and compatibility, major scope changes.

**Engineer controls:** engineering execution, internal implementation, code quality, testing, refactoring, troubleshooting, work organisation, task decomposition, parallel execution.

**Rules in force:**
- Work with maximum engineering autonomy inside the approved plan.
- Subagents, parallel execution, isolated working directories and git worktrees are available and encouraged where they genuinely help. Brief them with explicit scope and tell them to report honestly, including failures.
- **Measure, do not estimate.** Separate "verified here" from "documented" from "unverified". Never claim platform support that was not executed.
- Never change tests merely to make them pass.
- Fundamental changes (toolkit, architecture, functional requirements, approved design, incompatible CLI changes, core conversion logic, significant scope growth) require owner approval, presented with current state, problem, proposal, evidence, alternatives, trade-offs, impact and recommendation.
- Do not create pull requests or push without separate approval. Commit only when asked.
- Keep this handoff current so work can resume after a break or context loss.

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
