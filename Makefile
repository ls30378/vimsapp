BIN  := bin/vimsapp
PKG  := ./cmd/vimsapp
DATA ?= $(or $(XDG_DATA_HOME),$(HOME)/.local/share)/vimsapp

.DEFAULT_GOAL := build
.PHONY: build run offline debug test race vet fmt fmt-check check hooks install snapshot clean help

help: ## list the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  %-10s %s\n", $$1, $$2}'

build: ## build bin/vimsapp
	go build -trimpath -o $(BIN) $(PKG)

run: build ## build and start (extra flags: make run ARGS="-pair-phone 1202...")
	./$(BIN) $(ARGS)

offline: build ## browse the message cache without connecting to WhatsApp
	./$(BIN) -offline $(ARGS)

debug: build ## start with the debug log (read it before sharing) in ~/.local/share/vimsapp/debug.log
	VIMSAPP_DEBUG=$(DATA)/debug.log ./$(BIN) $(ARGS)

test: ## run the tests
	go test ./...

race: ## run the tests with the race detector
	go test -race -count=1 ./...

vet: ## go vet
	go vet ./...

fmt: ## format the code
	gofmt -w cmd internal

fmt-check: ## fail if any file isn't formatted
	@out=$$(gofmt -l cmd internal); if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

check: fmt-check vet race ## everything to run before a commit

hooks: ## install the git hooks (needs lefthook)
	lefthook install

install: ## install vimsapp into $(go env GOPATH)/bin
	go install -trimpath $(PKG)

snapshot: ## try a release build in dist/, without publishing (needs goreleaser)
	goreleaser release --snapshot --clean

clean: ## remove build output
	rm -rf bin dist dist-licenses
