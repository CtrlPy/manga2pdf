#!/usr/bin/env bash
# Compatibility wrapper for the original command line.
#
# The conversion now lives in the manga2pdf binary; this script keeps the old
# invocation — `./manga2pdf.sh /path/to/manga_folder` — working unchanged,
# including its argument checking and exit codes.
set -e

if [ $# -ne 1 ]; then
  echo "Usage:"
  echo "  $0 /path/to/manga_folder"
  exit 1
fi

SRC_DIR="${1%/}"

if [ ! -d "$SRC_DIR" ]; then
  echo "Error: source directory does not exist"
  exit 1
fi

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ -x "$HERE/manga2pdf" ]; then
  BIN="$HERE/manga2pdf"
elif command -v manga2pdf >/dev/null 2>&1; then
  BIN="$(command -v manga2pdf)"
else
  echo "Error: the manga2pdf binary was not found." >&2
  echo "  Build it with: make build" >&2
  exit 1
fi

# --names plain keeps the original file names (Vol01.pdf, not Vol01_original.pdf),
# so scripts built around this wrapper keep finding their output.
exec "$BIN" --names plain "$SRC_DIR"
