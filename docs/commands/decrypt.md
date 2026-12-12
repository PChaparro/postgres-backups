# `decrypt`

Decrypt one object from a committed run stored in the primary S3-compatible target and write it to a file or stdout.

## Synopsis

```text
postgres-backups decrypt [flags]
```

## Arguments

`decrypt` takes no values directly after the command name; every input is passed with a flag, and `--run-id` is required. Use `--object` to select `database` (default), `globals`, or `manifest`, and choose exactly one output mode: `--output <path>` or `--stdout`. Add `--force` to overwrite an existing `--output` file. The shared `--encryption`, `--manifest-sha256`, `--allow-untrusted-manifest`, and `--run-timeout` flags are documented in [Shared configuration](README.md#shared-configuration).

The trusted digest is the expected SHA-256 of the plaintext manifest. Set it with `--manifest-sha256` or `TRUSTED_MANIFEST_SHA256`; the flag wins. If neither is set, the command fails unless `--allow-untrusted-manifest` is enabled.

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

Command-specific flags:

| Variable | Description | Requirement | CLI flag |
| --- | --- | --- | --- |
| — | Run ID to decrypt. | Required. | `--run-id` |
| — | Object to decrypt: `database`, `globals`, or `manifest`. | Optional; default `database`. | `--object` |
| — | Output path. Mutually exclusive with `--stdout`. | Required when `--stdout` is not used. | `--output` |
| — | Write plaintext to stdout. Mutually exclusive with `--output`. | Required when `--output` is not used. | `--stdout` |
| — | Overwrite an existing `--output` file. Only valid with `--output`. | Optional; default `false`. | `--force` |

Exactly one of `--output` or `--stdout` is required. With `--object manifest`, the manifest is decrypted even if its JSON is invalid; this is useful for inspecting a damaged manifest. For `database` and `globals`, the command first verifies the manifest's SHA-256 against the trusted digest (unless `--allow-untrusted-manifest` is set), validates the manifest contents, and checks that the requested object is listed with the expected size and hash. It decrypts the object only after those checks pass.

## Behavior

1. Load `STORAGE_TARGETS`, select the primary storage target, and validate the flag combination and identity file.
2. Determine the trusted digest from `--manifest-sha256` or `TRUSTED_MANIFEST_SHA256`, with the flag taking precedence; fail if neither is set and untrusted mode is not enabled.
3. For `--object manifest`, download the encrypted manifest from the primary target, authenticate it against the trusted digest unless untrusted mode is enabled, decrypt it, and write it to the output path or stdout. The JSON is not validated.
4. For `database` or `globals`, download the manifest, authenticate it against the trusted digest unless untrusted mode is enabled, validate its contents, then locate the requested object, download and decrypt it to a `0600` temporary file, and compare its size and SHA-256.
5. Write the validated plaintext to the output path or stdout.
6. Remove temporary files.

With `--output`, the file is written atomically after validation. Without `--force`, an existing output file is an error. With `--stdout`, a closed pipe can leave a partial stream, so only use it when you control the consumer.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | The object was decrypted and written to the requested output. |
| `1` | Invalid flags, configuration, run ID, identity file, or missing trust digest. |
| `2` | Manifest authentication, object validation, decryption, or storage failed. |

## Security notes

- The output is plaintext. Choose a protected path, restrict access, and delete it when finished.
- Prefer `--output` over `--stdout` for large objects; stdout can be captured by logs or terminals.
- `--force` overwrites an existing file. Confirm the path before using it.
- `--allow-untrusted-manifest` skips provenance. It is a debugging aid, not a recovery default.
- The identity file must be `0600`. Do not pass identities on the command line.

## Examples

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'
export ML_KEM_768_X25519_IDENTITY_FILE='/secure/postgres-backups/ml-kem-768-x25519-identity.txt'
export TRUSTED_MANIFEST_SHA256='<64-lowercase-hex>'

./bin/postgres-backups decrypt \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --object database \
  --output /secure/restore/database.dump
```

`ENCRYPTION` defaults to `ml-kem-768-x25519`; timeout and logging also use their defaults. See the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

Overwrite an existing file intentionally:

```bash
./bin/postgres-backups decrypt \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --object database \
  --output /secure/restore/database.dump \
  --force
```

Decrypt the manifest, even if its JSON is damaged:

```bash
./bin/postgres-backups decrypt \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --object manifest \
  --output /secure/restore/manifest.json
```

Write the globals script to stdout:

```bash
./bin/postgres-backups decrypt \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --object globals \
  --stdout > /secure/restore/globals.sql
```

## Related documentation

- [`verify.md`](verify.md), [`restore.md`](restore.md)
