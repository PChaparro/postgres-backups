# Storage providers

`postgres-backups` writes every backup run to object storage. The `provider` field in `STORAGE_TARGETS` is a configuration-level discriminator, not a domain concept: use cases depend on the `ObjectStore` contract in `internal/modules/shared/domain/definitions`, and only `cmd/cli/main.go` selects a concrete adapter.

## Configuration

The target schema, common and provider-specific fields, credential modes, and validation rules are documented in [storage targets](../storage-targets.md). Operational notes:

### S3

- `endpoint`: empty uses the AWS endpoint. For a self-hosted or compatible service, use an origin URL such as `https://s3.example.com`.
- `force_path_style`: enable when the provider requires path-style addressing. MinIO commonly requires it; AWS S3 does not.
- `region`: required for SigV4 signing even when `endpoint` is set. Use the region documented by the provider.
- `bucket` and `prefix`: the bucket must exist; the prefix is created by object keys and does not need to exist beforehand.
- `access_key_id` and `secret_access_key`: static credentials with permission to put, get, stat, list, and delete objects in the bucket.

### Google Cloud Storage

- `bucket` and `prefix`: the bucket must exist; the prefix is created by object keys and does not need to exist beforehand.
- `endpoint`: empty uses the Google Cloud Storage endpoint. Set it only for a compatible emulator or private endpoint.
- Prefer `credentials_adc` on GCP or `credentials_file` elsewhere. `credentials_json` is a long-lived service account key stored in an environment variable; use it only when the platform cannot mount a file.
- `credentials_adc` follows the standard ADC chain: `GOOGLE_APPLICATION_CREDENTIALS`, the local gcloud ADC file, then the metadata server. If `GOOGLE_APPLICATION_CREDENTIALS` is set while `credentials_adc` is enabled, the CLI emits a warning because that file takes precedence over the metadata server.
- GCS does not use `region`, `force_path_style`, `access_key_id`, or `secret_access_key`; those fields are rejected for a `gcs` target.

## Validation procedure

Use this procedure when adding a provider to the matrix:

1. Create a disposable bucket and credentials scoped to that bucket and prefix.
2. Run `backup` against a disposable PostgreSQL database. Repeat with `ml-kem-768-x25519` and `x25519`.
3. Run `verify`, `decrypt`, `restore`, `replicate`, and `reconcile` against the same run.
4. Confirm retention deletes an expired complete run and keeps an incomplete run.
5. Confirm the provider handles multipart uploads correctly, including aborting an interrupted upload.
6. Record the provider, endpoint style, region, tool version, date, and outcome in the table above.

## Limitations

- The S3 adapter uses static credentials only. It does not support instance profiles, assume-role, web identity, custom certificate authorities, or per-provider retry policies.
- The GCS adapter supports service account files, inline service account JSON, and Application Default Credentials. It does not implement customer-managed encryption keys or a custom retry policy.
- Client-side encryption is independent of the provider. Server-side encryption can be enabled on the bucket but is not required and is not verified by this tool.
- Replication copies objects; it does not reconcile provider-specific metadata or storage classes.

## Security warnings

- Scope credentials to the bucket and prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Never put credentials in `STORAGE_TARGETS` examples, logs, issues, or commits.
- For GCS, prefer `credentials_adc` on GCP or `credentials_file` elsewhere. `credentials_json` is a long-lived service account key stored in an environment variable; use it only when the platform cannot mount a file.
- Protect the GCS service account file with mode `0600` and mount it read-only. A group/other-readable file is accepted with a warning because secret mounts vary, but it weakens isolation.
- Configure a bucket lifecycle rule to abort incomplete multipart uploads; the client aborts on a best-effort basis and cannot clean up after a lost process.
- Treat provider-side encryption as defense in depth. Backup objects are already encrypted client-side, and the private identity is never uploaded.
