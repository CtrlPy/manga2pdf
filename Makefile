BIN     := manga2pdf
PKG     := ./cmd/manga2pdf
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/CtrlPy/manga2pdf/internal/cli.Version=$(VERSION)

PREFIX  ?= $(HOME)/.local

# Everything ships as one static binary, so CGO stays off everywhere.
export CGO_ENABLED = 0

.PHONY: build test test-go test-cli vet install uninstall release clean

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) $(PKG)

test: test-go test-cli

test-go:
	go test ./...

# The original command line and its test suite must keep working.
test-cli: build
	bash tests/test_manga2pdf.sh

vet:
	go vet ./...

install: build
	install -Dm755 $(BIN) $(PREFIX)/bin/$(BIN)
	@echo "installed $(PREFIX)/bin/$(BIN)"

uninstall:
	rm -f $(PREFIX)/bin/$(BIN)

# Binaries for every supported target. macOS builds are produced here but are
# not exercised; see docs/HANDOFF.md.
release:
	@mkdir -p dist
	@for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
		os=$${t%/*}; arch=$${t#*/}; \
		GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" \
			-o dist/$(BIN)-$$os-$$arch $(PKG) || exit 1; \
		printf '  %-28s %s\n' "$(BIN)-$$os-$$arch" "$$(du -h dist/$(BIN)-$$os-$$arch | cut -f1)"; \
	done

clean:
	rm -rf $(BIN) dist
