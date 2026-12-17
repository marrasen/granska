export CGO_ENABLED = 0
export GOFLAGS = -trimpath
SHELL = bash
.SHELLFLAGS = -o pipefail -c
PKG ?= ./...
LINTER ?= go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: check test lint cross race windows

check: ; @$(MAKE) -s -j3 test lint cross

test: ; @go test -timeout 30s -json $(PKG) | go run ./internal/tools/testbudget

lint: ; @$(LINTER) fmt --diff ./... && $(LINTER) run ./...

cross: ; @GOOS=windows go build ./... && GOOS=darwin GOARCH=arm64 go build ./...

race: ; @CGO_ENABLED=1 GORACE=atexit_sleep_ms=0 go test -race -timeout 120s $(PKG)


# windows builds the program for the laptop.
windows: ; @mkdir -p bin && GOOS=windows GOARCH=amd64 go build -ldflags "-s -w" -o bin/granska.exe . && ls -lh bin/granska.exe
