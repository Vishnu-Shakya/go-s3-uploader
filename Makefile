SHELL := /bin/sh
.DEFAULT_GOAL := all

GO_INSTALL_DIR := $(CURDIR)/.tools/go
GO ?= go
# Resolve Go through env at execution time, including after a first-time install.
RUN_GO = env PATH="$(GO_INSTALL_DIR)/bin:$(PATH)" "$(GO)"
export PATH := $(GO_INSTALL_DIR)/bin:$(PATH)
DOCKER ?= docker
BINARY ?= bin/server
IMAGE ?= cloudroom-backend
PORT ?= 8080
TARGET_ARCH ?= amd64
# Prefer a standalone clone's .env, then the local fullstack workspace's .env.
ENV_FILE ?= $(if $(wildcard .env),.env,$(if $(wildcard ../.env),../.env,.env))
SERVER_ARGS ?=

.PHONY: all help check-go check-docker install deps test build build-linux run start docker-build docker-run

all: test build

help:
	@printf '%s\n' \
	  'make                Download dependencies, test, and build the Go server' \
	  'make install        Install Go if needed, then download dependencies' \
	  'make test           Run Go race tests' \
	  'make build          Download dependencies and build bin/server' \
	  'make build-linux    Cross-compile the server for Linux/amd64 containers' \
	  'make run            Download dependencies, build, and start the server' \
	  'make start          Start the existing binary (no Go toolchain needed)' \
	  'make docker-build   Build the server image without local Go' \
	  'make docker-run     Build and run the image with ENV_FILE (default port 8080)' \
	  'Overrides: ENV_FILE=/path/to/.env PORT=8080 IMAGE=cloudroom-backend'

check-go:
	@sh scripts/install-go.sh "$(GO_INSTALL_DIR)" "$(GO)"

check-docker:
	@command -v "$(DOCKER)" >/dev/null 2>&1 || { \
	  printf '%s\n' 'Docker is not installed. Configure your host to build the repository Dockerfile, or install Go 1.24+.' >&2; \
	  exit 1; \
	}

install: deps

deps: check-go
	$(RUN_GO) mod download

test: deps
	$(RUN_GO) test -race ./...

build: deps
	@mkdir -p "$(dir $(BINARY))"
	$(RUN_GO) build -trimpath -o "$(BINARY)" ./cmd/server

# Match the ECS template architecture; this output is not an Amplify static site.
build-linux: deps
	@mkdir -p "$(dir $(BINARY))linux-$(TARGET_ARCH)"
	CGO_ENABLED=0 GOOS=linux GOARCH=$(TARGET_ARCH) $(RUN_GO) build -trimpath -o "$(dir $(BINARY))linux-$(TARGET_ARCH)/server" ./cmd/server

# Keep startup separate so production does not reinstall or rebuild on restarts.
run: build
	$(MAKE) start

start:
	@test -x "$(BINARY)" || { printf '%s\n' 'Server binary missing. Run make build first.' >&2; exit 1; }
	"$(abspath $(BINARY))" -env "$(ENV_FILE)" $(SERVER_ARGS)

docker-build: check-docker
	$(DOCKER) build -t "$(IMAGE)" .

docker-run: docker-build
	@test -f "$(ENV_FILE)" || { printf '%s\n' 'Create and configure ENV_FILE before running the container locally.' >&2; exit 1; }
	$(DOCKER) run --rm --env-file "$(ENV_FILE)" -e LISTEN_ADDR=:8080 -p "$(PORT):8080" "$(IMAGE)"
