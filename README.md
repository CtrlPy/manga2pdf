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

Download the binary for your platform and put it on your `PATH`, or build it:

```bash
make build            # ./manga2pdf
make install          # ~/.local/bin/manga2pdf
```

Building needs Go 1.24 or newer. Nothing else — CGO is off, so the Linux
binaries have no dynamic dependencies at all.

## Use

```bash
manga2pdf                          # interactive interface
manga2pdf ~/Manga/Berserk          # convert straight away
manga2pdf -p compact ~/Manga/Akira # smaller output
```

| option | |
|---|---|
| `-p, --profile` | `original` (default), `balanced`, `compact` |
| `-o, --output` | where the PDFs go (default: `<source>-PDF`) |
| `-f, --force` | replace PDFs that already exist |
| `-q, --quiet` | only report problems |

Run it with no arguments for the terminal interface: pick a folder, see what
would be produced, choose which volumes and how hard to compress, convert.

`↑↓` move · `space` select a volume · `a` all · `→` pages · `1 2 3` quality ·
`⏎` convert · `q` quit

## Quality profiles

| profile | what it does |
|---|---|
| **Original** | embeds pages untouched — a JPEG comes out byte for byte |
| **Balanced** | re-encodes for a smaller file, keeping lettering sharp |
| **Compact** | smaller still, for reading on a tablet |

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
├── Vol01/                       ├── Vol01.pdf
│   ├── Ch01/  001.png    ──►    ├── Vol02.pdf
│   └── Ch02/  001.jpg           └── Berserk.pdf   ← loose root images
└── Vol02/     001.png
```

## The original shell script

`manga2pdf.sh` still works exactly as it did, and its nine tests still pass
against the new implementation:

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
[docs/HANDOFF.md](docs/HANDOFF.md).
