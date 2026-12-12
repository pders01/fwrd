.PHONY: build test test-unit test-integration clean run tools lint security modernize coverage help release release-snapshot

# Variables
BINARY_NAME=fwrd
BINARY_PATH=./$(BINARY_NAME)
MAIN_PATH=./cmd/rss
COVERAGE_FILE=coverage.out
COVERAGE_HTML=coverage.html
TOOLS_DIR=$(CURDIR)/.tools/bin
GOLANGCI_LINT_VERSION=v2.12.2
GOLANGCI_LINT=$(TOOLS_DIR)/golangci-lint

# Default target
all: build

## help: Display this help message
help:
	@echo "fwrd"
	@echo ""
	@echo "Available targets:"
	@awk 'BEGIN {FS = ":.*##"; printf "\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  %-20s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

## build: Build fwrd binary
build:
	@echo "Building $(BINARY_NAME)..."
	@go build -o $(BINARY_PATH) $(MAIN_PATH)
	@echo "Build complete: $(BINARY_PATH)"

## run: Build and run fwrd
run: build
	@echo "Running $(BINARY_NAME)..."
	@$(BINARY_PATH)

## test: Run all tests (Go unit and integration, JavaScript toggles)
test: test-unit test-integration test-web

.PHONY: test-web
## test-web: Run progressive enhancement tests (Node.js 18+)
test-web:
	@node --test internal/web/toggles.test.cjs

## test-unit: Run unit tests only
test-unit:
	@echo "Running unit tests..."
	@go test -v ./cmd/... ./internal/...

## test-integration: Run self-contained integration tests
test-integration:
	@echo "Running integration tests..."
	@cd test/integration && go test -v -timeout 30s

## test-race: Run tests with race condition detection
test-race:
	@echo "Running tests with race detection..."
	@go test -race -v ./...

## coverage: Generate test coverage report
coverage:
	@echo "Generating coverage report..."
	@go test -coverprofile=$(COVERAGE_FILE) ./internal/...
	@go tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)
	@echo "Coverage report generated: $(COVERAGE_HTML)"
	@go tool cover -func=$(COVERAGE_FILE)

## tools: Install pinned development tools under .tools/bin
tools: $(GOLANGCI_LINT)

$(GOLANGCI_LINT): go.mod go.sum
	@echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION)..."
	@mkdir -p $(TOOLS_DIR)
	@GOTOOLCHAIN=$$(go env GOVERSION) GOBIN=$(TOOLS_DIR) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

## lint: Run Go linters
lint: $(GOLANGCI_LINT)
	@echo "Running linters with $$($(GOLANGCI_LINT) version)..."
	@$(GOLANGCI_LINT) run ./...
	@echo "Running gofmt..."
	@gofmt -l -s .

## security: Scan reachable dependencies for known vulnerabilities
security:
	@GOTOOLCHAIN=$$(go env GOVERSION) go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...

## modernize: Apply Go-idiom upgrades (any, min/max, range-over-int, etc.) via gopls.
##            Requires gopls on PATH; install with: go install golang.org/x/tools/gopls@latest
modernize:
	@echo "Running modernize via gopls..."
	@if ! command -v gopls > /dev/null; then \
		echo "gopls not installed. Install with: go install golang.org/x/tools/gopls@latest"; \
		exit 1; \
	fi
	@gopls codeaction -kind=source.fixAll -exec ./... 2>&1 | tee /tmp/fwrd-modernize.log; \
		echo "Done. Review with: git diff"

## fmt: Format Go code
fmt:
	@echo "Formatting code..."
	@go fmt ./...
	@gofmt -s -w .

## clean: Remove build artifacts and test cache
clean:
	@echo "Cleaning build artifacts..."
	@rm -f $(BINARY_PATH)
	@rm -f $(COVERAGE_FILE) $(COVERAGE_HTML)
	@go clean -testcache
	@echo "Clean complete"

## install: Install fwrd to GOPATH/bin
install:
	@echo "Installing $(BINARY_NAME) to GOPATH/bin..."
	@install_dir="$$(go env GOBIN)"; \
		if [ -z "$$install_dir" ]; then install_dir="$$(go env GOPATH)/bin"; fi; \
		mkdir -p "$$install_dir" && go build -o "$$install_dir/$(BINARY_NAME)" $(MAIN_PATH)
	@echo "Installation complete"

## deps: Download and tidy dependencies
deps:
	@echo "Downloading dependencies..."
	@go mod download
	@go mod tidy
	@echo "Dependencies updated"

## dev: Run fwrd in development mode with auto-rebuild
dev:
	@if command -v air > /dev/null; then \
		air; \
	else \
		echo "Air not installed. Install with: go install github.com/cosmtrek/air@latest"; \
		echo "Running without auto-reload..."; \
		make run; \
	fi

## bench: Run benchmarks
bench:
	@echo "Running benchmarks..."
	@go test -bench=. -benchmem ./...

## mod-update: Update all dependencies to latest versions
mod-update:
	@echo "Updating dependencies to latest versions..."
	@go get -u ./...
	@go mod tidy
	@echo "Dependencies updated"

## check: Run all checks (lint, test, build)
check: lint test build
	@echo "All checks passed!"

# CI/CD targets
## ci: Run CI pipeline
ci: deps lint test-unit build
	@echo "CI pipeline complete"

## docker-build: Build Docker image
docker-build:
	@echo "Building Docker image..."
	@docker build -t $(BINARY_NAME):latest .

## docker-run: Run fwrd in Docker
docker-run: docker-build
	@echo "Running fwrd in Docker..."
	@docker run -it --rm $(BINARY_NAME):latest

## release: Create a new release using GoReleaser
release:
	@echo "Creating release with GoReleaser..."
	@goreleaser release --clean

## release-snapshot: Create a snapshot release using GoReleaser
release-snapshot:
	@echo "Creating snapshot release with GoReleaser..."
	@goreleaser release --snapshot --clean