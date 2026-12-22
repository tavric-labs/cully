PREFIX ?= $(HOME)/.local
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' | tr -cd 'A-Za-z0-9._+-')
ifeq ($(VERSION),)
VERSION := dev
endif
export VERSION
LDFLAGS := -X main.version=$$VERSION

.PHONY: build install check

build:
	mkdir -p build
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o build/ ./cmd/...

install: build
	mkdir -p "$(PREFIX)/bin"
	install -m 0755 build/cully build/cully-data build/cully-mcp build/cully-web "$(PREFIX)/bin/"

# check runs the same Go checks as the Lint and Unit Test workflows.
check:
	test -z "$$(gofmt -l cmd internal migrations skills tests)"
	go vet ./...
	go test ./... -race -count=1 -timeout=15m
