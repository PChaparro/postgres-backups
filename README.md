# Postgres Backups

<div align="center">
  <img src="docs/assets/logo.png" alt="Postgres Backups logo" width="200px" height="200px" />
</div>

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![codecov](https://codecov.io/gh/PChaparro/postgres-backups/graph/badge.svg?token=H8HXZSNU6J)](https://codecov.io/gh/PChaparro/postgres-backups)

Most PostgreSQL backup tools stop at running `pg_dump` and uploading the resulting file to object storage. `postgres-backups` was built to close that gap: encryption is a required step before any backup leaves the database host. Encryption at rest does not protect a backup when someone with storage credentials can download it; with client-side encryption, the stored objects remain unreadable without a separate private identity.

- 🔐 **Encryption:** client-side encryption is mandatory before upload; `ml-kem-768-x25519` is the default post-quantum algorithm, `x25519` is the classical algorithm, and the algorithm set is extensible.
- 🐘 **PostgreSQL:** supports PostgreSQL 16, 17, and 18 client tools (default 18); use a client major greater than or equal to the server major.
- 🪣 **Storage:** S3-compatible object storage is supported today, and the storage layer is extensible to other backends.
- 🛟 **Recovery:** explicit `verify`, `decrypt`, and `restore` commands.
- 🔁 **Redundancy:** one primary plus zero or more replicas, with `replicate` and `reconcile` to repair missing objects; this topology supports the 3-2-1 backup rule (three copies, two storage types, one offsite).
- 🧹 **Retention:** automatic deletion of old, complete runs.

## Documentation

| Document | Contents |
| --- | --- |
| [`docs/commands/README.md`](docs/commands/README.md) | Index of command documentation. |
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

## Quick start

Build the binary:

```bash
make build
```

Set the required configuration. `STORAGE_TARGETS` is a compact JSON string, so we recommend writing the object to a temporary example file such as `/tmp/postgres-backups-storage-targets.json`:

```json
{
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
}
```

Then use `jq` to produce the compact value when exporting the environment variables:

```bash
export DATABASE_URL='postgres://<user>:<password>@<host>:5432/<database>?sslmode=require'
export STORAGE_TARGETS="$(jq -c . /tmp/postgres-backups-storage-targets.json)"
export ENCRYPTION='ml-kem-768-x25519'
export ML_KEM_768_X25519_RECIPIENTS='<ml-kem-768-x25519-public-recipient>'
```

Run a backup:

```bash
./bin/postgres-backups backup
```

On success, the command logs a `run_id` and the plaintext `manifest_sha256`. Store that digest outside the bucket; recovery requires it by default. See [`docs/commands/backup.md`](docs/commands/backup.md) for details.

## Coverage

Coverage combines the unit suite and the real end-to-end suite.

![Coverage sunburst](https://codecov.io/gh/PChaparro/postgres-backups/graphs/sunburst.svg?token=H8HXZSNU6J)

## Warnings

- **Loss of every private identity means the backups cannot be decrypted**. Keep a recovery identity in a separate store and test it periodically.
- **We recommend validating the `manifest_sha256` emitted by `backup` before recovering a backup**: it is the provenance anchor, and without it a storage writer who knows the recipients could substitute a run.

## License

MIT. See [`LICENSE`](LICENSE).
