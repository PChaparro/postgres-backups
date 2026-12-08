# Development

This guide covers local builds, tests, formatting, linting, and container builds. For user-facing usage, see the [README](../README.md) and the [command reference](commands/README.md).

## Requirements

| Tool | Purpose |
| --- | --- |
| Go 1.27.4 or newer | Build and test. The version is pinned in `go.mod`. |
| Git | Version metadata and normal development. |
| Docker | Build the container image with `make image` and run the E2E testcontainers. |
| golangci-lint | Run `make lint`; CI uses the same linter. |
| `jq` | Optional; used by the `STORAGE_TARGETS` example in the README. |
| `age` | Required by the E2E suite; optional for generating identities or decrypting objects manually. |
| PostgreSQL client tools | Required by the E2E suite and local runs; the container image includes them. |

Run the commands below from the repository root.

## Make targets

| Target | What it does |
| --- | --- |
| `make build` | Builds `bin/postgres-backups` with `-trimpath` and version metadata. |
| `make image` | Builds the container image. `PG_MAJOR` selects PostgreSQL 16, 17, or 18 (default 18); `IMAGE` and `VERSION` override the tag and version. |
| `make test-unit` | Runs `go test -count=1 ./...`. |
| `make test-e2e` | Runs the real E2E suite for the selected PostgreSQL major. |
| `make test-all` | Runs the unit and E2E suites sequentially. |
| `make coverage-unit` | Runs the unit suite and writes `coverage-unit.out`. |
| `make coverage-all` | Runs the unit suite and one E2E run, then writes the merged `coverage.out`. |
| `make test-e2e-postgres-16` / `17` / `18` | Runs E2E for a specific PostgreSQL major. |
| `make vet` | Runs `go vet ./...`. |
| `make fmt` | Rewrites Go files under `cmd/` and `internal/` with `gofmt`. |
| `make fmt-check` | Fails if any Go file needs formatting. |
| `make lint` | Runs `golangci-lint run ./...`. |
| `make clean` | Removes `bin/`. |

## Build

`make build` writes the binary to `bin/postgres-backups`. Override the embedded version with `VERSION`:

```bash
VERSION=v1.2.3 make build
```

The Makefile derives `VERSION` from `git describe` when you do not set it, so a checkout without tags reports `dev`.

For a direct build without the Makefile's metadata:

```bash
go build -o bin/postgres-backups ./cmd/cli
```

## Container image

`make image` builds an image tagged `postgres-backups:$(VERSION)` by default. Select a PostgreSQL client major with `PG_MAJOR`:

```bash
make image
PG_MAJOR=16 make image
PG_MAJOR=17 make image
```

Override the tag with `IMAGE`:

```bash
IMAGE=registry.example.com/postgres-backups:dev make image
```

The image runs as `nonroot`, includes `pg_dump`, `pg_dumpall`, `pg_restore`, and `psql` for the selected major, and uses `postgres-backups` as its entrypoint:

```bash
docker run --rm postgres-backups:dev --help
```

Pass configuration through environment variables as you would for a local binary.

## Tests

`make test-unit` runs the unit suite. Unit tests do not require a database or object store. Use a focused command while iterating:

```bash
go test ./internal/modules/shared/infrastructure/config/... -count=1
```

`make test-e2e` runs the real E2E suite. It requires Docker for testcontainers, matching PostgreSQL client tools, and the `age` CLI. Select the client major with `E2E_PG_MAJOR` or use `make test-e2e-postgres-16`, `make test-e2e-postgres-17`, or `make test-e2e-postgres-18`.

`make test-all` runs the unit and E2E suites sequentially. Use `make coverage-unit` for a unit-only profile and `make coverage-all` for a combined unit and E2E profile in `coverage.out`. Both `test-all` and `coverage-all` remove previous coverage files before running.

Testing rules are in [CONTRIBUTING](../CONTRIBUTING.md#tests). If you add a test that needs an external service, document the prerequisite in the test file and keep it isolated.

Before opening a pull request, run `make test-unit`, `make fmt-check`, `make vet`, and `make lint`. Run E2E when the change crosses a database, storage, encryption, or CLI boundary.

## Formatting, vet, and lint

Run `make fmt` after editing Go files. `make fmt-check` verifies formatting without writing. `make vet` and `make lint` catch correctness and style issues that the compiler does not.

CI runs `make fmt-check`, `go vet ./...`, `golangci-lint`, `make coverage-unit`, and `make build` for every pull request and push to `main` or `development`. It runs `make test-e2e` once per selected PostgreSQL major; PostgreSQL 18 is the default, and PostgreSQL 16, 17, and 18 are available through the manual workflow. Coverage is uploaded to Codecov on pushes to `main` and `development`.

`make lint` requires `golangci-lint` on your `PATH`; the Makefile does not install it.

CI also runs `govulncheck`. Install it separately and run it when you change dependencies:

```bash
govulncheck ./...
```

## Documentation

Command pages are in `docs/commands/`; operational guidance is in `docs/operations.md`; contribution workflow is in [`CONTRIBUTING.md`](../CONTRIBUTING.md). Extension guides are in [`docs/guides/`](guides/README.md), and storage provider status is in [`docs/providers/README.md`](providers/README.md).

## Security

Security rules for contributions are in [CONTRIBUTING](../CONTRIBUTING.md#security-rules). For local development, use disposable services or fakes and never connect to development or production databases. Do not use real identities, dumps, or storage data in tests or examples.

## Troubleshooting

| Problem | Check |
| --- | --- |
| `make build` fails | Go version; run `go mod download`; confirm `go.mod` matches your toolchain. |
| `make image` fails | Docker daemon; `PG_MAJOR` is 16, 17, or 18; network access to digest-pinned base images. |
| `make lint` fails | `golangci-lint` installed and compatible. |
| `make test-unit` fails | Re-run the failing package with `-v`; confirm Go version and test prerequisites. |
| `make test-e2e` fails | Confirm Docker, the PostgreSQL client major, and the `age` CLI are available. |
| Version reports `dev` | No reachable Git tag; set `VERSION` or create a tag. |

## Related documentation

- [`CONTRIBUTING.md`](../CONTRIBUTING.md) for the contribution workflow.
- [`docs/commands/README.md`](commands/README.md) for the command reference.
- [`docs/operations.md`](operations.md) for production operations.
