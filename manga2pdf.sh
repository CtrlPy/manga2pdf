#!/usr/bin/env bash
set -e

# ----------------------------------------
# manga2pdf.sh (v1.5)
# Universal manga to PDF converter
# Supports:
# - multi-volume folders
# - nested chapter folders
# - single-folder manga (images in root)
# - WebP images
# ----------------------------------------

if [ $# -ne 1 ]; then
  echo "Usage:"
  echo "  $0 /path/to/manga_folder"
  exit 1
fi

SRC_DIR="$1"
SRC_DIR="${SRC_DIR%/}"
DST_DIR="${SRC_DIR}-PDF"

if [ ! -d "$SRC_DIR" ]; then
  echo "Error: source directory does not exist"
  exit 1
fi

if ! python3 -c "import img2pdf" 2>/dev/null; then
  echo "Error: Python module 'img2pdf' not found"
  echo "  Install with: pip install img2pdf"
  exit 1
fi

mkdir -p "$DST_DIR"

echo "📚 Source directory:"
echo "   $SRC_DIR"
echo "📁 Output directory:"
echo "   $DST_DIR"
echo ""

shopt -s nullglob

# Helper: process one volume
# Args: VOLUME_PATH VOL_NAME [--shallow]
#   --shallow: only pick images directly in VOLUME_PATH (no recursion)
process_volume() {
  local VOLUME_PATH="$1"
  local VOL_NAME="$2"
  local SHALLOW="${3:-}"
  local OUT_PDF="$DST_DIR/${VOL_NAME}.pdf"

  echo "➡️ Processing: $VOL_NAME"

  python3 - "$VOLUME_PATH" "$OUT_PDF" "$SHALLOW" <<'PY'
import os, re, sys
from pathlib import Path

try:
    import img2pdf
except Exception:
    print("   ❌ Python module 'img2pdf' not found")
    sys.exit(2)

src     = Path(sys.argv[1])
out     = Path(sys.argv[2])
shallow = len(sys.argv) > 3 and sys.argv[3] == "--shallow"
img_ext = {".png", ".jpg", ".jpeg", ".webp"}

def natural_key(s):
    return [int(t) if t.isdigit() else t.lower() for t in re.split(r"(\d+)", s)]

candidates = src.glob("*") if shallow else src.rglob("*")
files = [p for p in candidates if p.is_file() and p.suffix.lower() in img_ext]

if not files:
    print("   ⚠️ No images found — skipping")
    sys.exit(0)

files.sort(key=lambda p: natural_key(str(p.relative_to(src))))

print(f"   📄 Pages found: {len(files)}")
print("   ⏳ Creating PDF...")

with open(out, "wb") as f:
    f.write(img2pdf.convert([str(p) for p in files]))

print(f"   ✅ Done: {out.name}")
PY

  echo ""
}

# ── Detect structure ──────────────────────────────────────────────────────────
shopt -s nullglob

VOLUMES=("$SRC_DIR"/*/)
ROOT_IMAGES=("$SRC_DIR"/*.png "$SRC_DIR"/*.jpg "$SRC_DIR"/*.jpeg "$SRC_DIR"/*.webp)

if [ ${#VOLUMES[@]} -eq 0 ]; then
  echo "ℹ️ No subfolders detected — treating as single-volume manga"
  echo ""
  BASENAME=$(basename "$SRC_DIR")
  process_volume "$SRC_DIR" "$BASENAME"
else
  TOTAL=${#VOLUMES[@]}
  [ ${#ROOT_IMAGES[@]} -ne 0 ] && TOTAL=$((TOTAL + 1))

  IDX=0
  for VOLUME in "${VOLUMES[@]}"; do
    IDX=$((IDX + 1))
    VOL_NAME=$(basename "$VOLUME")
    echo "📦 Volume $IDX/$TOTAL"
    process_volume "$VOLUME" "$VOL_NAME"
  done

  if [ ${#ROOT_IMAGES[@]} -ne 0 ]; then
    IDX=$((IDX + 1))
    BASENAME=$(basename "$SRC_DIR")
    echo "📦 Volume $IDX/$TOTAL (root images)"
    process_volume "$SRC_DIR" "$BASENAME" "--shallow"
  fi
fi

echo "🎉 All done"
