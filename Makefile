BINARY := bin/postgres-backups
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test vet fmt fmt-check lint clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/cli

test:
	go test -count=1 ./...

vet:
	go vet ./...

fmt:
	gofmt -w $$(find cmd internal -name '*.go' -type f)

fmt-check:
	@test -z "$$(gofmt -l $$(find cmd internal -name '*.go' -type f))" || \
		(echo "gofmt required for:"; gofmt -l $$(find cmd internal -name '*.go' -type f); exit 1)

lint:
	golangci-lint run ./...

clean:
	rm -rf bin
