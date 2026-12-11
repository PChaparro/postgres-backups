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

### Azure Blob Storage

- `account_name`, `container`, and `prefix`: the container must exist; the prefix is created by object keys and does not need to exist beforehand. Azure container names are unique per storage account, so the account name is part of the destination identity.
- `blob_endpoint`: empty derives `https://<account_name>.blob.core.windows.net`. Set it for Azure sovereign clouds, Azure Stack, private endpoints, or Azurite. Unlike S3 and GCS, the service URL may include a path; Azurite uses `http://127.0.0.1:10000/devstoreaccount1`.
- Use exactly one credential mode:
  - `account_key`: base64-encoded storage account key. It grants full access to the account; prefer a container-scoped SAS or `default_credential` when possible.
  - `sas_token`: container-scoped SAS. Set an expiry and only the permissions the CLI needs. A leading `?` is accepted and normalized.
  - `default_credential`: Microsoft Entra ID through `DefaultAzureCredential`, including managed identity, workload identity, service principal environment variables, and the Azure CLI. The identity needs a data-plane role such as Storage Blob Data Contributor on the container or account.
- `account_key`, `sas_token`, and `default_credential` are mutually exclusive; more than one is rejected. Connection strings and anonymous access are not supported.
- ADLS Gen2 is Blob Storage with hierarchical namespace (HNS) enabled at the account level. The adapter lists with metadata and skips directory entries, so object operations work on both flat and HNS accounts. It does not manage ACLs, DFS directory operations, or empty directories. Azurite does not emulate HNS, so the HNS path is supported but not exercised by the E2E suite.
- Object metadata names are case-insensitive in Azure and may be canonicalized. The CLI uses `run_id` and `tool_version`, which are valid Azure metadata names.

### SFTP

- `host`, `port`, `user`, and `base_path`: `base_path` must exist and be a directory; empty uses the SSH user's home directory. The adapter creates the target prefix and run directories as needed, but not `base_path` itself.
- Use exactly one authentication mode:
  - `password`: password authentication. Prefer a mounted key when possible.
  - `private_key`: inline PEM private key. The key is a secret inside `STORAGE_TARGETS`.
  - `private_key_file`: mounted PEM private key. Recommended for production.
- `private_key_passphrase` is optional and only valid with a private key.
- Use exactly one host-key mode:
  - `known_hosts`: OpenSSH `known_hosts` file. Plain entries, `@revoked`, hashed host names, and `[host]:port` are supported.
  - `host_key`: a single authorized-keys line with the expected host public key.
- `@cert-authority` is rejected. Host certificate authorities are not accepted in this delivery, and there is no insecure host-key mode. `ALLOW_INSECURE_TRANSPORT` does not affect SFTP host-key verification.
- `base_path` is a path boundary, not a sandbox. Use a dedicated SSH account and a remote tree that untrusted users cannot modify. The adapter rejects symlinks and non-regular files, but server-side permissions provide the real containment.
- SFTP has no object metadata or content type. The adapter ignores both; `run_id` and `tool_version` cannot be stored as remote metadata.
- Listing is client-side and recursive with literal prefix semantics. A prefix is not a directory boundary, and results are globally ordered by object key. The adapter skips symlinks and temporary files, bounds depth and directory entries, and paginates after sorting. Large trees cost more than object-store listings.
- `Put` writes to a temporary file in the destination directory, requires `Sync`, and publishes with an atomic rename. Overwrite uses `PosixRename`; if the server does not support it, an existing target is not replaced.
- Delete is idempotent for missing objects and removes empty run directories up to, but not above, `base_path`.

## Validation procedure

Use this procedure when adding a provider to the matrix:

1. Create a disposable bucket and credentials scoped to that bucket and prefix.
2. Run `backup` against a disposable PostgreSQL database. Repeat with `ml-kem-768-x25519` and `x25519`.
3. Run `verify`, `decrypt`, `restore`, `replicate`, and `reconcile` against the same run.
4. Confirm retention deletes an expired complete run and keeps an incomplete run.
5. Confirm the provider handles multipart uploads correctly, including aborting an interrupted upload. Azure block blobs are an exception: uncommitted blocks expire automatically, so there is no explicit abort. SFTP has no multipart upload; confirm temporary-file cleanup and the `Sync` plus rename path instead.
6. Confirm credential scoping and, when the provider supports hierarchical namespaces, that directory entries are not treated as backup objects. For SFTP, confirm the host key is pinned, a wrong host key fails before authentication, and symlinks are not followed.
7. Record the provider, endpoint style, region, tool version, date, and outcome in the table above.

## Limitations

- The S3 adapter uses static credentials only. It does not support instance profiles, assume-role, web identity, custom certificate authorities, or per-provider retry policies.
- The GCS adapter supports service account files, inline service account JSON, and Application Default Credentials. It does not implement customer-managed encryption keys or a custom retry policy.
- The Azure adapter supports shared key, container SAS, and Microsoft Entra ID through `DefaultAzureCredential`. It does not support connection strings, anonymous access, or Azure Files, Queues, and Tables. It uses the Blob API rather than the DFS API, so it does not manage ADLS Gen2 ACLs, atomic directory operations, or empty directories.
- The SFTP adapter supports password, inline private key, and mounted private-key authentication, with `known_hosts` or a pinned `host_key`. It does not support SSH agents, keyboard-interactive authentication, SCP, FTP, FTPS, host certificate authorities, object metadata, content types, or server-side pagination. It does not provide a chroot or sandbox; use server-side permissions and a dedicated account.
- Client-side encryption is independent of the provider. Server-side encryption can be enabled on the bucket but is not required and is not verified by this tool.
- Replication copies objects; it does not reconcile provider-specific metadata or storage classes.

## Security warnings

- Scope credentials to the bucket and prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Never put credentials in `STORAGE_TARGETS` examples, logs, issues, or commits.
- For GCS, prefer `credentials_adc` on GCP or `credentials_file` elsewhere. `credentials_json` is a long-lived service account key stored in an environment variable; use it only when the platform cannot mount a file.
- For Azure, prefer a container-scoped SAS with an expiry or `default_credential`. An account key grants full access to the storage account; if you must use one, store it in a secret and never in `STORAGE_TARGETS` examples or logs.
- Protect the GCS service account file with mode `0600` and mount it read-only. A group/other-readable file is accepted with a warning because secret mounts vary, but it weakens isolation.
- For SFTP, prefer a mounted `private_key_file` over a password or inline key. Protect the key and `known_hosts` files with mode `0600`, use a dedicated SSH account, and pin the server host key. Do not accept host certificate authorities (`@cert-authority`) or disable host-key verification.
- `base_path` is not a sandbox. Server-side permissions must prevent untrusted writers from replacing files or creating symlinks in the backup tree.
- Configure a bucket lifecycle rule to abort incomplete multipart uploads where the provider supports them; the client aborts on a best-effort basis and cannot clean up after a lost process.
- Treat provider-side encryption as defense in depth. Backup objects are already encrypted client-side, and the private identity is never uploaded.
