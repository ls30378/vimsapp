BIN  := bin/wa-tui
PKG  := ./cmd/wa-tui
DATA := $(HOME)/.local/share/wa-tui

.DEFAULT_GOAL := build
.PHONY: build run offline debug test race vet fmt fmt-check check install clean help

help: ## list the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  %-10s %s\n", $$1, $$2}'

build: ## build bin/wa-tui
	go build -trimpath -o $(BIN) $(PKG)

run: build ## build and start (extra flags: make run ARGS="-pair-phone 383...")
	./$(BIN) $(ARGS)

offline: build ## browse the message cache without connecting to WhatsApp
	./$(BIN) -offline $(ARGS)

debug: build ## start with the debug log (no message text) in ~/.local/share/wa-tui/debug.log
	WA_TUI_DEBUG=$(DATA)/debug.log ./$(BIN) $(ARGS)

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

install: ## install wa-tui into $(go env GOPATH)/bin
	go install -trimpath $(PKG)

clean: ## remove build output
	rm -rf bin
