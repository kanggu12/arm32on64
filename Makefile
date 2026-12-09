# Everyday tasks.

BIN     := arm32on64
PREFIX  ?= $(HOME)/.local
# The runtime bundle to build into the binary (runtime/build.sh makes it).
BUNDLE  ?= build/runtime/bundle

.PHONY: build install check fmt vet test runtime bootstrap test-apps notices clean

## build: the binary, in dist/, with the runtime from $(BUNDLE) built in when it is there
build:
	@if [ -f "$(BUNDLE)/bundle.json" ]; then $(MAKE) --no-print-directory runtime; fi
	CGO_ENABLED=0 go build -trimpath -o dist/$(BIN) ./cmd/arm32on64

## install: copy the binary to $(PREFIX)/bin
install: build
	install -Dm0755 dist/$(BIN) $(PREFIX)/bin/$(BIN)

## check: what every change has to pass
check: fmt vet test

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "not gofmt'ed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

test:
	go test -count=1 ./...

## runtime: copy the runtime bundle into internal/runtime/embedded, where the build embeds it
runtime:
	@test -f "$(BUNDLE)/bundle.json" || { echo "no runtime bundle at $(BUNDLE): build it with runtime/build.sh"; exit 1; }
	find internal/runtime/embedded -mindepth 1 -maxdepth 1 ! -name README.md -exec rm -rf {} +
	cp -R "$(BUNDLE)"/. internal/runtime/embedded/

## bootstrap: rebuild the bootstrap dex from bootstrap/src (needs a JDK and the Android SDK)
bootstrap:
	bootstrap/build.sh

## test-apps: build the 32-bit test apps into build/test-apps (needs the NDK too)
test-apps:
	tests/apps/build.sh

## notices: docs/THIRD_PARTY_NOTICES.md from what the command is built from; run it after a dependency changes
notices:
	scripts/third-party-notices.sh

clean:
	rm -rf dist
	find internal/runtime/embedded -mindepth 1 -maxdepth 1 ! -name README.md -exec rm -rf {} +
