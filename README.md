# manga2pdf

Converts folders and `.cbz` archives of manga images into PDFs — one per volume
— for reading on a tablet or e-reader.

One static binary. No Python, no runtime, nothing to install alongside it.

```
██▀▀██
█▌▄▄▐█   manga2pdf
██▄▄██
```

## Install

Download the binary for your platform from the
[latest release](https://github.com/CtrlPy/manga2pdf/releases/latest) —
`manga2pdf-linux-amd64`, `manga2pdf-linux-arm64`, `manga2pdf-darwin-amd64` or
`manga2pdf-darwin-arm64` — check it against `SHA256SUMS`, make it executable
and put it on your `PATH`:

```bash
sha256sum --check --ignore-missing SHA256SUMS
install -Dm755 manga2pdf-linux-amd64 ~/.local/bin/manga2pdf
```

The macOS binaries are built the same way but have not yet been run on a Mac.

Or build it:

```bash
make build            # ./manga2pdf
make install          # ~/.local/bin/manga2pdf
```

Building needs Go 1.26 or newer. Nothing else — CGO is off, so the Linux
binaries have no dynamic dependencies at all.

## Use

```bash
manga2pdf                          # interactive interface
manga2pdf ~/Manga/Berserk          # convert straight away
manga2pdf -p compact ~/Manga/Akira # smaller output
manga2pdf --tui ~/Manga/Berserk    # the interface, opened on that source
```

| option | |
|---|---|
| `--tui` | open the interface instead of converting |
| `-p, --profile` | `original` (default), `balanced`, `compact` |
| `-o, --output` | where the PDFs go (default: `<source>-PDF`) |
| `-f, --force` | replace PDFs that already exist |
| `--names` | `profile` (default) → `Vol01_balanced.pdf`; `plain` → `Vol01.pdf` |
| `-q, --quiet` | only report problems |

Run it with no arguments for the terminal interface: pick a folder, see what
would be produced, choose which volumes and how hard to compress, convert.
With `--tui` it opens on the source you name instead of where you are.

`↑↓` move · `space` select a volume · `a` all · `→` pages · `p` preview ·
`1 2 3` quality · `o` output folder · `⏎` convert · `q` quit

### Looking at a page first

`p` opens one page as large as the terminal can show it — `←→` turns the
pages, `+` and `-` zoom, `esc` goes back. It is there to answer one question:
whether the lettering is still readable at the quality you have chosen. So the
page is shown exactly as it is, with no contrast stretching to flatter it.

How it is drawn depends on what your terminal can do, and the screen says
which: kitty graphics, iTerm2 inline images, sixel, or Unicode blocks. The
last of those needs nothing from the terminal at all and is what you get over
ssh, inside tmux and anywhere else; `t` cycles through whatever is available
if you would rather choose.

The output folder is edited on its own row — `tab` completes an existing path,
`^w` goes up a level — and the row says whether it can be written to before
anything starts. When a PDF is already there you are asked once, up front,
whether to replace it, keep both, or leave it alone. Nothing is ever
overwritten without that answer.

## Quality profiles

| profile | what it does |
|---|---|
| **Original** | embeds pages untouched — a JPEG comes out byte for byte |
| **Balanced** | re-encodes for a smaller file, keeping lettering sharp |
| **Compact** | smaller still, for reading on a tablet |

The quality is part of the file name — `Vol01_compact.pdf` — so the same volume
can be converted twice and the results compared side by side.

The lossy profiles do not apply a fixed recipe. Each page is scored against its
source and a candidate is only accepted if it still clears the profile's quality
bar — and if nothing beats leaving the page alone, the page is left alone. On an
already well-prepared release that means most pages pass straight through, which
is the right answer: re-encoding them would make the file *bigger*.

Measured on a real 77-page volume (39.9 MB of 32-colour palette PNG and colour
JPEG):

| profile | output | time |
|---|---|---|
| original | 41.6 MB | 5.6 s |
| balanced | 38.1 MB | 17 s |
| compact | 28.9 MB | 20 s |

A page that cannot be read is skipped and named; the rest of the volume is still
written. A volume where nothing is readable produces no file, rather than an
empty PDF that looks like success. Existing PDFs are never replaced without
`--force`.

## What it understands

Folders of images, folders of volume folders (with chapters nested inside), a
folder with both, and `.cbz` archives. Pages are ordered naturally, so `ch9`
comes before `ch10`.

Formats: PNG, JPEG, WebP, GIF, BMP, TIFF.

```
Berserk/                         Berserk-PDF/
├── Vol01/                       ├── Vol01_original.pdf
│   ├── Ch01/  001.png    ──►    ├── Vol02_original.pdf
│   └── Ch02/  001.jpg           └── Berserk_original.pdf   ← loose root images
└── Vol02/     001.png
```

Images lying loose in the source folder next to volume folders are offered as
their own volume but not ticked: a folder that holds a cover, an icon or a
screenshot beside the manga should not quietly produce a PDF of it. On the
command line everything under the folder you named is converted, as it always
was.

## The original shell script

`manga2pdf.sh` still works exactly as it did — including the original file
names, which it keeps by passing `--names plain` — and its nine tests still
pass against the new implementation:

```bash
./manga2pdf.sh /path/to/manga_folder
bash tests/test_manga2pdf.sh
```

## Development

```bash
make test      # Go tests plus the original CLI suite
make vet
make release   # binaries for linux and macOS, amd64 and arm64
```

Design notes, research results and known limitations are in
[docs/HANDOFF.md](docs/HANDOFF.md). Working rules for AI agents on this
project are in [AGENTS.md](AGENTS.md).
