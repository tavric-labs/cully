PREFIX ?= $(HOME)/.local

.PHONY: build install

build:
	mkdir -p build
	CGO_ENABLED=0 go build -o build/ ./cmd/...

install: build
	mkdir -p "$(PREFIX)/bin"
	install -m 0755 build/cully build/cully-data build/cully-mcp build/cully-web "$(PREFIX)/bin/"
