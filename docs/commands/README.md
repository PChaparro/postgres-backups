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

Commands read the process environment and, in development, an optional `.env` file. The settings below are used by more than one command; each command page lists every setting it uses and links here for shared descriptions and requirements.

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| `ENVIRONMENT` | Runtime mode: `development`, `production`, or `test`. Development loads `.env`; other modes use the process environment only. | Optional; default `development`. | — |
| `STORAGE_TARGETS` | Versioned JSON with exactly one primary target and zero or more replicas. See [STORAGE_TARGETS](#storage_targets). | Required by every command. | — |
| `ALLOW_INSECURE_TRANSPORT` | Permit http storage endpoints and PostgreSQL sslmode values below require. | Optional; default false. | `--allow-insecure-transport` |
| `LOG_LEVEL` | Structured log level: `debug`, `info`, `warn`, or `error`. | Optional; default `info`. | — |
| `LOG_FORMAT` | Log encoding: `json` or `text`. | Optional; default `json`. | — |

### STORAGE_TARGETS

`STORAGE_TARGETS` is a compact JSON object. `version` is the schema version and must be `1`; `targets` is a non-empty array with exactly one `primary` target and any number of `replica` targets.

`version` is required even though only `1` is valid today because it lets the parser fail closed if a breaking schema change produces an incompatible object: an unknown version is rejected instead of being misread as the current schema.

| Field | Description | Requirement |
| --- | --- | --- |
| `version` | Schema version used to detect incompatible formats. | Required; must be `1`. |
| `targets` | Array of storage targets. | Required; non-empty. Exactly one target must set `role` to `primary`. |

Each target has these fields:

| Field | Description | Requirement |
| --- | --- | --- |
| `name` | Target name. | Required; must be unique. |
| `role` | `primary` commits the run; `replica` receives a copy. | Required; must be `primary` or `replica`. Exactly one target must be `primary`. |
| `provider` | Storage provider. | Required; must be `s3`. |
| `bucket` | Bucket name. | Required. |
| `region` | Provider region. | Required. |
| `endpoint` | Origin URL for an S3-compatible provider, such as `https://s3.example.com`. Empty uses the provider default. | Optional. Must use `https`; `http` is rejected unless `ALLOW_INSECURE_TRANSPORT=true` or `--allow-insecure-transport` is set. No path, query, fragment, or user information. |
| `prefix` | Object key prefix. Empty uses the bucket root. | Optional. Must not contain backslashes or `..` segments. |
| `force_path_style` | Use path-style addressing instead of virtual-hosted-style addressing. | Optional; JSON boolean. |
| `access_key_id` | Access key ID. | Required. |
| `secret_access_key` | Secret access key. | Required. |

Target names must be unique, and two targets must not resolve to the same provider, endpoint, bucket, and prefix. If you keep the JSON in a file, protect it with mode `0600`; `jq -c . <file>` produces the compact form.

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

| Variable | Description | Requirement |
| --- | --- | --- |
| `RUN_TIMEOUT` | Maximum duration for `backup`, `verify`, `decrypt`, or `restore`. Uses Go duration syntax, for example `90m`, `6h`, `1h30m`, or `1.5h`. | Optional; default `6h`; must be positive. Units are `ns` (nanoseconds), `us`/`µs` (microseconds), `ms` (milliseconds), `s` (seconds), `m` (minutes), and `h` (hours); `d` (days) and `w` (weeks) are not supported. |

### Retention

`backup`, `replicate`, and `reconcile` use these settings. Retention runs after a successful backup or repair and does not run during a dry run.

| Variable | Description | Requirement |
| --- | --- | --- |
| `RETENTION_ENABLED` | Delete eligible complete runs after a successful operation. | Optional; default `true`. |
| `RETENTION_DAYS` | Minimum age in days before a complete run can be deleted. | Optional; default `30`; range `1`–`36500`. |
| `RETENTION_MIN_COUNT` | Minimum number of newest complete runs to keep regardless of age. | Optional; default `7`; minimum `1`. |
| `RETENTION_DRY_RUN` | Report planned deletions without deleting objects. | Optional; default `false`. |
