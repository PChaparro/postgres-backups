BINARY := bin/postgres-backups

IMAGE ?= postgres-backups:$(VERSION)
PG_MAJOR ?= 18
E2E_PG_MAJOR ?= 18
E2E_PG_BIN ?= /usr/lib/postgresql/$(E2E_PG_MAJOR)/bin
PG_IMAGE_16 := docker.io/library/postgres:16-trixie@sha256:ce81150802644ddfac1db4da9e63be6f2a3818aa6ee98a7a28838aeea65dc37a
PG_IMAGE_17 := docker.io/library/postgres:17-trixie@sha256:97fb53376be3e4fb1a8a61421daa69dcc3bf2fa39bda3259f5245f9a455af1a9
PG_IMAGE_18 := docker.io/library/postgres:18-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328
PG_IMAGE = $(PG_IMAGE_$(PG_MAJOR))

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test-unit test-all test-e2e test-e2e-postgres-16 test-e2e-postgres-17 test-e2e-postgres-18 coverage-unit coverage-all clean-coverage vet fmt fmt-check lint image clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/cli

image:
	@test -n "$(PG_IMAGE)" || (echo "PG_MAJOR must be 16, 17 or 18"; exit 1)
	docker build \
		--build-arg PG_MAJOR=$(PG_MAJOR) \
		--build-arg PG_IMAGE=$(PG_IMAGE) \
		--build-arg VERSION=$(VERSION) \
		-t $(IMAGE) .

test-unit:
	go test -count=1 ./...

test-all: clean-coverage
	$(MAKE) test-unit
	$(MAKE) test-e2e

test-e2e:
	PATH=$(E2E_PG_BIN):$$PATH E2E_PG_MAJOR=$(E2E_PG_MAJOR) \
		go test -tags=e2e -count=1 ./tests/e2e/...

test-e2e-postgres-16: E2E_PG_MAJOR = 16
test-e2e-postgres-16: E2E_PG_BIN = /usr/lib/postgresql/16/bin
test-e2e-postgres-16: test-e2e

test-e2e-postgres-17: E2E_PG_MAJOR = 17
test-e2e-postgres-17: E2E_PG_BIN = /usr/lib/postgresql/17/bin
test-e2e-postgres-17: test-e2e

test-e2e-postgres-18: E2E_PG_MAJOR = 18
test-e2e-postgres-18: E2E_PG_BIN = /usr/lib/postgresql/18/bin
test-e2e-postgres-18: test-e2e

coverage-unit:
	go test -count=1 -covermode=set -coverpkg=./... -coverprofile=coverage-unit.out ./...

coverage-all: clean-coverage
	$(MAKE) coverage-unit
	$(MAKE) test-e2e

clean-coverage:
	rm -f coverage.out coverage-unit.out coverage-e2e.out

vet:
	go vet ./...

fmt:
	gofmt -w $$(find cmd internal tests -name '*.go' -type f)

fmt-check:
	@test -z "$$(gofmt -l $$(find cmd internal tests -name '*.go' -type f))" || \
		(echo "gofmt required for:"; gofmt -l $$(find cmd internal tests -name '*.go' -type f); exit 1)

lint:
	golangci-lint run ./...

clean:
	rm -rf bin
