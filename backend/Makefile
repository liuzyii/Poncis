.PHONY: build test test-api check run
API_RUN ?= ^TestAPI
VERSION := $(shell cat ../VERSION)
REVISION := $(shell git rev-parse HEAD)$(shell git diff --quiet HEAD || printf '%s' '-dirty')
LDFLAGS := -X main.version=$(VERSION) -X main.revision=$(REVISION)
build:
	mkdir -p bin
	CGO_ENABLED=0 go build -tags=nomsgpack -trimpath -ldflags '$(LDFLAGS)' -o bin/poncis ./cmd
test:
	go test ./cmd/... ./internal/...
test-api:
	go test -tags=api ./test/api -run '$(API_RUN)' -count=1 -timeout=15m
check:
	test -z "$$(gofmt -l .)"
	go vet ./...
	go vet -tags=api ./test/...
run:
	go run -ldflags '$(LDFLAGS)' ./cmd
