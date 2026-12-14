# tailgate — publish local upstreams as browser-trusted HTTPS on a tailnet.

GO          ?= go
CGO_ENABLED ?= 0
BIN         := tailgate
VERSION     ?= dev
PREFIX      ?= $(HOME)/bin
XCODEGEN    ?= xcodegen
APP_DIR     ?= $(HOME)/Applications
APP_BUILD   := app/build
LDFLAGS     := -X github.com/343max/tailgate/internal/cli.Version=$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help build test vet fmt check app install-app install-cli release

help:
	@echo "tailgate — available targets:"
	@echo "  make build        compile the CLI/helper (go build -o tailgate ./cmd/tailgate)"
	@echo "  make app          build Tailgate.app (Go helper + SwiftUI app)"
	@echo "  make install-app  copy Tailgate.app to $(APP_DIR)"
	@echo "  make install-cli  symlink $(PREFIX)/tailgate to the app helper"
	@echo "  make test         run the Go test suite"
	@echo "  make vet          static analysis (go vet ./...)"
	@echo "  make fmt          check formatting (gofmt -l .)"
	@echo "  make check        fmt + vet + test"
	@echo "  make release VERSION=0.1.0   build, sign, notarize, and package a release"

build:
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/tailgate

app: build
	$(XCODEGEN) generate --spec app/project.yml
	xcodebuild -project app/Tailgate.xcodeproj -scheme Tailgate -configuration Debug \
		-derivedDataPath $(APP_BUILD) build

install-app: app
	mkdir -p "$(APP_DIR)"
	rm -rf "$(APP_DIR)/Tailgate.app"
	cp -R "$(APP_BUILD)/Build/Products/Debug/Tailgate.app" "$(APP_DIR)/"

install-cli: install-app
	mkdir -p "$(PREFIX)"
	ln -sf "$(APP_DIR)/Tailgate.app/Contents/Helpers/tailgate" "$(PREFIX)/tailgate"

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	@out="$$(gofmt -l .)"; \
	if [ -n "$$out" ]; then \
		echo "gofmt needed on:"; \
		echo "$$out"; \
		exit 1; \
	fi

check: fmt vet test

release:
	./scripts/release.sh "$(VERSION)"
