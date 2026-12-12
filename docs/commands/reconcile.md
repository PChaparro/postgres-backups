# `reconcile`

Discover recent committed runs in the primary and repair any replica that is missing objects.

## Synopsis

```text
postgres-backups reconcile [flags]
```

## Arguments

`reconcile` takes no values directly after the command name; every input is passed with a flag. `--since` sets the lookback window (default `7d`), `--limit` caps the number of runs, and `--target` limits the repair to one replica. `--dry-run`, `--concurrency`, and `--json` control planning, parallelism, and output. The shared `--allow-insecure-transport` and retention flags are documented in [Shared configuration](README.md#shared-configuration).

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
| — | Oldest run age to inspect. Accepts `Nd` or a Go duration; must be positive. | Optional; default `7d`. | `--since` |
| — | Maximum runs to process. | Optional; default `10`; range `1`–`1000`. | `--limit` |
| — | Reconcile only the named replica. | Optional; default all replicas. | `--target` |
| — | Report planned copies without writing. | Optional; default `false`. | `--dry-run` |
| — | Concurrent copies per target. | Optional; default `4`; range `1`–`64`. | `--concurrency` |
| — | Write a JSON result to stdout; logs go to stderr. | Optional; default `false`. | `--json` |

`reconcile` needs no `DATABASE_URL`, no private identity, and no encryption configuration. Configuration validates `RUN_TIMEOUT`, but `reconcile` does not currently apply a separate timeout.

## Behavior

1. Validate `--since`, `--limit`, `--concurrency`, and the optional target.
2. List the primary prefix starting after the timestamp of `now - since`. Only canonical `manifest.json.enc` keys with a valid run ID are considered.
3. Remove duplicates, sort newest first, and cap the list at `--limit`.
4. Run the same repair logic as [`replicate`](replicate.md) for each run: require the primary database and manifest, copy missing or size-mismatched data objects, and copy the manifest last.
5. If successful, not a dry run, and enabled, apply retention.

The command copies ciphertext only; it does not read or write plaintext. `reconcile` is a separate command. `backup` never invokes it implicitly.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Every processed run is complete in every selected replica, or a dry run completed. |
| `1` | Invalid flags, configuration, `--since`, `--limit`, `--concurrency`, or target. |
| `2` | A primary run could not be read, or was incomplete in a way that prevents repair. |
| `3` | One or more replicas remain incomplete. |

## Security notes

- Use least-privilege storage credentials: read access to the primary prefix and write access only to the replica prefixes selected for repair.
- `reconcile` does not verify manifest provenance. A storage writer who can alter the primary can propagate tampered ciphertext to replicas; run `verify` with a trusted digest after repair.

## Examples

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'

./bin/postgres-backups reconcile \
  --since 7d \
  --limit 10 \
  --concurrency 4
```

Retention, timeout, and logging use their defaults. See the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

Inspect the last day of runs without writing:

```bash
./bin/postgres-backups reconcile --since 24h --dry-run --json
```

Repair only one replica, with higher concurrency:

```bash
./bin/postgres-backups reconcile \
  --since 48h \
  --limit 5 \
  --target replica-a \
  --concurrency 8
```

## Related documentation

- [`replicate.md`](replicate.md), [`backup.md`](backup.md)
