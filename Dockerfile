# syntax=docker/dockerfile:1.7

# Global build arguments
## Base images are pinned by digest for reproducible and multi-architecture builds.
ARG GO_IMAGE=docker.io/library/golang:1.27-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280

## PG_IMAGE must match PG_MAJOR. The Makefile selects both together.
ARG PG_IMAGE=docker.io/library/postgres:18-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328

ARG RUNTIME_IMAGE=gcr.io/distroless/cc-debian13:nonroot@sha256:46bae1955087b0be4992274c775bbc94896c664fad4a45c0ab0cbbb6d4cf47ea

# Build stage 🏗️
## Build on the runner platform and cross-compile for the target architecture.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder

## Version injected into the binary by the release workflow.
ARG VERSION=dev

## Target architecture supplied by BuildKit for multi-architecture builds.
ARG TARGETARCH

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
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/postgres-backups \
    ./cmd/cli

# PostgreSQL client stage 🐘
FROM ${PG_IMAGE} AS postgres-clients

## Select the PostgreSQL major version.
ARG PG_MAJOR=18

## Collect the client binaries and the shared libraries the runtime does not provide.
### For each client: copy the executable, ask ldd for its resolved libraries, and
### stage only the libraries that are not already supplied by distroless.
### Skipping glibc and the loader keeps the runtime ABI and package metadata aligned.
### Skipping OpenSSL, zlib, and zstd keeps the runtime-provided versions and their
### package metadata aligned with the libraries actually loaded. Use cp -L because
### ldd may report symlinked library paths. Debian uses usrmerge, so /lib is a
### symlink to /usr/lib: rewrite /lib paths to /usr/lib so Docker merges into the
### real directory instead of the symlink.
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
                    */libc.so.6|*/libm.so.6|*/libpthread.so.0|*/libdl.so.2|*/librt.so.1|*/ld-linux*|*/libssl.so.3|*/libcrypto.so.3|*/libz.so.1|*/libzstd.so.1) \
                        continue \
                        ;; \
                esac; \
                destination="${library}"; \
                case "${destination}" in \
                    /lib/*) destination="/usr${destination}" ;; \
                esac; \
                mkdir -p "/out/root$(dirname "${destination}")"; \
                cp -L "${library}" "/out/root${destination}"; \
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
