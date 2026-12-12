# `replicate`

Repair one committed run in the replica targets by copying missing or size-mismatched ciphertext objects from the primary.

## Synopsis

```text
postgres-backups replicate [flags]
```

## Arguments

`replicate` takes no values directly after the command name; every input is passed with a flag, and `--run-id` is required. `--target` limits the repair to one replica; `--dry-run`, `--concurrency`, and `--json` control planning, parallelism, and output. The shared `--allow-insecure-transport` and retention flags are documented in [Shared configuration](README.md#shared-configuration).

## Environment and flags

The command reads the shared settings below. Their descriptions and requirements are in [Shared configuration](README.md#shared-configuration).

| Variable | CLI flag |
| --- | --- |
| `ENVIRONMENT` | — |
| `STORAGE_TARGETS` | — |
| `ALLOW_INSECURE_TRANSPORT` | `--allow-insecure-transport` |
| `RETENTION_ENABLED` | `--retention-enabled` |
| `RETENTION_DAYS` | `--retention-days` |
| `RETENTION_MIN_COUNT` | `--retention-min-count` |
| `RETENTION_DRY_RUN` | `--retention-dry-run` |
| `RUN_TIMEOUT` | — |
| `LOG_LEVEL` | — |
| `LOG_FORMAT` | — |

Command-specific flags:

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| — | Committed run to replicate. | Required. | `--run-id` |
| — | Replicate only the named replica. | Optional; default all replicas. | `--target` |
| — | Report planned copies without writing. | Optional; default `false`. | `--dry-run` |
| — | Concurrent copies per target. | Optional; default `4`; range `1`–`64`. | `--concurrency` |
| — | Write a JSON result to stdout; logs go to stderr. | Optional; default `false`. | `--json` |

`replicate` needs no `DATABASE_URL`, no private identity, and no `ENCRYPTION`/recipient configuration. Configuration validates `RUN_TIMEOUT`, but `replicate` does not currently apply a separate timeout.

## Behavior

1. Validate the run ID and `--concurrency`.
2. Confirm the primary has both `database.dump.enc` and `manifest.json.enc`. If either is missing, fail before writing to any replica.
3. List every object under the primary run prefix with full pagination. Non-canonical keys are rejected before any copy.
4. For each selected replica, `Stat` each target key. Copy data objects that are missing or have a different size, with bounded concurrency.
5. Copy `manifest.json.enc` last and verify the copied size.
6. With `--dry-run`, report pending copies and write nothing.
7. Exit `3` if any replica remains incomplete. If the command is not a dry run and termination succeeded, apply retention when enabled.

The operation is idempotent: an already complete replica produces no writes. A failure on one target does not stop the other targets. Non-canonical keys under the prefix of the run are rejected before copying; only `database.dump.enc`, `globals.sql.enc`, and `manifest.json.enc` are copied. The command copies ciphertext only; it does not read or write plaintext.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Every selected replica is complete, or a dry run completed. |
| `1` | Invalid flags, configuration, run ID, target, or concurrency. |
| `2` | The primary run is unreadable or incomplete, or listing the primary run failed. |
| `3` | The primary is complete but one or more replicas remain incomplete, including a copy failure on a target. |

## Security notes

- Use credentials that can read the primary prefix and write the replica prefixes. Scope them to those prefixes.

## Examples

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'

./bin/postgres-backups replicate \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --concurrency 4
```

Retention, timeout, and logging use their defaults. See the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

Inspect what would be copied:

```bash
./bin/postgres-backups replicate \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --dry-run \
  --json
```

Repair one replica with more concurrency:

```bash
./bin/postgres-backups replicate \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --target replica-a \
  --concurrency 8
```

## Related documentation

- [`backup.md`](backup.md), [`reconcile.md`](reconcile.md)
