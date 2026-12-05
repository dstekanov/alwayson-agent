GO      ?= go
BIN     ?= bin/alwayson

.PHONY: build test vet

build:
	@mkdir -p $(dir $(BIN))
	$(GO) build -trimpath -o $(BIN) ./cmd/alwayson

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...
