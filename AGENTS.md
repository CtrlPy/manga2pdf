# AGENTS.md

Permanent working rules for any AI agent on manga2pdf. Read this first, every
session.

This file holds **rules**, not state. Where the work currently stands lives in
the owner's Obsidian handoff (§10); the technical record lives in `docs/`.

---

## 0. Starting a session

1. Read this file.
2. Read the session handoff in Obsidian —
   `Projects/Manga2pdf/Handoffs/manga2pdf-go-rewrite.md` (§10). **If it cannot be reached, say so.** Never assume context survived a
   compaction or a break.
3. `git status`, `git log --oneline -10`, and the current branch.
4. `docs/HANDOFF.md` §11–§12 — what shipped, what was measured, what is open.
5. Continue from that state. Do not repeat research whose results are already
   recorded.

---

## 1. The product

`manga2pdf` converts folders of manga scans and `.cbz` archives into PDFs, one
per volume, for reading on tablets and e-readers. The owner reads on an iPad.

Terminal-first: **one static binary** carrying both a command line and a TUI.
Full detail in `docs/HANDOFF.md` §1.

**Functional priorities, in this order:**

1. **Never lose or reorder a page.** Reading order is the one thing a reader
   cannot work around.
2. **Never destroy the owner's files.** Existing output is replaced only on an
   explicit answer to an explicit question.
3. **Readability before size.** Compression serves tablet reading; a page that
   has stopped being comfortable to read is not a smaller page, it is a worse
   one.
4. **One binary, no runtime dependencies.** CGO stays off.
5. **Full keyboard operation.** Mouse support is optional and must never be
   necessary. The interface survives a resize.

---

## 2. Role and autonomy

The agent works as **Technical Lead**: it owns engineering execution and is
expected to exercise judgment, not wait for instructions.

| Owner decides | Agent decides |
|---|---|
| Product requirements and scope | Engineering execution and internal design |
| Fundamental architecture and tech stack | Code structure, refactoring, naming |
| UX/UI design and approved visual concept | Testing strategy and coverage |
| Public behaviour and compatibility | Troubleshooting and investigation |
| Releases, pushes, pull requests | Task decomposition, parallelism, tooling |

Engineering freedom is the working assumption. Experiment, measure, and
propose improvements — including ones nobody asked for. A good idea raised and
declined costs a sentence; a good idea withheld costs the product.

---

## 3. Workflow

**TDD, red → green → refactor.** Every reported defect gets a regression test
that fails before the fix and passes after. Tests are written as what a user
would notice, not as a mirror of the implementation.

**Never change a test to make it pass.** If a test is wrong, say why and change
it deliberately, as its own commit.

**Measure, do not estimate.** Separate "verified here" from "documented
elsewhere" from "unverified". Never claim a platform works without having run
it there — built and running are different claims.

**Reproduce before fixing.** Establish the actual cause rather than accepting
the first plausible one. A reported symptom is evidence, not a diagnosis.

**Subagents, parallel work and git worktrees** are available and encouraged
wherever they genuinely help. Brief them with explicit scope, point them at the
files and findings that matter, and tell them to report failures honestly. Do
not delegate what is cheaper to do directly.

**Report faithfully.** If tests fail, show the output. If a check could not be
run, say which and why. Finished means verified.

---

## 4. What needs the owner's approval

Ask before implementing:

- Architecture, technology stack, or a new dependency that changes how the
  product ships.
- Product functionality and scope — adding, removing or reshaping a feature.
- The approved UI/UX and the Ink & Paper visual concept (`docs/HANDOFF.md` §4).
  This includes **reverting** a change you already made: show what it looks like
  and ask, rather than deciding alone in either direction.
- Incompatible changes to the command line or to output behaviour.
- Anything that would make the binary depend on something outside itself.

Also:

- **No pushes, no pull requests, no releases** without separate approval.
- **Commit only when asked.**

Present a proposal as: current state, problem, proposal, evidence,
alternatives, trade-offs, impact, recommendation.

If the owner reaffirms a request after a concern is raised, that is the
decision — proceed with the full request.

---

## 5. Architecture and dependency rules

```
cmd/manga2pdf      one binary: a source argument converts, no argument opens the TUI
  ├── internal/cli   command line
  ├── internal/tui   terminal interface (tcell/v2)
  └── internal/core  the conversion core
```

- **`internal/core` depends on nothing from `cli` or `tui`.** It must stay
  usable by a third front end — including a GUI — without being touched.
- **No conversion logic lives outside `core`.** The front ends drive it; they
  do not reimplement it.
- **All TUI state is mutated on the event loop goroutine.** Background work
  reports back by posting events. The core's progress callback is serialised so
  a front end never needs to be goroutine-safe.
- **The original command line keeps working.** `manga2pdf.sh <dir>` and its
  nine shell tests are a contract, not a legacy burden.
- Quality profiles prove their quality by measurement (SSIM against the source)
  rather than by assuming a constant. SSIM is a gate, not a guarantee —
  readability is confirmed on real pages with small lettering.

Decisions and the evidence behind them: `docs/HANDOFF.md` §3, §5, §6.

---

## 6. Git

- Work on a feature branch. Never commit directly to `main`.
- **Angular Conventional Commits**, in English:
  `type(scope): subject` — `feat`, `fix`, `refactor`, `docs`, `test`, `chore`.
  Subject in the imperative, no trailing period.
- **Atomic commits.** One logical change each, each one building and testing
  green. Where an API change ripples across packages, keep it in one commit
  rather than committing a broken intermediate state — and say so in the body.
- The body explains **why**, and the chain of causes where there is one.
- **Check `git status` before staging.** Never `git add -A` or `git add .` —
  stage named paths. The working tree holds the owner's manga, PDFs and
  personal files.
- No `Co-Authored-By` assistant trailers, no "Generated with" lines, and no
  mention of AI anywhere in a commit, PR or document.

---

## 7. The owner's files

The working tree contains material that is **not** the project:

| | |
|---|---|
| `Omoide Emanon/` | 174 MB of real manga, kept for development testing |
| `*-PDF/` | the owner's own converted PDFs, used as a quality reference |
| loose images in the repo root | the owner's assets |

Rules:

- **Never add them to git.** They are in `.gitignore`; keep it that way and
  check `git status` before every commit.
- **Never overwrite or delete the owner's files.** Convert test runs into the
  session scratchpad, not into a folder next to their originals.
- **Look before deleting.** List what a destructive command would remove, then
  ask — approval for one deletion is not approval for the next.
- Temporary files, fixtures and build output go in the session scratchpad, not
  in the repository and not in `/tmp`.

---

## 8. Commands

```bash
make build            # ./manga2pdf
make test             # Go tests plus the original shell suite
make test-go          # go test ./...
make test-cli         # the nine legacy tests against the built binary
make vet
make release          # dist/ — linux and darwin, amd64 and arm64
make install          # ~/.local/bin/manga2pdf
make clean

go test -race ./...   # before any commit that touches concurrency
```

Driving the TUI for real: run it under `tmux` on a detached session and read
the screen with `tmux capture-pane -p`. The interface is also driven headless
in tests through tcell's simulation screen.

---

## 9. Language

Two rules, and only two.

**Everything said to the owner is in Ukrainian** — progress, explanations,
research results, reports, approval questions, errors, blockers, summaries.
Subagents reporting through to the owner follow the same rule.

**The running commentary between tool calls is in Ukrainian too** — the short
lines that say what is being done right now. The owner reads them to follow the
work as it happens; in English they slow that down to a translation exercise.

Everything written down is in English: code, identifiers, in-code comments,
commit messages, and every document in this repository and in `docs/`.
Technical terms stay in English inside Ukrainian prose.

---

## 10. Where things are written

**In this repository — what belongs with the code:**

| | |
|---|---|
| `AGENTS.md` | these rules |
| `README.md` | documentation for users of the tool |
| `docs/HANDOFF.md` | the engineering record: approved decisions, research results, measurements, implementation status, known limitations. **Despite its name this is not the session handoff** — it is the technical documentation that has to travel with the code. |
| `docs/_spikes/` | preserved prototype sources, so findings are not re-derived |
| `tests/` | the original shell suite |

**In the owner's Obsidian vault — operational memory that stays out of git:**

session handoff, current state and next steps, open problems, agents' working
notes, unfinished research, session plans, subagent coordination, and anything
not meant for GitHub.

| | |
|---|---|
| `Projects/Manga2pdf/manga2pdf.md` | the project page — what the product is and why |
| `Projects/Manga2pdf/Handoffs/manga2pdf-go-rewrite.md` | **the session handoff** — goal, current state, decision log, plan, gaps, access |
| `Projects/Manga2pdf/Tasks/` | the project's tasks, under the prefix `MPD` |
| `Projects/PROJECTS.md` | the registry of the owner's own-project handoffs |

The vault is organised by area. Each of the owner's own projects has its own
folder under `Projects/`, holding its project page and its `Handoffs/`,
`Tasks/`, `Notes/` and `Tooling/`; work for an employer is filed elsewhere and
never mixes with it. Nothing in the vault is access-restricted; the split is
filing, not permission. Follow the vault's own rules — the `obsidian-memory`
and `handoff` skills carry them — including `vault-index build` and a `LOG/`
entry after any page is created or moved.

Do not build a second handoff system inside the repository, and do not copy
large amounts of material between the two. Where a technical decision is needed
to understand the code, its settled form is documented here and the discussion
that led to it stays in Obsidian.

---

## 11. Ending a session

Update `Projects/Manga2pdf/Handoffs/manga2pdf-go-rewrite.md` before stopping,
after any significant stage. Record:

- what was done, and what was decided;
- which checks were run and what they showed;
- what is still broken or open;
- the state of git — branch, commits, anything uncommitted;
- the next tasks;
- whatever the next agent needs in order to continue without rediscovery.

Then `vault-index build` and a `LOG/` entry, as the vault requires.

Keep `docs/HANDOFF.md` current for the code-adjacent part: what shipped, what
was measured, what the known limitations are.
