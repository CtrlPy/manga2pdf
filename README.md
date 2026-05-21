# manga2pdf

A simple bash script that converts manga image folders into PDFs. Handles single volumes, multi-volume series, and nested chapter structures automatically.

## Features

- **Auto-detects structure** — single folder, multi-volume, or nested chapters (no flags needed)
- **WebP support** — converts PNG, JPG, JPEG, and WebP images
- **Natural sort order** — `ch10` comes after `ch9`, not before
- **Root images alongside volumes** — handled without silent data loss
- **Progress indicator** — shows `Volume 2/5` for multi-volume series

## Requirements

- `bash`
- `python3`
- [`img2pdf`](https://pypi.org/project/img2pdf/) — `pip install img2pdf`

## Usage

```bash
./manga2pdf.sh /path/to/manga_folder
```

Output is written to `/path/to/manga_folder-PDF/`.

## How it works

```
manga_folder/
├── Vol01/              ─┐
│   ├── Ch01/           │  each subfolder
│   │   ├── 001.png     ├─ becomes one PDF
│   │   └── 002.webp    │
│   └── Ch02/           │
│       └── 001.jpg    ─┘
└── Vol02/             ─┐
    └── 001.png        ─┘

          │
          │  manga2pdf.sh
          ▼

manga_folder-PDF/
├── Vol01.pdf   (Ch01 + Ch02 merged, sorted)
└── Vol02.pdf
```

No subfolders? The whole folder becomes one PDF:

```
MyManga/                    MyManga-PDF/
├── 001.png                 └── MyManga.pdf
├── 002.webp    ──────►
└── 003.jpg
```

## Folder structures supported

**Single volume** (images in root):
```
MyManga/
  001.png
  002.png
  003.jpg
```
→ produces `MyManga-PDF/MyManga.pdf`

---

**Multi-volume series**:
```
OnePiece/
  Vol01/
    001.png
    002.png
  Vol02/
    001.png
```
→ produces `OnePiece-PDF/Vol01.pdf`, `Vol02.pdf`

---

**Nested chapters inside volumes**:
```
Berserk/
  Vol01/
    Ch001/
      001.jpg
    Ch002/
      001.jpg
```
→ produces `Berserk-PDF/Vol01.pdf` (all chapters merged in order)

## Running tests

```bash
bash tests/test_manga2pdf.sh
```

Requires `img2pdf` and `Pillow` (`pip install img2pdf pillow`). WebP tests are skipped automatically if Pillow is not installed.
