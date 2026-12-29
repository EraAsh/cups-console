GO ?= /opt/data/tools/go/bin/go

.PHONY: run build fmt test

run:
	$(GO) run ./cmd/server

build:
	mkdir -p bin
	$(GO) build -trimpath -ldflags='-s -w' -o bin/cups-console ./cmd/server

fmt:
	$(GO) fmt ./...

test:
	$(GO) test ./...
