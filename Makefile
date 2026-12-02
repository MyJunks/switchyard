SHELL := /bin/bash

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
SERVICE_SHELL_FILES := $(wildcard services/*/*.sh)

.PHONY: help build lint test verify

help:
	@printf '%s\n' \
		'make build   Build the hq backend binary' \
		'make lint    Check service scripts' \
		'make test    Run Go and release bundle tests' \
		'make verify  Run local checks without installing a release'

build:
	@mkdir -p bin
	@cd core && go build \
		-ldflags '-X github.com/Gerc0g/dotfiles/core/internal/cli.Version=$(VERSION)' \
		-o ../bin/hq ./cmd/hq

lint:
	@set -e; for file in $(SERVICE_SHELL_FILES); do bash -n "$$file"; done
	@python3 -c 'import ast, pathlib; files = [*pathlib.Path("scripts").glob("*.py"), *pathlib.Path("services").glob("*/*.py")]; [ast.parse(path.read_text(), filename=str(path)) for path in files]; print(f"python syntax: ok ({len(files)} files)")'

test:
	@cd core && go test ./...
	@python3 services/hq-server/build_bundle_test.py

verify: lint test
	@git diff --check
