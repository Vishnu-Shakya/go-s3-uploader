SHELL := /bin/sh
.DEFAULT_GOAL := all

GO ?= go
DOCKER ?= docker
BINARY ?= bin/server
IMAGE ?= cloudroom-backend
PORT ?= 8080
# Prefer a standalone clone's .env, then the local fullstack workspace's .env.
ENV_FILE ?= $(if $(wildcard .env),.env,$(if $(wildcard ../.env),../.env,.env))
SERVER_ARGS ?=

.PHONY: all help check-go check-docker install deps test build run start docker-build docker-run

all: test build

help:
	@printf '%s\n' \
	  'make                Download dependencies, test, and build the Go server' \
	  'make install        Download Go dependencies' \
	  'make test           Run Go race tests' \
	  'make build          Download dependencies and build bin/server' \
	  'make run            Download dependencies, build, and start the server' \
	  'make start          Start the existing binary (no Go toolchain needed)' \
	  'make docker-build   Build the server image without local Go' \
	  'make docker-run     Build and run the image with ENV_FILE (default port 8080)' \
	  'Overrides: ENV_FILE=/path/to/.env PORT=8080 IMAGE=cloudroom-backend'

check-go:
	@command -v "$(GO)" >/dev/null 2>&1 || { \
	  printf '%s\n' 'Go is not installed. Use a Go 1.24+ build environment or make docker-build with Docker installed.' >&2; \
	  exit 1; \
	}

check-docker:
	@command -v "$(DOCKER)" >/dev/null 2>&1 || { \
	  printf '%s\n' 'Docker is not installed. Configure your host to build the repository Dockerfile, or install Go 1.24+.' >&2; \
	  exit 1; \
	}

install: deps

deps: check-go
	$(GO) mod download

test: deps
	$(GO) test -race ./...

build: deps
	@mkdir -p "$(dir $(BINARY))"
	$(GO) build -trimpath -o "$(BINARY)" ./cmd/server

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
