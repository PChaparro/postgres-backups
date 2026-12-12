# Postgres Backups

<div align="center">
  <img src="docs/assets/logo.png" alt="Postgres Backups logo" width="200px" height="200px" />
</div>

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![codecov](https://codecov.io/gh/PChaparro/postgres-backups/graph/badge.svg?token=H8HXZSNU6J)](https://codecov.io/gh/PChaparro/postgres-backups)
[![Deploy on Railway](https://railway.com/button.svg)](https://railway.com/deploy/encrypted-postgresql-backups)

Most PostgreSQL backup tools stop at running `pg_dump` and uploading the resulting file to object storage. `postgres-backups` was built to close that gap: encryption is a required step before any backup leaves the database host. Encryption at rest does not protect a backup when someone with storage credentials can download it; with client-side encryption, the stored objects remain unreadable without a separate private identity.

- 🔐 **Encryption:** client-side encryption is mandatory before upload; `ml-kem-768-x25519` is the default post-quantum algorithm, `x25519` is the classical algorithm, and the algorithm set is extensible.
- 🐘 **PostgreSQL:** supports PostgreSQL 16, 17, and 18 client tools (default 18); use a client major greater than or equal to the server major.
- 🪣 **Storage:** S3-compatible object storage, Google Cloud Storage, Azure Blob Storage, and SFTP are supported today, and the storage layer is extensible to other backends.
- 🛟 **Recovery:** explicit `verify`, `decrypt`, and `restore` commands.
- 🔁 **Redundancy:** one primary plus zero or more replicas, with `replicate` and `reconcile` to repair missing objects; this topology supports the 3-2-1 backup rule (three copies, two storage types, one offsite).
- 🧹 **Retention:** automatic deletion of old, complete runs.

## Documentation

| Document | Contents |
| --- | --- |
| [`docs/commands/README.md`](docs/commands/README.md) | Index of command documentation. |
| [`docs/storage-targets.md`](docs/storage-targets.md) | `STORAGE_TARGETS` schema, provider fields, credentials, and validation. |
| [`docs/operations.md`](docs/operations.md) | Operational runbook: scheduling, monitoring, retention, repair, recovery, and key management. |
| [`docs/development.md`](docs/development.md) | Local development setup, Make targets, tests, formatting, and tooling. |
| [`docs/providers/README.md`](docs/providers/README.md) | Storage provider compatibility and validation status. |
| [`docs/guides/README.md`](docs/guides/README.md) | Guides for adding encryption and storage providers. |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | Contribution workflow, architecture rules, commit conventions. |

### Commands

| Command | Description |
| --- | --- |
| [`backup`](docs/commands/backup.md) | Dump, encrypt, upload to the primary, and replicate. |
| [`verify`](docs/commands/verify.md) | Authenticate a committed run and validate its objects and dump TOC. |
| [`decrypt`](docs/commands/decrypt.md) | Decrypt one object to a file or stdout. |
| [`restore`](docs/commands/restore.md) | Restore a committed run into an explicit target. |
| [`replicate`](docs/commands/replicate.md) | Repair one committed run in replica targets. |
| [`reconcile`](docs/commands/reconcile.md) | Find and repair recent incomplete replica runs. |

## Warnings

- **Loss of every private identity means the backups cannot be decrypted**. Keep a recovery identity in a separate store and test it periodically.
- **We recommend validating the `manifest_sha256` emitted by `backup` before recovering a backup**: it is the provenance anchor, and without it a storage writer who knows the recipients could substitute a run.
- **The `export` examples are illustrative**. Literal secrets in `export DATABASE_URL=...` or similar lines are saved in shell history and remain in the process environment, where they are inherited by child processes and can be read by other processes running as the same user. In production, inject variables from your scheduler or secret manager, or load them from a private `0600` file.
- **The container `-e` examples are illustrative**. Values passed with `-e` are visible in process listings and container metadata, for example through `docker inspect`. `--env-file` avoids the host command line and shell history, but the values still enter the container environment and remain visible through `docker inspect`. Use mounted secrets or your orchestrator's secret manager when that exposure is not acceptable.

## Quick start

### 1. Build the CLI

```bash
make build
```

### 2. Generate an identity and recipient

The backup host only needs the **public recipient**. Keep the private identity offline, for example on an encrypted disk or in a secret manager.

```bash
mkdir -p "$HOME/.config/postgres-backups"
umask 077

# Default post-quantum hybrid identity (ml-kem-768-x25519).
age-keygen -o "$HOME/.config/postgres-backups/ml-kem-768-x25519-identity.txt"
chmod 600 "$HOME/.config/postgres-backups/ml-kem-768-x25519-identity.txt"
age-keygen -y "$HOME/.config/postgres-backups/ml-kem-768-x25519-identity.txt"

# Optional classical x25519 identity.
age-keygen -pq=false -o "$HOME/.config/postgres-backups/x25519-identity.txt"
chmod 600 "$HOME/.config/postgres-backups/x25519-identity.txt"
age-keygen -y "$HOME/.config/postgres-backups/x25519-identity.txt"
```

`age-keygen -y` prints the public recipient for the identity. Copy that value into the recipient variable for the algorithm you use. The private identity file is only needed later by `verify`, `decrypt`, and `restore`.

### 3. Configure the environment

The exports below are a representative quick start. Replace the placeholders with your values:

```bash
export ENVIRONMENT='production'
export DATABASE_URL='postgres://<backup-user>:<password>@<host>:5432/<database>?sslmode=require'
export STORAGE_TARGETS='{
  "version": 1,
  "targets": [
    {
      "name": "primary",
      "role": "primary",
      "provider": "s3",
      "bucket": "<bucket>",
      "region": "<region>",
      "endpoint": "",
      "prefix": "<prefix>",
      "force_path_style": false,
      "access_key_id": "<access-key-id>",
      "secret_access_key": "<secret-access-key>"
    }
  ]
}'
export ML_KEM_768_X25519_RECIPIENTS='<ml-kem-768-x25519-public-recipient>'
```

`STORAGE_TARGETS` is a compact JSON string; the example is formatted for readability. For the full schema, common and provider-specific fields, validation rules, and mixed-provider examples, see [storage targets](docs/storage-targets.md). 

`DATABASE_URL` must use a secure TLS mode (`sslmode=require`, `verify-ca`, or `verify-full`). `sslmode=disable`, `allow`, `prefer`, or a missing `sslmode` are rejected by default; the `ALLOW_INSECURE_TRANSPORT=true` / `--allow-insecure-transport` opt-in permits them and emits a warning.

For the classical algorithm, set `ENCRYPTION='x25519'` and replace the recipient variable with `X25519_RECIPIENTS='<x25519-public-recipient>'`.

These are the settings you normally change for a first production backup. `ENVIRONMENT=production` makes the CLI read only the process environment instead of a local environment file. The remaining settings keep their defaults: `ENCRYPTION=ml-kem-768-x25519`, gzip compression, no globals, retention enabled for 30 days with the 7 newest runs kept, a 6-hour timeout, and JSON info logs. See the [shared configuration](docs/commands/README.md#shared-configuration) for every environment variable and the relevant command page, such as [`backup`](docs/commands/backup.md#environment-and-flags), for its flags.

### 4. Run the first backup

```bash
./bin/postgres-backups backup
```

On success, the command logs a `run_id` and the plaintext `manifest_sha256`. Store that digest outside the bucket; recovery requires it by default.

### 5. Verify the backup

Run this from a trusted machine that has the private identity, not from the backup host:

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='<paste-the-same-json-from-step-3>'
export ML_KEM_768_X25519_IDENTITY_FILE='$HOME/.config/postgres-backups/ml-kem-768-x25519-identity.txt'
export TRUSTED_MANIFEST_SHA256='<manifest-sha256-from-backup>'

./bin/postgres-backups verify --run-id "<run-id-from-backup>"
```

`verify` uses the same defaults as `backup`. The [shared configuration](docs/commands/README.md#shared-configuration) lists the optional overrides.

## Docker

The image contains the CLI and the PostgreSQL client tools. Build it with the client major that matches or exceeds your source server; the `Makefile` selects the matching pinned PostgreSQL base image.

### Build the image

```bash
make image PG_MAJOR=18 IMAGE=postgres-backups:pg18
```

Use `PG_MAJOR=16`, `17`, or `18`. The client major must be greater than or equal to the source server major. A dump can only be restored into the same or a newer PostgreSQL major; a PostgreSQL 18 dump cannot be restored into PostgreSQL 16.

### Run a backup

Backups do not need the private identity. The commands below assume the quick-start variables are loaded in this shell.

```bash
docker run --rm --network host \
  -e ENVIRONMENT="$ENVIRONMENT" \
  -e DATABASE_URL="$DATABASE_URL" \
  -e STORAGE_TARGETS="$STORAGE_TARGETS" \
  -e ML_KEM_768_X25519_RECIPIENTS="$ML_KEM_768_X25519_RECIPIENTS" \
  postgres-backups:pg18 backup
```

Use `--network host` on Linux when the database runs on the host. With Docker Desktop, use `host.docker.internal` in `DATABASE_URL` instead.

### Run verify or restore with an identity

The image runs as the distroless `nonroot` user by default. An identity file with mode `0600` owned by your host user is not readable by that user. Mount the **directory** that contains the identity as read-only, and run the container with a user that can read it.

For rootful Docker:

```bash
mkdir -p "$HOME/.config/postgres-backups"
install -m 600 /path/to/ml-kem-768-x25519-identity.txt "$HOME/.config/postgres-backups/ml-kem-768-x25519-identity.txt"

docker run --rm --network host \
  --user "$(id -u):$(id -g)" \
  -e ENVIRONMENT="$ENVIRONMENT" \
  -e STORAGE_TARGETS="$STORAGE_TARGETS" \
  -e ML_KEM_768_X25519_IDENTITY_FILE="$ML_KEM_768_X25519_IDENTITY_FILE" \
  -e TRUSTED_MANIFEST_SHA256="$TRUSTED_MANIFEST_SHA256" \
  -v "$HOME/.config/postgres-backups:/identity:ro" \
  postgres-backups:pg18 verify --run-id "<run-id-from-backup>"
```

For rootless Podman, use the host user namespace instead of `--user`.  Add the `Z` volume option so SELinux applies a private label to the directory contents:

```bash
podman run --rm --network host \
  --userns=keep-id \
  -e ENVIRONMENT="$ENVIRONMENT" \
  -e STORAGE_TARGETS="$STORAGE_TARGETS" \
  -e ML_KEM_768_X25519_IDENTITY_FILE="$ML_KEM_768_X25519_IDENTITY_FILE" \
  -e TRUSTED_MANIFEST_SHA256="$TRUSTED_MANIFEST_SHA256" \
  -v "$HOME/.config/postgres-backups:/identity:ro,Z" \
  postgres-backups:pg18 verify --run-id "<run-id-from-backup>"
```

The `Z` option relabels the identity directory for the container's private SELinux label, so you do not need to disable SELinux labeling for the whole container.

Do not change the identity file to mode `0644`; the CLI requires a regular file with mode `0600`. Mount the directory rather than a single file so the container can traverse the mount.

For restore, add `-e RESTORE_DATABASE_URL="$RESTORE_DATABASE_URL"` and replace `verify --run-id ...` with `restore --run-id ... --yes`. The restore target must be empty, must already exist, and must use the same or a newer PostgreSQL major than the dump.

## Coverage

Coverage combines the unit suite and the real end-to-end suite.

![Coverage sunburst](https://codecov.io/gh/PChaparro/postgres-backups/graphs/sunburst.svg?token=H8HXZSNU6J)

## License

MIT. See [`LICENSE`](LICENSE).
