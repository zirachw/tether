GO ?= go
GOLANGCI_LINT ?= golangci-lint
BIN_DIR := bin

ifeq ($(OS),Windows_NT)
BIN := $(BIN_DIR)/tether.exe
else
BIN := $(BIN_DIR)/tether
endif

TETHER := $(GO) run ./cmd/tether
HOOKS ?= safety

.PHONY: help build status preview-sync sync preview-sessions sessions choose-sessions \
	preview-share share preview-claude claude preview-t3 t3 preview-agy agy \
	preview-skills skills pull-skills preview-mcp mcp init-config preview-config config \
	export preview-import import preview-update update check test lint

help: ## List all targets
	@grep -E '^[a-z0-9-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | expand -t 20

build: ## Build static Go binary under bin/
	CGO_ENABLED=0 $(GO) build -o $(BIN) ./cmd/tether

status: ## Show detected harnesses, session counts, skill drift, and MCP state
	$(TETHER) status

preview-sync: ## Dry-run all detected session, skill, MCP, and config sync targets
	$(TETHER) sync --preview --hooks $(HOOKS)

sync: ## Sync all detected sessions, skills, MCP servers, and configs
	$(TETHER) sync --hooks $(HOOKS)

preview-sessions: ## Dry-run all session sync targets (Claude Desktop, Antigravity, T3 Code)
	$(TETHER) sessions --preview

sessions: ## Run all detected session sync targets
	$(TETHER) sessions

choose-sessions: ## Interactively review and pick session sync actions before applying
	$(TETHER) sessions --choose

preview-share: ## Preview sharing chats across harnesses (pass SHARE_FLAGS="--to all --days 7")
	$(TETHER) share --preview $(SHARE_FLAGS)

share: ## Share chats across Claude, Codex, OpenCode, Antigravity, and T3 Code (interactive or via SHARE_FLAGS)
	$(TETHER) share $(SHARE_FLAGS)

preview-claude: ## Dry-run Claude Desktop sidebar sync across accounts and API use
	$(TETHER) claude --preview

claude: ## Sync Claude Desktop sidebars and repair entries across account folders
	$(TETHER) claude

preview-t3: ## Dry-run importing Claude, Codex, Antigravity, and OpenCode sessions into T3 Code
	$(TETHER) t3 --preview

t3: ## Back up statev2.sqlite and sync Claude, Codex, Antigravity, and OpenCode sessions into T3 Code
	$(TETHER) t3

preview-agy: ## Dry-run two-way Antigravity Desktop and T3 ACP conversation sync
	$(TETHER) agy --preview

agy: ## Sync Antigravity Desktop and T3 ACP conversations in both directions
	$(TETHER) agy

preview-skills: ## Show skill hash drift across ~/.tether/skills and every detected harness
	$(TETHER) skills --preview

skills: ## Copy canonical skills from ~/.tether/skills to every detected harness
	$(TETHER) skills

pull-skills: ## Pull newer skill edits from harnesses back into ~/.tether/skills
	$(TETHER) skills --pull

preview-mcp: ## Dry-run syncing ~/.tether/mcp.json to every detected harness
	$(TETHER) mcp --preview

mcp: ## Sync ~/.tether/mcp.json non-destructively to every detected harness
	$(TETHER) mcp

init-config: ## Seed missing files in ~/.tether from generic templates without overwriting
	$(TETHER) init-config

preview-config: ## Dry-run syncing ~/.tether rules and hooks into detected harnesses
	$(TETHER) config --preview --hooks $(HOOKS)

config: ## Sync ~/.tether rules and hooks into detected harnesses
	$(TETHER) config --hooks $(HOOKS)

export: ## Export private ~/.tether bundle with manifest.json under bundles/
	$(TETHER) export $(EXPORT_FLAGS)

preview-import: ## Preview importing a handover archive (pass BUNDLE=path/to/archive.zip)
	$(TETHER) import "$(BUNDLE)" --preview $(IMPORT_FLAGS)

import: ## Verify checksums and import a handover archive (pass BUNDLE=path/to/archive.zip)
	$(TETHER) import "$(BUNDLE)" $(IMPORT_FLAGS)

preview-update: ## Show how each installed harness CLI would be updated, and where
	$(TETHER) update --preview $(NAME)

update: ## Update each installed harness CLI in its own place (pass NAME=codex for one)
	$(TETHER) update $(NAME)

check: ## Run deterministic AST checks on cmd, internal, and tests
	$(TETHER) check cmd internal tests

test: ## Run offline Go tests under tests/ using temporary folders and SQLite databases
	$(GO) test -v ./tests/...

lint: ## Run golangci-lint checks and formatting verification
	$(GOLANGCI_LINT) run
