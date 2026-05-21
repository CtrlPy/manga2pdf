#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MANGA2PDF="$SCRIPT_DIR/../manga2pdf.sh"

# ── counters ──────────────────────────────────────────────────────────────────
PASS=0; FAIL=0; SKIP=0
GREEN='\033[0;32m'; RED='\033[0;31m'; YELLOW='\033[0;33m'; NC='\033[0m'

pass() { echo -e "${GREEN}✓${NC} $1"; PASS=$((PASS+1)); }
fail() { echo -e "${RED}✗${NC} $1${2:+: $2}"; FAIL=$((FAIL+1)); }
skip() { echo -e "${YELLOW}⊘${NC} $1 — $2"; SKIP=$((SKIP+1)); }

# ── image factories ───────────────────────────────────────────────────────────
make_png() {
  python3 - "$1" <<'PY'
import struct, zlib, sys
from pathlib import Path

def chunk(n, d):
    c = n + d
    return struct.pack('>I', len(d)) + c + struct.pack('>I', zlib.crc32(c) & 0xffffffff)

w, h = 10, 10
ihdr = struct.pack('>IIBBBBB', w, h, 8, 2, 0, 0, 0)
row = b'\x00' + b'\xff\xff\xff' * w  # filter byte + white pixels
png = (b'\x89PNG\r\n\x1a\n'
       + chunk(b'IHDR', ihdr)
       + chunk(b'IDAT', zlib.compress(row * h))
       + chunk(b'IEND', b''))
Path(sys.argv[1]).write_bytes(png)
PY
}

make_webp() {
  python3 - "$1" <<'PY'
import sys
from pathlib import Path
from PIL import Image
import io
img = Image.new('RGB', (10, 10), (255, 255, 255))
buf = io.BytesIO()
img.save(buf, 'WEBP')
Path(sys.argv[1]).write_bytes(buf.getvalue())
PY
}

HAS_PILLOW=$(python3 -c "import PIL; print('yes')" 2>/dev/null || echo "no")
HAS_IMG2PDF=$(python3 -c "import img2pdf; print('yes')" 2>/dev/null || echo "no")

if [ "$HAS_IMG2PDF" = "no" ]; then
  echo "ERROR: img2pdf not installed — cannot run tests"
  exit 1
fi

# ── test runner ───────────────────────────────────────────────────────────────
TMP=""
SKIP_REASON=""

setup()    { TMP=$(mktemp -d); }
teardown() { rm -rf "$TMP"; TMP=""; }

run() {
  local name="$1" fn="$2"
  SKIP_REASON=""
  setup
  local rc=0
  $fn || rc=$?
  teardown
  case $rc in
    0) pass "$name" ;;
    2) skip "$name" "$SKIP_REASON" ;;
    *) fail "$name" ;;
  esac
}

# ── tests ─────────────────────────────────────────────────────────────────────

test_single_folder_png() {
  local manga="$TMP/MyManga"
  mkdir -p "$manga"
  make_png "$manga/001.png"
  make_png "$manga/002.png"
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  [ -f "$TMP/MyManga-PDF/MyManga.pdf" ]
}

test_multi_volume() {
  local manga="$TMP/MySeries"
  mkdir -p "$manga/Vol01" "$manga/Vol02"
  make_png "$manga/Vol01/001.png"
  make_png "$manga/Vol02/001.png"
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  [ -f "$TMP/MySeries-PDF/Vol01.pdf" ] && [ -f "$TMP/MySeries-PDF/Vol02.pdf" ]
}

test_nested_chapters() {
  local manga="$TMP/NestedManga"
  mkdir -p "$manga/Vol01/Ch001" "$manga/Vol01/Ch002"
  make_png "$manga/Vol01/Ch001/001.png"
  make_png "$manga/Vol01/Ch002/001.png"
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  # Both chapters should end up in one PDF for the volume
  [ -f "$TMP/NestedManga-PDF/Vol01.pdf" ]
}

test_webp_support() {
  if [ "$HAS_PILLOW" = "no" ]; then
    SKIP_REASON="Pillow not installed"
    return 2
  fi
  local manga="$TMP/WebpManga"
  mkdir -p "$manga"
  make_webp "$manga/001.webp"
  make_webp "$manga/002.webp"
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  [ -f "$TMP/WebpManga-PDF/WebpManga.pdf" ]
}

test_mixed_formats() {
  if [ "$HAS_PILLOW" = "no" ]; then
    SKIP_REASON="Pillow not installed"
    return 2
  fi
  local manga="$TMP/MixedManga"
  mkdir -p "$manga"
  make_png "$manga/001.png"
  make_webp "$manga/002.webp"
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  [ -f "$TMP/MixedManga-PDF/MixedManga.pdf" ]
}

test_empty_subfolder_no_crash() {
  local manga="$TMP/EmptyManga"
  mkdir -p "$manga/Vol01"
  # Vol01 has no images — should not crash, just skip
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
}

test_no_args_exits_nonzero() {
  ! bash "$MANGA2PDF" >/dev/null 2>&1
}

test_nonexistent_dir_exits_nonzero() {
  ! bash "$MANGA2PDF" "/tmp/does_not_exist_manga_xyz_$$" >/dev/null 2>&1
}

# Regression: images in root dir must NOT be silently lost when subfolders also exist
test_root_images_with_subfolders() {
  local manga="$TMP/MixedLayout"
  mkdir -p "$manga/Vol02"
  make_png "$manga/001.png"        # root-level image
  make_png "$manga/Vol02/001.png"  # volume image
  bash "$MANGA2PDF" "$manga" >/dev/null 2>&1
  [ -f "$TMP/MixedLayout-PDF/Vol02.pdf" ] && [ -f "$TMP/MixedLayout-PDF/MixedLayout.pdf" ]
}

# ── run all ───────────────────────────────────────────────────────────────────
echo ""
echo "Running manga2pdf tests"
echo "========================="

run "single folder (PNG)"            test_single_folder_png
run "multi-volume folders"           test_multi_volume
run "nested chapters"                test_nested_chapters
run "WebP support"                   test_webp_support
run "mixed formats (PNG + WebP)"     test_mixed_formats
run "empty subfolders — no crash"    test_empty_subfolder_no_crash
run "no arguments → non-zero exit"   test_no_args_exits_nonzero
run "nonexistent dir → non-zero exit" test_nonexistent_dir_exits_nonzero
run "root images + subfolders"       test_root_images_with_subfolders

echo "========================="
echo -e "${GREEN}${PASS} passed${NC}  ${RED}${FAIL} failed${NC}  ${YELLOW}${SKIP} skipped${NC}"
echo ""
[ "$FAIL" -eq 0 ]
