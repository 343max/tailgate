# tailgate — publish a local upstream as browser-trusted HTTPS on a headscale
# tailnet.

GO          ?= go
CGO_ENABLED ?= 0
BIN         := tailgate
PREFIX      ?= $(HOME)/bin

.DEFAULT_GOAL := help

.PHONY: help build install test vet fmt check docker

help:
	@echo "tailgate — available targets:"
	@echo "  make build     compile the binary (go build -o tailgate .)"
	@echo "  make install   build and install to $(PREFIX)/tailgate (no sudo)"
	@echo "  make test      run the test suite (go test ./...)"
	@echo "  make vet       static analysis (go vet ./...)"
	@echo "  make fmt       check formatting (gofmt -l .); fails if any file is unformatted"
	@echo "  make check     fmt + vet + test"
	@echo "  make docker    build the container image (docker build -t tailgate:dev .)"

build:
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -o $(BIN) .

install: build
	mkdir -p "$(PREFIX)"
	install -m 0755 "$(BIN)" "$(PREFIX)/$(BIN)"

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

docker:
	docker build -t tailgate:dev .
