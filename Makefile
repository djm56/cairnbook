APP=cairnbook

# The version stamped into the binary: the nearest tag, else the commit, with
# -dirty for uncommitted changes. "dev" outside a git checkout.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build build-linux push dist test vet fmt fmt-check cross scan-invisible scan-local-paths run mutation

build:
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/$(APP) ./cmd/cairnbook

# A Linux binary for a server, built on any machine. The SQLite driver is pure
# Go, so no C toolchain is needed. LINUX_ARCH is amd64 when the server's
# uname -m prints x86_64, and arm64 when it prints aarch64.
LINUX_ARCH ?= amd64

build-linux:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=$(LINUX_ARCH) go build -ldflags "$(LDFLAGS)" -o bin/$(APP)-linux ./cmd/cairnbook

# Builds bin/cairnbook-linux, copies it to the home directory on SERVER, and runs
# its version there. It installs nothing: DEPLOY.md, Upgrade, does that.
# make push SERVER=user@host [SSH_PORT=4422]
SSH_PORT ?= 22

push:
	@test -n "$(SERVER)" || { echo "Set SERVER, as in: make push SERVER=user@host"; exit 1; }
	$(MAKE) build-linux
	scp -P $(SSH_PORT) bin/$(APP)-linux $(SERVER):$(APP)-linux
	ssh -p $(SSH_PORT) $(SERVER) ./$(APP)-linux version

# Release archives: one cairnbook-<VERSION>-<os>-<arch>.tar.gz per DIST_TARGETS entry, each
# holding the binary, LICENSE and README.md, and cairnbook-<VERSION>-SHA256SUMS, all in dist/.
# Run it on a clean checkout with the release's tag as VERSION, as in:
#   make dist VERSION=v0.5.0-rc.1
# It refuses a -dirty or "dev" version, so an archive is always from a known commit. Each
# archive is packed from dist/stage-<VERSION>/, which is left in place (dist/ is git-ignored).
# It uploads nothing: a person makes and publishes the GitHub release.
DIST_TARGETS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

dist:
	@case "$(VERSION)" in *-dirty|dev|"") echo "dist: version '$(VERSION)' is not a release: commit your changes and set VERSION"; exit 1 ;; esac
	@set -e; for t in $(DIST_TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; name=$(APP)-$(VERSION)-$$os-$$arch; \
	  echo "dist: $$name"; \
	  mkdir -p dist/stage-$(VERSION)/$$name; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/stage-$(VERSION)/$$name/$(APP) ./cmd/cairnbook; \
	  cp LICENSE README.md dist/stage-$(VERSION)/$$name/; \
	  tar -C dist/stage-$(VERSION) -czf dist/$$name.tar.gz $$name; \
	done
	@cd dist && if command -v sha256sum >/dev/null 2>&1; then sha256sum $(APP)-$(VERSION)-*.tar.gz; else shasum -a 256 $(APP)-$(VERSION)-*.tar.gz; fi > $(APP)-$(VERSION)-SHA256SUMS
	@cat dist/$(APP)-$(VERSION)-SHA256SUMS

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

# Fails and lists the files when anything is not gofmt-formatted; CI runs it.
fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
	  echo "Not gofmt-formatted (run 'make fmt'):"; echo "$$unformatted"; exit 1; \
	fi

# Cross-compiles and vets the module for each other system the code is built for. go vet
# compiles the _test.go files too, which go build skips, so a break in a test file is caught.
# This is a compile check only: nothing here runs the binaries. Linux is the test target, and
# the other systems are compiled, not run. CI runs it on every pull request.
# NetBSD is pinned to amd64 because modernc.org/sqlite v1.61.0 ships only lib/sqlite_netbsd_amd64.go.
cross:
	GOOS=windows go build ./... && GOOS=windows go vet ./... && GOOS=darwin go build ./... && GOOS=darwin go vet ./... && GOOS=freebsd go build ./... && GOOS=freebsd go vet ./... && GOOS=openbsd go build ./... && GOOS=openbsd go vet ./... && GOOS=netbsd GOARCH=amd64 go build ./... && GOOS=netbsd GOARCH=amd64 go vet ./...

# Fails and lists the files when a tracked file holds a bidirectional override, isolate or mark
# (U+202A to U+202E, U+2066 to U+2069, U+061C), a zero-width or invisible character (U+200B to
# U+200F, U+2060 to U+2065, U+180E, U+00AD), a tag character (U+E0000 to U+E007F), or a
# byte-order mark (U+FEFF). A byte-order mark is refused anywhere, even at the start of a file.
# Such characters can make source read differently from the bytes that run. git grep exits 0 on a
# match and 1 on none, so the result is inverted here. The locale must be UTF-8, or \x{...} is read
# as a byte and is too large; C.UTF-8 exists on the CI runner. CI runs this on every pull request.
# The same target also fails when a tracked *.go file holds a typographic quote (U+2018, U+2019,
# U+201C or U+201D). gofmt turns a doubled ASCII quote in a doc comment into one of these, so such
# text is described in words. Only Go source is checked: Markdown and other docs may use them.
scan-invisible:
	@hits="$$(LC_ALL=C.UTF-8 git grep -I -l -P '[\x{202A}-\x{202E}\x{2060}-\x{2069}\x{200B}-\x{200F}\x{FEFF}\x{061C}\x{180E}\x{00AD}\x{E0000}-\x{E007F}]')"; \
	status=$$?; \
	if [ $$status -eq 0 ]; then \
	  echo "Bidirectional or invisible characters found in these tracked files:"; echo "$$hits"; exit 1; \
	elif [ $$status -ne 1 ]; then \
	  echo "scan-invisible: git grep failed (exit $$status)"; exit $$status; \
	fi; \
	quotes="$$(LC_ALL=C.UTF-8 git grep -I -n -P '[\x{2018}\x{2019}\x{201C}\x{201D}]' -- '*.go')"; \
	qstatus=$$?; \
	if [ $$qstatus -eq 0 ]; then \
	  echo "Typographic quotes found in Go source (file:line:text). gofmt turns a doubled ASCII single quote or backtick in a doc comment into U+201D or U+201C, so describe such text in words:"; printf '%s\n' "$$quotes"; exit 1; \
	elif [ $$qstatus -ne 1 ]; then \
	  echo "scan-invisible: git grep failed for typographic quotes in Go source (exit $$qstatus)"; exit $$qstatus; \
	fi

# Fails and lists the lines when a tracked file holds a local path that names a user or a machine
# layout: a macOS, Linux or root home directory, a mounted volume, or a Windows user directory. The
# placeholder user "you" is allowed, so docs can show where a file goes (/Users/you/ and /home/you/).
# A path is skipped only when a letter, digit, "_", ".", "-", "~" or "$" comes right before it.
# After anything else, such as a backtick, a bracket, a pipe, a comma, a colon or a space, the path
# is caught. So internal/root/x and ../home/x are skipped, and a path in backticks or in a file URL
# is caught. The Windows form is a drive letter, a colon, slashes or backslashes, Users in any case,
# then more slashes or backslashes, and it follows the same rule. Not seen: a WSL path such as
# /mnt/c/Users/..., which has a letter before its slash, and a path after "..." or a period, which
# is skipped. The whole tree is scanned; no file is excluded. git grep exits 0 on a match and 1 on
# none, so the result is inverted here. CI runs this on every pull request.
# The ++ after users is possessive: a doubled separator before you is not split or flagged.
scan-local-paths:
	@hits="$$(git grep -I -n -P '(?<![A-Za-z0-9_.~$$-])(/(Users|home|root|Volumes)/(?!you/)|(?i:[a-z]:[\\/]+users[\\/]++)(?!you[\\/]))')"; \
	status=$$?; \
	if [ $$status -eq 0 ]; then \
	  echo "Local user or machine paths found in these tracked files (file:line:text):"; printf '%s\n' "$$hits"; exit 1; \
	elif [ $$status -ne 1 ]; then \
	  echo "scan-local-paths: git grep failed (exit $$status)"; exit $$status; \
	fi

# ARGS is passed to the binary: make run ARGS=version
run:
	go run -ldflags "$(LDFLAGS)" ./cmd/cairnbook $(ARGS)

# Mutation testing on core and store (issue #12), with Gremlins. It is pinned
# here, not in go.mod, so its dependencies stay out of the module. Slow, so it
# is not in CI. Gremlins takes one package path per run, hence two runs. Each
# prints its own score. See CONTRIBUTING.md, Mutation testing.
GREMLINS ?= github.com/go-gremlins/gremlins/cmd/gremlins@v0.5.1

# The timeout coefficient is raised. At the default, every mutant timed out
# against the short baseline run (first run: 355 of 359 core mutants).
mutation:
	go run $(GREMLINS) unleash --timeout-coefficient 20 ./internal/core
	go run $(GREMLINS) unleash --timeout-coefficient 20 ./internal/store
