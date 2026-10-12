.PHONY: build test check run
build:
	mkdir -p bin
	CGO_ENABLED=0 go build -tags=nomsgpack -trimpath -o bin/poncis ./cmd
test:
	go test ./...
check:
	test -z "$$(gofmt -l .)"
	go vet ./...
run:
	go run ./cmd
