# `verify`

Authenticate a committed run and validate every object without connecting to PostgreSQL.

## Synopsis

```text
postgres-backups verify [flags]
```

## Arguments

`verify` takes no values directly after the command name; every input is passed with a flag, and `--run-id` is required. It also accepts the shared `--encryption`, `--manifest-sha256`, `--allow-untrusted-manifest`, and `--run-timeout` flags, documented in [Shared configuration](README.md#shared-configuration).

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
| — | Run ID to verify. | Required. | `--run-id` |

## Behavior

1. Download and decrypt `manifest.json.enc`.
2. Compare its SHA-256 with the trusted digest in constant time, unless untrusted mode is enabled.
3. Validate the manifest schema, run ID, encryption algorithm, object keys, sizes, and SHA-256 values.
4. For each object: download the ciphertext to a `0600` temporary file, compare its size, decrypt to a `0600` plaintext temporary file, and compare plaintext size and SHA-256.
5. Run `pg_restore --list` on the decrypted database archive to validate its table of contents.
6. Remove the temporary files.

No database connection is opened. `verify` proves that the committed objects are authentic and internally consistent. It does not prove that a full restore will succeed; run a periodic restore drill for that.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | The run is authentic and every object validates. |
| `1` | Invalid flags, configuration, run ID, identity file, or missing trust digest. |
| `2` | Manifest authentication failed, a size or hash mismatched, an object is missing, or the dump table of contents is invalid. |

## Security notes

- `verify` requires a private identity. Run it on a dedicated verification host where possible, with read-only storage credentials.
- The external digest is the provenance anchor. Without it, or with `--allow-untrusted-manifest`, a storage writer who knows the recipients could substitute a run. The command warns in untrusted mode.
- Temporary plaintext exists during verification; it is mode `0600` and removed afterwards, but a host compromise during the run can read it.

## Examples

As noted in the README, this is a representative example; prefer injecting secrets from your scheduler or secret manager.

```bash
export ENVIRONMENT='production'
export STORAGE_TARGETS='{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"<bucket>","region":"<region>","endpoint":"","prefix":"<prefix>","force_path_style":false,"access_key_id":"<access-key-id>","secret_access_key":"<secret-access-key>"}]}'
export ML_KEM_768_X25519_IDENTITY_FILE='/secure/postgres-backups/ml-kem-768-x25519-identity.txt'
export TRUSTED_MANIFEST_SHA256='<64-lowercase-hex>'

./bin/postgres-backups verify --run-id 20261205T030000Z-a1b2c3d4
```

`ENCRYPTION` defaults to `ml-kem-768-x25519`; timeout and logging also use their defaults. See the [shared configuration](README.md#shared-configuration) and the [flags](#environment-and-flags) to override them.

Passing the digest explicitly and forcing the classical algorithm:

```bash
export X25519_IDENTITY_FILE='/secure/postgres-backups/x25519-identity.txt'

./bin/postgres-backups verify \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --encryption x25519 \
  --manifest-sha256 "<64-lowercase-hex>"
```

Untrusted debugging mode (not for recovery decisions):

```bash
./bin/postgres-backups verify \
  --run-id 20261205T030000Z-a1b2c3d4 \
  --allow-untrusted-manifest
```

## Related documentation

- [`decrypt.md`](decrypt.md), [`restore.md`](restore.md)
