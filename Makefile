.PHONY: build build-all test size-check lint clean demo-bundle parity-docs

VERSION ?= dev
LDFLAGS := -ldflags "-X main.version=$(VERSION)"
BINARY := pyra

# The default binary is pure Go (no cgo) so it cross-compiles to every target
# below with plain `go build`. Code intelligence uses a pure-Go tree-sitter
# runtime specifically to preserve this. Keep CGO off on these targets.
export CGO_ENABLED ?= 0

# Code intelligence embeds only the grammars for the default language set —
# Bash, C, C++, Go, Java, JavaScript, Kotlin, Python, Rust, and TypeScript (with
# TSX) — via gotreesitter's grammar_subset build tags. This keeps the binary
# lean (a plain `go build` embeds all ~206 grammars, ~2x larger). Keep this list
# in sync with the registry directories and grammarLoaders in
# internal/codeintel/registry.go; TestRegistryMatchesBuildTags enforces it.
CODEINTEL_TAGS := grammar_subset \
	grammar_subset_bash grammar_subset_c grammar_subset_cpp grammar_subset_go \
	grammar_subset_java grammar_subset_javascript grammar_subset_kotlin \
	grammar_subset_python grammar_subset_rust grammar_subset_typescript \
	grammar_subset_tsx
TAGS := $(CODEINTEL_TAGS)

# Build for current platform
build:
	go build -tags '$(TAGS)' $(LDFLAGS) -o $(BINARY) ./cmd/pyra

# Build for all platforms (proves the single self-contained, cgo-free binary)
build-all: clean
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags '$(TAGS)' $(LDFLAGS) -o dist/$(BINARY)-linux-amd64 ./cmd/pyra
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags '$(TAGS)' $(LDFLAGS) -o dist/$(BINARY)-linux-arm64 ./cmd/pyra
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -tags '$(TAGS)' $(LDFLAGS) -o dist/$(BINARY)-darwin-amd64 ./cmd/pyra
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -tags '$(TAGS)' $(LDFLAGS) -o dist/$(BINARY)-darwin-arm64 ./cmd/pyra
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags '$(TAGS)' $(LDFLAGS) -o dist/$(BINARY)-windows-amd64.exe ./cmd/pyra

# Run tests
test:
	go test -v ./...

# Fail when the default binary grows more than 35% past the committed baseline
# (internal/codeintel/testdata/size_baseline.txt).
size-check:
	go test -tags sizecheck -run TestBinarySizeBudget ./internal/codeintel

# Run linter
lint:
	golangci-lint run ./...

# Clean build artifacts
clean:
	rm -f $(BINARY)
	rm -rf dist/

# Run the demo
demo: build
	./$(BINARY) demo

# Generate the Repowise compatibility inventory from the parity ledger
# (internal/intelligence/parity_manifest.json). docs/ is not committed, so run
# this whenever you need a current copy.
parity-docs:
	go run ./cmd/paritydocs > docs/repowise-parity.md
