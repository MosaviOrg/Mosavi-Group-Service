# Makefile for Mosavi Group Service

# Go parameters
GOCMD=go
GOBUILD=$(GOCMD) build
GOCLEAN=$(GOCMD) clean
GOTEST=$(GOCMD) test
GOGET=$(GOCMD) get
GOMOD=$(GOCMD) mod
GOFMT=gofmt
GOLINT=golangci-lint

# Binary name
BINARY_NAME=mosavi-group-service
BINARY_UNIX=$(BINARY_NAME)_unix

# Build flags
BUILD_FLAGS=-v
LDFLAGS=-ldflags "-X main.Version=$(VERSION) -X main.BuildTime=$(shell date -u '+%Y-%m-%d_%H:%M:%S')"

.PHONY: all build clean test deps lint fmt vet security help

all: test build ## Run tests and build

help: ## Display this help screen
	@echo "Available targets:"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-15s %s\n", $$1, $$2}'

build: ## Build the application
	$(GOBUILD) $(BUILD_FLAGS) $(LDFLAGS) -o $(BINARY_NAME) -v .

build-linux: ## Build the application for Linux
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GOBUILD) $(BUILD_FLAGS) $(LDFLAGS) -o $(BINARY_UNIX) -v .

clean: ## Clean build artifacts
	$(GOCLEAN)
	rm -f $(BINARY_NAME)
	rm -f $(BINARY_UNIX)

test: ## Run all tests that need no external services (integration tests are behind -tags integration or need a running service)
	$(GOTEST) -v ./...

test-unit: ## Run unit tests
	$(GOTEST) -v -race ./internal/...

test-integration: ## Run integration tests
	$(GOTEST) -v ./tests/integration/...

test-hurl: ## Run Hurl Integration tests (requires hurl installed)
	hurl --test tests/hurl/*.hurl

test-newman: ## Run Newman Integration tests - dev (requires newman installed)
	newman run tests/api/UpdateMetadata.postman_collection.json \
		-e tests/api/environments/dev.environment.json \
		--verbose

test-all: test-unit test-integration ## Run unit and integration tests

test-ci: ## Run tests for CI (with coverage)
	$(GOTEST) -v -race -coverprofile=coverage.out -covermode=atomic ./internal/...
	$(GOCMD) tool cover -func=coverage.out

test-coverage: ## Run tests with coverage report
	$(GOTEST) -race -coverprofile=coverage.out -covermode=atomic ./...
	$(GOCMD) tool cover -html=coverage.out -o coverage.html

race: ## Run tests with race detector
	$(GOTEST) -race -short ./...

deps: ## Download dependencies
	$(GOMOD) download
	$(GOMOD) tidy

# Linting and formatting targets (developer friendly)
lint-install: ## Install golangci-lint
	@if ! which golangci-lint > /dev/null; then \
		echo "Installing golangci-lint..."; \
		curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh | sh -s -- -b $$(go env GOPATH)/bin latest; \
	else \
		echo "golangci-lint is already installed"; \
	fi

lint: lint-install ## Run linters (basic mode: show issues without blocking work)
	$(GOLINT) run --timeout=5m

lint-fix: lint-install ## Run linters with auto-fix (developer friendly: fixes automatically)
	$(GOLINT) run --timeout=5m --fix

lint-strict: lint-install ## Run strict linting (for CI)
	$(GOLINT) run --timeout=5m --issues-exit-code=1

fmt: ## Format Go code (essential: code formatting)
	$(GOFMT) -s -w .
	goimports -w . 2>/dev/null || echo "goimports not available, install with: go install golang.org/x/tools/cmd/goimports@latest"

fmt-check: ## Check if code is formatted (for CI)
	@if [ "$$(gofmt -s -l . | wc -l)" -gt 0 ]; then \
		echo "The following files are not formatted:"; \
		gofmt -s -l .; \
		echo "Please run 'make fmt'"; \
		exit 1; \
	fi

auto-fix: fmt lint-fix ## Automatically fix everything that can be fixed (recommended)
	@echo "✅ Auto-fix finished. Review the changes in your editor."

vet: ## Run go vet
	$(GOCMD) vet ./...

# Security scanning
security-install: ## Install gosec
	@if ! which gosec > /dev/null; then \
		echo "Installing gosec..."; \
		curl -sfL https://raw.githubusercontent.com/securecodewarrior/gosec/master/install.sh | sh -s -- -b $$(go env GOPATH)/bin v2.21.4; \
	else \
		echo "gosec is already installed"; \
	fi

security: security-install ## Run security scan with gosec
	gosec ./...

security-json: security-install ## Run security scan and output JSON
	gosec -fmt json -out gosec-results.json ./...

# Development helpers
dev-setup: deps lint-install security-install ## Set up development environment
	@echo "Development environment setup complete"

check: fmt-check vet lint test ## Run all checks (format, vet, lint, test)

ci: check security ## Run all CI checks

# Run the application
run: build ## Run the application
	./$(BINARY_NAME)

run-dev: ## Run from source (reads env.toml in the current directory)
	$(GOCMD) run .

# Generate swagger documentation
swag: ## Generate swagger documentation
	@if ! which swag > /dev/null; then \
		echo "Installing swag..."; \
		go install github.com/swaggo/swag/cmd/swag@v1.16.6; \
	fi
	swag init -g ./internal/server/http/create.go -o ./docs

# Cleanup targets
clean-deps: ## Clean module cache
	$(GOCMD) clean -modcache

clean-all: clean clean-deps ## Clean everything
	rm -f coverage.out coverage.html
	rm -f gosec-results.json