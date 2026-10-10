# Soft Serve with Sprinkles — build helpers.
#
# The web UI (web/, React + Vite + Tailwind) builds into pkg/webui/dist and is
# embedded into the single `soft` binary via //go:embed. So a release build is
# just: build the UI, then `go build`.

WEB_DIR := web
DIST    := pkg/webui/dist
BINARY  := soft

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null)-sprinkles
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null)
CDATE   := $(shell git show -s --format=%cI HEAD 2>/dev/null)
LDFLAGS := -s -w -X main.Version=$(VERSION) -X main.CommitSHA=$(COMMIT) -X main.CommitDate=$(CDATE)

.DEFAULT_GOAL := build
.PHONY: build web go-build dev test clean help

build: web go-build ## Build the web UI then the single binary (UI embedded)

$(WEB_DIR)/node_modules: $(WEB_DIR)/package.json
	pnpm --dir $(WEB_DIR) install
	@touch $@

web: $(WEB_DIR)/node_modules ## Build the embedded web UI into pkg/webui/dist
	pnpm --dir $(WEB_DIR) build

go-build: ## Compile the soft binary (embeds whatever is in pkg/webui/dist)
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/soft

dev: ## Print how to run the backend + Vite dev server
	@echo "Run in two terminals:"
	@echo "  1) go run ./cmd/soft serve"
	@echo "  2) pnpm --dir $(WEB_DIR) dev      # :5173, proxies /api -> :23232"

test: ## Run Go tests + frontend type-check and unit tests
	go test ./...
	pnpm --dir $(WEB_DIR) exec tsc -b
	pnpm --dir $(WEB_DIR) test

clean: ## Remove build artifacts (keeps dist/.gitkeep)
	rm -f $(BINARY)
	find $(DIST) -mindepth 1 ! -name .gitkeep -delete

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'
