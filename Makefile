# Everyday tasks.

BIN     := arm32on64
PREFIX  ?= $(HOME)/.local
# The runtime bundle to build into the binary (runtime/build.sh makes it).
BUNDLE  ?= build/runtime/bundle
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0
# The project's Go files that are there: those git tracks and new ones it does not ignore, not what lies in a folder of
# notes or copies beside them. Without git, as from a source archive, every file. And the packages they make.
GOFILES  = $(wildcard $(shell git ls-files -co --exclude-standard -- '*.go' 2>/dev/null || find . -name '*.go'))
PACKAGES = $(addprefix ./,$(patsubst %/,%,$(sort $(dir $(GOFILES)))))
# Its shell scripts, found the same way.
SCRIPTS  = $(wildcard $(shell git ls-files -co --exclude-standard -- '*.sh' 2>/dev/null || find . -name '*.sh'))

.PHONY: build install check fmt vet test race lint vuln runtime bootstrap test-apps app app-test notices dist release-prepare clean

## build: the binary, in dist/, with the runtime from $(BUNDLE) built in when it is there, and the version
## scripts/build-version.sh gives: X.Y.Z on a clean checkout of tag vX.Y.Z, X.Y.Z-dev+<commit> anywhere else
build:
	@if [ -f "$(BUNDLE)/bundle.json" ]; then $(MAKE) --no-print-directory runtime; fi
	CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/kanggu12/arm32on64/internal/version.Version=$$(scripts/build-version.sh)" \
		-o dist/$(BIN) ./cmd/arm32on64

## install: copy the binary to $(PREFIX)/bin
install: build
	mkdir -p $(PREFIX)/bin
	install -m 0755 dist/$(BIN) $(PREFIX)/bin/$(BIN)

## check: what every change has to pass
check: fmt vet lint test

fmt:
	@out=$$(gofmt -l $(GOFILES)); if [ -n "$$out" ]; then echo "not gofmt'ed:"; echo "$$out"; exit 1; fi

vet:
	go vet $(PACKAGES)

## lint: every shell script of the project, with shellcheck; one that sources another is read together with it
lint:
	shellcheck -x -P SCRIPTDIR -P . $(SCRIPTS)

## test: go test, with a line for each test that did not run; on CI one that is not listed as such fails the run
test:
	go run ./internal/testrun -count=1 $(PACKAGES)

## race: the tests with Go's race detector, in a temporary folder with a space in its name, as a person's may have
race:
	@d=$$(mktemp -d) && mkdir "$$d/a folder" && trap 'rm -rf "$$d"' EXIT && TMPDIR="$$d/a folder" go run ./internal/testrun -race -count=1 $(PACKAGES)

## vuln: known vulnerabilities in the code the command runs, Go's own library included, on each system
vuln:
	go install $(GOVULNCHECK)
	for os in linux darwin windows; do GOOS=$$os $$(go env GOPATH)/bin/govulncheck $(PACKAGES) || exit 1; done

## runtime: copy the runtime bundle into internal/runtime/embedded, where the build embeds it
runtime:
	@test -f "$(BUNDLE)/bundle.json" || { echo "no runtime bundle at $(BUNDLE): build it with runtime/build.sh"; exit 1; }
	find internal/runtime/embedded -mindepth 1 -maxdepth 1 ! -name README.md -exec rm -rf {} +
	cp -R "$(BUNDLE)"/. internal/runtime/embedded/

## dist: every file a release carries, in dist/release, with the runtime from $(BUNDLE) built in when it is
## there (otherwise the one make runtime copied in before); VERSION=X.Y.Z names another version than version.Release
dist:
	@if [ -f "$(BUNDLE)/bundle.json" ]; then $(MAKE) --no-print-directory runtime; fi
	scripts/dist.sh $(VERSION)

## release-prepare: the files a release is made of, changed for VERSION=X.Y.Z and checked; it says what comes next
release-prepare:
	@scripts/release-prepare.sh "$(VERSION)"

## bootstrap: rebuild the bootstrap dex from bootstrap/src (needs a JDK and the Android SDK)
bootstrap:
	bootstrap/build.sh

## test-apps: build the 32-bit test apps into build/test-apps (needs the NDK too)
test-apps:
	tests/apps/build.sh

## app: the app for the phone, in build/app (needs a JDK, the Android SDK and NDK, and the runtime built in); ABI=x86_64
## makes the test build for an x86_64 emulator, ABI=both one with both
app:
	@if [ -f "$(BUNDLE)/bundle.json" ]; then $(MAKE) --no-print-directory runtime; fi
	app/build.sh --abi $(or $(ABI),arm64-v8a)

## app-test: the tests of the app's logic (needs a JDK and the Android SDK's platform 34)
app-test:
	app/test.sh

## notices: docs/THIRD_PARTY_NOTICES.md from what the command is built from; run it after a dependency changes
notices:
	scripts/third-party-notices.sh

clean:
	rm -rf dist build/app
	find internal/runtime/embedded -mindepth 1 -maxdepth 1 ! -name README.md -exec rm -rf {} +
