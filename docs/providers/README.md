# Storage providers

`postgres-backups` writes every backup run to S3-compatible object storage. The `provider` field in `STORAGE_TARGETS` is a configuration-level discriminator, not a domain concept: use cases depend on the `ObjectStore` contract in `internal/modules/shared/domain/definitions`, and only `cmd/cli/main.go` selects a concrete adapter.

## Validation status

| Provider | Status | Evidence |
| --- | --- | --- |
| MinIO | Manually validated | Manual smoke runs against a disposable MinIO instance. Automated E2E coverage is pending. |
| Amazon S3 | Not validated | Expected to work through the S3 adapter. Staging validation is pending. |
| Cloudflare R2 | Not validated | S3-compatible API; multipart, listing, and addressing behavior must be confirmed before production. |
| Backblaze B2 | Not validated | S3-compatible API; region and addressing behavior must be confirmed before production. |
| Wasabi | Not validated | S3-compatible API; region and addressing behavior must be confirmed before production. |
| Other S3-compatible services | Not validated | "S3-compatible" describes an API family, not a guarantee. Validate before relying on it. |

"Manually validated" means a maintainer exercised the project binary against a disposable instance and recorded the result. "Not validated" means the provider is expected to work but has no verified evidence in this repository. The table is not a support commitment.

## Configuration

The shared target fields are documented in [`docs/commands/README.md`](../commands/README.md#storage_targets). Provider-specific guidance:

- `provider`: only `s3` is accepted today. Adding another value requires a new adapter; see the [storage provider guide](../guides/adding-storage-provider.md).
- `endpoint`: empty uses the AWS endpoint. For a self-hosted or compatible service, use an origin URL such as `https://s3.example.com`. Paths, queries, fragments, and user information are rejected.
- `force_path_style`: enable when the provider requires path-style addressing. MinIO commonly requires it; AWS S3 does not.
- `region`: required for SigV4 signing even when `endpoint` is set. Use the region documented by the provider.
- `bucket` and `prefix`: the bucket must exist; the prefix is created by object keys and does not need to exist beforehand.
- `access_key_id` and `secret_access_key`: static credentials with permission to put, get, stat, list, and delete objects in the bucket.

## Validation procedure

Use this procedure when adding a provider to the matrix:

1. Create a disposable bucket and credentials scoped to that bucket and prefix.
2. Run `backup` against a disposable PostgreSQL database. Repeat with `ml-kem-768-x25519` and `x25519`.
3. Run `verify`, `decrypt`, `restore`, `replicate`, and `reconcile` against the same run.
4. Confirm retention deletes an expired complete run and keeps an incomplete run.
5. Confirm the provider handles multipart uploads correctly, including aborting an interrupted upload.
6. Record the provider, endpoint style, region, tool version, date, and outcome in the table above.

## Limitations

- Static credentials only. The S3 adapter does not support instance profiles, assume-role, web identity, custom certificate authorities, or per-provider retry policies.
- Only the S3 API is implemented. Services that expose a different API need a new `ObjectStore` adapter.
- Client-side encryption is independent of the provider. Server-side encryption can be enabled on the bucket but is not required and is not verified by this tool.
- Replication copies objects; it does not reconcile provider-specific metadata or storage classes.

## Security warnings

- Scope credentials to the bucket and prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Never put credentials in `STORAGE_TARGETS` examples, logs, issues, or commits.
- Configure a bucket lifecycle rule to abort incomplete multipart uploads; the client aborts on a best-effort basis and cannot clean up after a lost process.
- Treat provider-side encryption as defense in depth. Backup objects are already encrypted client-side, and the private identity is never uploaded.
