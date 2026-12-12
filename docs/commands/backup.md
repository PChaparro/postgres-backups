# `backup`

Create a new encrypted PostgreSQL logical backup, commit it to the primary target, and replicate it to every configured replica.

## Synopsis

```text
postgres-backups backup [flags]
```

## Arguments

`backup` takes no values directly after the command name; every input is passed with a flag or environment variable, and it has no `--run-id` flag; the run ID is generated from the current UTC time plus four random bytes. The command-specific flags are `--encryption`, `--compression`, and `--include-globals`, and they override their environment equivalents for that invocation. The command also accepts `--run-timeout` and the retention flags described in [Shared configuration](README.md#shared-configuration). The persistent `--allow-insecure-transport` flag is shared by every command:

```bash
postgres-backups backup --encryption x25519 --compression zstd --include-globals --retention-dry-run
```

## Environment and flags

The command reads the shared settings below. Their descriptions and requirements are in [Shared configuration](README.md#shared-configuration).

| Variable | CLI flag |
| --- | --- |
| `ENVIRONMENT` | — |
| `STORAGE_TARGETS` | — |
| `ALLOW_INSECURE_TRANSPORT` | `--allow-insecure-transport` |
| `ENCRYPTION` | `--encryption` |
| `RETENTION_ENABLED` | `--retention-enabled` |
| `RETENTION_DAYS` | `--retention-days` |
| `RETENTION_MIN_COUNT` | `--retention-min-count` |
| `RETENTION_DRY_RUN` | `--retention-dry-run` |
| `RUN_TIMEOUT` | `--run-timeout` |
| `LOG_LEVEL` | — |
| `LOG_FORMAT` | — |

Command-specific settings:

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `DATABASE_URL` | PostgreSQL connection URL for the source database. Must use a secure `sslmode` unless insecure transport is opted in. | Required. | — |
| `ML_KEM_768_X25519_RECIPIENTS` | Public recipients for the `ml-kem-768-x25519` algorithm. | Required when `ENCRYPTION=ml-kem-768-x25519`. | — |
| `X25519_RECIPIENTS` | Public recipients for the `x25519` algorithm. | Required when `ENCRYPTION=x25519`. | — |
| `COMPRESSION` | Compression passed to `pg_dump`: `gzip`, `zstd`, or `none`. | Optional; default `gzip`. | `--compression` |
| `INCLUDE_GLOBALS` | Dump cluster-wide roles and privileges as `globals.sql.enc`. | Optional; default `false`. | `--include-globals` |

`backup` does **not** use a private identity.

## Behavior

1. Validate configuration before any database or storage I/O.
2. Generate a run ID such as `20261205T030000Z-a1b2c3d4`.
3. Stream `pg_dump --format=custom --no-password` through age encryption into a multipart upload to the primary storage target. Plaintext is not written to disk.
4. Optionally stream `pg_dumpall --globals-only` as `globals.sql.enc`.
5. Upload `manifest.json.enc` last. Its presence commits the primary run.
6. Replicate the committed run to every replica, copying data objects before the manifest.
7. If retention is enabled, delete eligible complete runs.

On a failure before the manifest is committed, the command deletes the keys it may have created. If one or more replicas remain incomplete after the primary is committed, the primary stays valid and the command exits `3`.

`backup` passes the PostgreSQL password to `pg_dump` through a temporary `pgpass` file with mode `0600`. `pg_dump`/`pg_dumpall` receive only a small allowlist of environment variables (`PATH`, `HOME`, `TMPDIR`, locale, certificate paths, and explicit libpq SSL settings); unrelated credentials are not inherited.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | The run is committed and every configured replica is complete (or there are no replicas). |
| `1` | Invalid configuration or usage. |
| `2` | The primary run failed: dump, encryption, storage, or manifest error. |
| `3` | The primary is committed, but at least one replica is incomplete. |

## Security notes

- The backup host must not have a private identity. A compromised backup host can still read the source database.
- Use a dedicated database role with only the privileges required to read the databases. `INCLUDE_GLOBALS=true` additionally needs a role that can read cluster-wide roles and privileges; a plain read-only table role is not enough.
- Recipients are public. Anyone who knows them can produce ciphertext. Store the `manifest_sha256` logged by `backup` outside the bucket; recovery requires it by default.
- Globals contain roles, privileges, and password hashes. Treat `globals.sql.enc` as sensitive.

## Example

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export DATABASE_URL='postgres://<backup-user>:<password>@<host>:5432/<database>?sslmode=require'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'
export ML_KEM_768_X25519_RECIPIENTS='<ml-kem-768-x25519-public-recipient>'

./bin/postgres-backups backup
```

`ENCRYPTION` defaults to `ml-kem-768-x25519`. Compression, globals, retention, timeout, and logging also use their defaults; see the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

For the classical algorithm, set `ENCRYPTION='x25519'` and replace the recipient variable with `X25519_RECIPIENTS='<x25519-public-recipient>'`.

On success, record the logged `run_id` and `manifest_sha256`. The object layout is:

```text
<prefix>/<run-id>/database.dump.enc
<prefix>/<run-id>/manifest.json.enc
```

Add `globals.sql.enc` between them when globals are included.

## Related documentation

- [`verify.md`](verify.md), [`replicate.md`](replicate.md), [`reconcile.md`](reconcile.md)
