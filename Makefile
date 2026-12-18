export CGO_ENABLED = 0
export GOFLAGS = -trimpath
SHELL = bash
.SHELLFLAGS = -o pipefail -c
PKG ?= ./...
LINTER ?= go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: check test lint cross race e2e windows release icon

check: ; @$(MAKE) -s -j3 test lint cross

test: ; @go test -timeout 30s -json $(PKG) | go run ./internal/tools/testbudget

lint: ; @$(LINTER) fmt --diff ./... && $(LINTER) run ./...

cross: ; @GOOS=windows go build ./... && GOOS=darwin GOARCH=arm64 go build ./...

race: ; @CGO_ENABLED=1 GORACE=atexit_sleep_ms=0 go test -race -timeout 120s $(PKG)

# e2e asks the real language servers and claude, which have to be installed. Run it by hand. It costs no tokens.
e2e: ; @go test -tags e2e -count 1 -timeout 5m ./internal/app/change

# windows builds the program for the laptop.
windows: ; @mkdir -p bin && GOOS=windows GOARCH=amd64 go build -ldflags "-s -w" -o bin/granska.exe . && ls -lh bin/granska.exe

# release builds the programs for a GitHub release into dist, named as gunim's updates look for them, as
# make release VERSION=v1.2.0. The release workflow signs SHA256SUMS.
VERSION ?= dev
release: ; @rm -rf dist && mkdir dist && v=$(VERSION) && n=dist/granska_$${v#v} && \
	GOOS=windows GOARCH=amd64 go build -ldflags "-s -w -X main.version=$(VERSION)" -o $${n}_windows_amd64.exe . && \
	GOOS=linux GOARCH=amd64 go build -ldflags "-s -w -X main.version=$(VERSION)" -o $${n}_linux_amd64 . && \
	cd dist && sha256sum granska_* > SHA256SUMS && ls -lh

# icon draws the icon into rsrc_windows_amd64.syso, which go build puts into the Windows program. Run it after a change
# to internal/logo, and commit the file.
icon: ; @f=$$(mktemp --suffix .ico) && go run ./internal/tools/ico $$f && \
	go run github.com/tc-hib/go-winres@v0.3.3 simply --icon $$f --manifest none --arch amd64 --out rsrc
