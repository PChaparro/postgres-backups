BINARY := bin/postgres-backups

IMAGE ?= postgres-backups:$(VERSION)
PG_MAJOR ?= 18
E2E_PG_MAJOR ?= 18
E2E_PG_BIN ?= /usr/lib/postgresql/$(E2E_PG_MAJOR)/bin
PG_IMAGE_16 := docker.io/library/postgres:16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37
PG_IMAGE_17 := docker.io/library/postgres:17-bookworm@sha256:1eff563f6c868b9b433566e9f3cf6e5c79fbd3b95bf70ec7277d376cdbfc50d7
PG_IMAGE_18 := docker.io/library/postgres:18-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35
PG_IMAGE = $(PG_IMAGE_$(PG_MAJOR))

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test test-e2e test-e2e-postgres-16 test-e2e-postgres-17 test-e2e-postgres-18 coverage vet fmt fmt-check lint image clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/cli

image:
	@test -n "$(PG_IMAGE)" || (echo "PG_MAJOR must be 16, 17 or 18"; exit 1)
	docker build \
		--build-arg PG_MAJOR=$(PG_MAJOR) \
		--build-arg PG_IMAGE=$(PG_IMAGE) \
		--build-arg VERSION=$(VERSION) \
		-t $(IMAGE) .

test:
	go test -count=1 ./...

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

coverage:
	go test -count=1 -covermode=set -coverpkg=./... -coverprofile=coverage-unit.out ./...
	PATH=$(E2E_PG_BIN):$$PATH E2E_PG_MAJOR=$(E2E_PG_MAJOR) \
		go test -tags=e2e -count=1 ./tests/e2e/...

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
