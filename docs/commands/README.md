# Command reference

Each page covers the synopsis, flags, required environment, behavior, and examples for one command. Use `backup` to create runs; the remaining commands verify, decrypt, restore, or repair them.

| Command | Purpose |
| --- | --- |
| [`backup`](backup.md) | Create an encrypted logical backup, commit it to the primary storage target, and replicate it. |
| [`verify`](verify.md) | Authenticate a committed run and validate every object without connecting to PostgreSQL. |
| [`decrypt`](decrypt.md) | Decrypt one object from a committed run to a file or stdout. |
| [`restore`](restore.md) | Restore a committed run into an explicit target database. |
| [`replicate`](replicate.md) | Repair one committed run in replica targets by copying missing or size-mismatched objects. |
| [`reconcile`](reconcile.md) | Find recent committed runs and repair replicas that are missing objects. |

## Shared configuration

Commands read the process environment and, in development, an optional `.env` file. The settings below are used by more than one command; each command page lists every setting it uses and links here for shared descriptions and requirements. Flags override environment variables for that invocation, and environment variables override defaults. Only non-secret, per-invocation settings have flags; see [Configuration and flags](../../CONTRIBUTING.md#configuration-and-flags) for the criteria.

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `ENVIRONMENT` | Runtime mode: `development`, `production`, or `test`. Development loads `.env`; other modes use the process environment only. | Optional; default `development`. | — |
| `STORAGE_TARGETS` | Versioned JSON with exactly one primary target and zero or more replicas. See [storage targets](../storage-targets.md) for the schema, provider fields, credential modes, and validation rules. | Required by every command. | — |
| `ALLOW_INSECURE_TRANSPORT` | Permit http storage endpoints and PostgreSQL sslmode values below require. | Optional; default false. | `--allow-insecure-transport` |
| `LOG_LEVEL` | Structured log level: `debug`, `info`, `warn`, or `error`. | Optional; default `info`. | — |
| `LOG_FORMAT` | Log encoding: `json` or `text`. | Optional; default `json`. | — |

### Encryption and recovery

`backup`, `verify`, `decrypt`, and `restore` share these settings. `backup` uses public recipients; the recovery commands use a private identity and a trusted manifest digest.

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `ENCRYPTION` | Encryption algorithm: `ml-kem-768-x25519` (post-quantum) or `x25519` (classical). Used by `backup`, `verify`, `decrypt`, and `restore`. | Optional; default `ml-kem-768-x25519`. | `--encryption` |
| `ML_KEM_768_X25519_IDENTITY_FILE` | Private identity file for `ml-kem-768-x25519`. Used by `verify`, `decrypt`, and `restore`. | Required by those commands when `ENCRYPTION=ml-kem-768-x25519`; the file must be mode `0600`. | — |
| `X25519_IDENTITY_FILE` | Private identity file for `x25519`. Used by `verify`, `decrypt`, and `restore`. | Required by those commands when `ENCRYPTION=x25519`; the file must be mode `0600`. | — |
| `TRUSTED_MANIFEST_SHA256` | Expected SHA-256 of the plaintext manifest. | Required by `verify`, `decrypt`, and `restore` unless untrusted mode is enabled. | `--manifest-sha256` |
| `ALLOW_UNTRUSTED_MANIFEST` | Skip the external digest check. | Optional; default `false`. | `--allow-untrusted-manifest` |

### Execution

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `RUN_TIMEOUT` | Maximum duration for `backup`, `verify`, `decrypt`, or `restore`. Uses Go duration syntax, for example `90m`, `6h`, `1h30m`, or `1.5h`. | Optional; default `6h`; must be positive. Units are `ns` (nanoseconds), `us`/`µs` (microseconds), `ms` (milliseconds), `s` (seconds), `m` (minutes), and `h` (hours); `d` (days) and `w` (weeks) are not supported. | `--run-timeout` (`backup`, `verify`, `decrypt`, `restore`) |

`replicate` and `reconcile` validate `RUN_TIMEOUT` but do not apply a timeout, so they do not expose `--run-timeout`.

### Retention

`backup`, `replicate`, and `reconcile` use these settings. Retention runs after a successful backup or repair and does not run during a dry run.

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `RETENTION_ENABLED` | Delete eligible complete runs after a successful operation. | Optional; default `true`. | `--retention-enabled` |
| `RETENTION_DAYS` | Minimum age in days before a complete run can be deleted. | Optional; default `30`; range `1`–`36500`. | `--retention-days` |
| `RETENTION_MIN_COUNT` | Minimum number of newest complete runs to keep regardless of age. | Optional; default `7`; minimum `1`. | `--retention-min-count` |
| `RETENTION_DRY_RUN` | Report planned deletions without deleting objects. | Optional; default `false`. | `--retention-dry-run` |
