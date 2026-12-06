# syntax=docker/dockerfile:1.7

# Global build arguments
## Base images are pinned by digest for reproducible and multi-architecture builds.
ARG GO_IMAGE=docker.io/library/golang:1.27-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280

## PG_IMAGE must match PG_MAJOR. The Makefile selects both together.
ARG PG_IMAGE=docker.io/library/postgres:18-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35

ARG RUNTIME_IMAGE=gcr.io/distroless/cc-debian12:nonroot@sha256:9dac0a79194e45a7da0158a9c6da57b217585af0786db3845d1f0ec1a0dd182f

# Build stage 🏗️
FROM ${GO_IMAGE} AS builder

## Version injected into the binary by the release workflow.
ARG VERSION=dev

## Set the working directory.
WORKDIR /src

## Install CA certificates for outbound TLS.
RUN apk add --no-cache ca-certificates

## Copy Go module files.
COPY go.mod go.sum ./

## Download Go dependencies.
RUN go mod download

## Copy the source code.
COPY . .

## Build the static CLI binary.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/postgres-backups \
    ./cmd/cli

# PostgreSQL client stage 🐘
FROM ${PG_IMAGE} AS postgres-clients

## Select the PostgreSQL major version.
ARG PG_MAJOR=18

## Collect the client binaries and every shared library they need.
### The distroless runtime provides glibc, so glibc and the dynamic loader are
### deliberately excluded from the copied dependency set.
RUN set -eux; \
    mkdir -p /out/bin /out/root; \
    for binary in pg_dump pg_dumpall pg_restore psql; do \
        source="/usr/lib/postgresql/${PG_MAJOR}/bin/${binary}"; \
        test -x "${source}"; \
        cp "${source}" "/out/bin/${binary}"; \
        ldd "${source}" \
            | awk '/=> \// {print $3} /^\// {print $1}' \
            | while read -r library; do \
                case "${library}" in \
                    */libc.so.6|*/libm.so.6|*/libpthread.so.0|*/libdl.so.2|*/librt.so.1|*/ld-linux*) \
                        continue \
                        ;; \
                esac; \
                mkdir -p "/out/root$(dirname "${library}")"; \
                cp -L "${library}" "/out/root${library}"; \
            done; \
    done

# Final stage 🚀
FROM ${RUNTIME_IMAGE}

## Select the PostgreSQL major version.
ARG PG_MAJOR=18

## Set the application working directory.
WORKDIR /app

## Copy shared libraries required by the PostgreSQL clients.
COPY --from=postgres-clients /out/root/ /

## Copy the PostgreSQL client binaries.
COPY --from=postgres-clients /out/bin/ /usr/lib/postgresql/${PG_MAJOR}/bin/

## Copy the CLI binary.
COPY --from=builder /out/postgres-backups /usr/local/bin/postgres-backups

## Put the PostgreSQL clients and the CLI on PATH.
ENV PATH=/usr/lib/postgresql/${PG_MAJOR}/bin:/usr/local/bin:/usr/bin:/bin

## Run as an unprivileged user.
USER nonroot:nonroot

## Set the entrypoint to the CLI.
ENTRYPOINT ["postgres-backups"]
