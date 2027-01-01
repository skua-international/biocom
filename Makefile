.PHONY: all build run clean test lint docker-build help

# Build variables
BUILD_DIR := ./build
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS := -ldflags="-w -s -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)"

# Go variables
GOOS ?= linux
GOARCH ?= amd64

all: lint test build

## build: Build the bot
build:
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -mod=vendor $(LDFLAGS) -o $(BUILD_DIR)/biocom ./cmd/biocom

## test: Run tests
test:
	go test -mod=vendor -v -race -cover ./...

## lint: Run linters
lint:
	@which golangci-lint > /dev/null || (echo "Installing golangci-lint..." && go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest)
	golangci-lint run ./...

## fmt: Format code
fmt:
	go fmt ./...
	goimports -w .

## clean: Clean build artifacts
clean:
	@rm -rf $(BUILD_DIR)
	@go clean -cache
	@echo "Cleaned."

## deps: Vendor dependencies
deps:
	go mod tidy
	go mod vendor

## docker-build: Build the image
docker-build:
	docker build -t biocom:latest .

help:
	@echo "Available targets:"
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'
