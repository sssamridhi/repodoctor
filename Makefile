PKG     := ./...
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/sssamridhi/repodoctor/internal/version.Version=$(VERSION)

.PHONY: build test vet fmt fmt-check lint bench scan clean

## build: compile the binary into bin/
build:
	go build -ldflags "$(LDFLAGS)" -o bin/ ./cmd/repodoctor

## test: run unit tests with the race detector
test:
	go test -race -cover $(PKG)

## vet: run go vet
vet:
	go vet $(PKG)

## fmt: rewrite files with gofmt -s
fmt:
	gofmt -s -w .

## fmt-check: fail if any file is not gofmt-clean
fmt-check:
	@out="$$(gofmt -s -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

## lint: fmt-check + vet
lint: fmt-check vet

## bench: run benchmarks for the index walk, matchers, content scanning, full scan and history
bench:
	go test -run '^$$' -bench . -benchmem ./internal/repo/ ./internal/gitignore/ ./internal/content/ ./internal/checks/secrets/ ./internal/engine/ ./internal/history/

## scan: build and scan this repository
scan: build
	./bin/repodoctor scan .

clean:
	rm -rf bin
