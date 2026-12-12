# `restore`

Restore a committed run into an explicit target database.

## Synopsis

```text
postgres-backups restore [flags]
```

## Arguments

`restore` takes no values directly after the command name; every input is passed with a flag, and `--run-id` and `--yes` are required. `--jobs` sets restore parallelism (default `1`, range `1`–`64`). The shared `--encryption`, `--manifest-sha256`, `--allow-untrusted-manifest`, and `--run-timeout` flags are documented in [Shared configuration](README.md#shared-configuration).

## Environment and flags

The command reads the shared settings below. Their descriptions and requirements are in [Shared configuration](README.md#shared-configuration).

| Variable | CLI flag |
| --- | --- |
| `ENVIRONMENT` | — |
| `STORAGE_TARGETS` | — |
| `ALLOW_INSECURE_TRANSPORT` | `--allow-insecure-transport` |
| `ENCRYPTION` | `--encryption` |
| `ML_KEM_768_X25519_IDENTITY_FILE` | — |
| `X25519_IDENTITY_FILE` | — |
| `TRUSTED_MANIFEST_SHA256` | `--manifest-sha256` |
| `ALLOW_UNTRUSTED_MANIFEST` | `--allow-untrusted-manifest` |
| `RUN_TIMEOUT` | `--run-timeout` |
| `LOG_LEVEL` | — |
| `LOG_FORMAT` | — |

Command-specific settings:

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `RESTORE_DATABASE_URL` | Target database. Must differ from `DATABASE_URL` when both are set; the comparison uses the normalized host, the port (default `5432`), and the database name, ignoring user, password, and query. Must use a secure `sslmode` unless insecure transport is opted in. | Required. | — |
| `DATABASE_URL` | Source database URL used only to reject a restore into the same database, compared by normalized host, port (default `5432`), and database name; user, password, and query are ignored. | Optional. | — |
| — | Run ID to restore. | Required. | `--run-id` |
| — | Parallel restore jobs. | Optional; default `1`; range `1`–`64`. | `--jobs` |
| — | Confirm a destructive restore. | Required. | `--yes` |

## Behavior

1. Validate `--yes`, the run ID, `--jobs`, and the identity file.
2. Read and validate the manifest against the trusted digest.
3. Stage and validate **all** objects before applying anything: globals first when present, then the database dump. Each is decrypted to a `0600` temporary file with size and SHA-256 checks.
4. Apply globals, if present, with `psql --no-psqlrc --no-password --set=ON_ERROR_STOP=0`. The SQL is applied unchanged. Duplicate `CREATE ROLE ... already exists` errors are tolerated so a prepared target can supply the grantor and its `ADMIN OPTION`; any other `ERROR` or `FATAL` fails the restore.
5. Apply the database dump with `pg_restore --exit-on-error --no-password`. Serial mode feeds the validated file on stdin; `--jobs N` uses the file path with `--jobs=N`.
6. Remove the temporary files.

The target database must already exist and should be empty. The command does not use `--clean` or `--create`, and it has no flags to enable them. The target role must be able to create the objects in the dump; restoring globals also requires the ability to create roles and grant privileges, which affects the whole cluster. A tampered, truncated, or mismatched run fails during staging and does not modify the target.

When globals contain `GRANT ... GRANTED BY <role>`, the target cluster must already contain `<role>` with `ADMIN OPTION` on the granted roles. Prepare the target before the restore; the command does not rewrite or remove `GRANTED BY` clauses. Because `pg_dumpall` includes `CREATE ROLE` statements, a prepared target also produces duplicate-role errors; those are the only psql errors tolerated.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | The run was validated and restored. |
| `1` | Invalid flags, configuration, run ID, identity, jobs value, target URL, or missing trust digest; `--yes` was not provided. |
| `2` | Manifest, object, decryption, database, or `pg_restore`/`psql` failure. |

## Security notes

- `restore` is destructive. Never point `RESTORE_DATABASE_URL` at production or at a database you are not prepared to overwrite.
- Do not run restore drills against a shared or production-like cluster; use an isolated, disposable target and destroy it afterwards.
- Globals contain roles, privileges, and password hashes. Protect the restored cluster and any temporary plaintext.
- Use a dedicated target cluster when restoring globals; role and grant changes affect the whole cluster.
- Globals SQL is applied unchanged. If `GRANTED BY` fails, prepare the target grantor and its `ADMIN OPTION`; do not edit the backup to bypass the permission model.
- A prepared target keeps its existing role attributes and passwords because duplicate `CREATE ROLE` statements are ignored. Prepare those roles to match the source before restoring globals.
- `--allow-untrusted-manifest` skips provenance; do not use it for real recovery without an independent reason to trust the run.

## Example

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'
export RESTORE_DATABASE_URL='postgres://<restore-user>:<password>@<host>:5432/<target-database>?sslmode=require'
export ML_KEM_768_X25519_IDENTITY_FILE='/secure/postgres-backups/ml-kem-768-x25519-identity.txt'
export TRUSTED_MANIFEST_SHA256='<64-lowercase-hex>'

./bin/postgres-backups restore \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --jobs 4 \
  --yes
```

`ENCRYPTION` defaults to `ml-kem-768-x25519`; timeout and logging also use their defaults. See the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

Set `DATABASE_URL` as well if you want the CLI to reject a target that points to the source database. The guard compares the normalized host, the port (default `5432`), and the database name, so equivalent URLs that differ only in user, password, or query are still rejected. The restore target must already exist and should be empty. A restore drill with the same command should run in an isolated environment: verify first, restore, check schema, row counts, roles, and application reads, then destroy the target.

## Related documentation

- [`verify.md`](verify.md), [`decrypt.md`](decrypt.md)
