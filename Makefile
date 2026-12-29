GO ?= go
BIN ?= bin/cups-console
ADDR ?= 127.0.0.1:18767

.PHONY: run test fmt vet build

run:
	CUPS_CONSOLE_ADDR=$(ADDR) go run ./cmd/server

test:
	go test ./... -count=1

fmt:
	gofmt -w cmd/server/*.go

vet:
	go vet ./...

build:
	go build -trimpath -o $(BIN) ./cmd/server
