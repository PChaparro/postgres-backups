# Storage targets

`STORAGE_TARGETS` is a versioned JSON document with one primary target and zero or more replicas. The CLI reads it from the process environment; in development it can also come from `.env`. The value is a JSON string, not a file path.

```json
{
  "version": 1,
  "targets": [
    {
      "name": "primary",
      "role": "primary",
      "provider": "s3",
      "bucket": "<bucket>",
      "region": "<region>",
      "endpoint": "",
      "prefix": "<prefix>",
      "force_path_style": false,
      "access_key_id": "<access-key-id>",
      "secret_access_key": "<secret-access-key>"
    }
  ]
}
```

Formatting is only for readability; the CLI accepts whitespace. If you keep the document in a file, protect it with mode `0600` and produce the compact form with:

```bash
jq -c . storage-targets.json
```

## Schema

| Field | Description | Requirement |
| --- | --- | --- |
| `version` | Schema version used to detect incompatible formats. | Required; must be `1`. |
| `targets` | Array of storage targets. | Required; non-empty. Exactly one target must set `role` to `primary`. |

`version` is required even though only `1` is valid today. An unknown version is rejected instead of being misread as the current schema.

## Common target fields

| Field | Description | Requirement |
| --- | --- | --- |
| `name` | Target name used in diagnostics. | Required; must be unique. |
| `role` | `primary` commits the run; `replica` receives a copy. | Required; must be `primary` or `replica`. Exactly one target must be `primary`. |
| `provider` | Storage provider: `s3`, `gcs`, `azure`, or `sftp`. | Required. |
| `prefix` | Object key prefix. Empty uses the bucket root. | Optional. Must not contain backslashes or `..` segments. |

Provider-specific fields are decoded against the concrete provider type. An unknown field, or a field that belongs to another provider, is rejected instead of being silently ignored. For example, a `gcs` target with `region` fails, an `s3` target with `credentials_adc` fails, etc.

Two targets must not resolve to the same effective destination. The destination is the tuple of provider, normalized endpoint, bucket or account and container, and normalized prefix. Reusing the same bucket and prefix across different providers is allowed. Azure container names are unique per storage account, so the account name is part of the Azure destination. For SFTP, the destination includes the host, port, SSH user, base path, and prefix.

## S3 targets

| Field | Description | Requirement |
| --- | --- | --- |
| `bucket` | Bucket name. | Required. |
| `region` | Provider region used for SigV4 signing. | Required, including when `endpoint` is set. |
| `endpoint` | Origin URL for an S3-compatible provider, such as `https://s3.example.com`. Empty uses the provider default. | Optional. Must use `https`; `http` is rejected unless `ALLOW_INSECURE_TRANSPORT=true` or `--allow-insecure-transport` is set. No path, query, fragment, or user information. |
| `force_path_style` | Use path-style addressing instead of virtual-hosted-style addressing. | Optional JSON boolean; default `false`. Enable it when the provider or an older bucket requires it. |
| `access_key_id` | Static access key identifier. | Required. |
| `secret_access_key` | Static secret access key. | Required. |

The S3 adapter supports static access keys only. It does not use instance profiles, assume-role, web identity, or custom certificate authorities.

```json
{
  "name": "primary",
  "role": "primary",
  "provider": "s3",
  "bucket": "backups",
  "region": "us-east-1",
  "endpoint": "",
  "prefix": "prod/app",
  "force_path_style": false,
  "access_key_id": "<access-key-id>",
  "secret_access_key": "<secret-access-key>"
}
```

## Google Cloud Storage targets

| Field | Description | Requirement |
| --- | --- | --- |
| `bucket` | Bucket name. | Required. |
| `endpoint` | Origin URL for a GCS-compatible endpoint. Empty uses the Google Cloud Storage endpoint. | Optional. Must use `https`; `http` is rejected unless `ALLOW_INSECURE_TRANSPORT=true` or `--allow-insecure-transport` is set. No path, query, fragment, or user information. |
| `credentials_file` | Path to a service account JSON file. | Exactly one credential mode is required. See [Credentials](#credentials). |
| `credentials_json` | Service account JSON document inline. | Exactly one credential mode is required. See [Credentials](#credentials). |
| `credentials_adc` | Use Application Default Credentials. | Exactly one credential mode is required; JSON boolean `true`. See [Credentials](#credentials). |

The GCS provider rejects `region`, `force_path_style`, `access_key_id`, and `secret_access_key`. It does not use static access keys.

```json
{
  "name": "primary",
  "role": "primary",
  "provider": "gcs",
  "bucket": "backups",
  "prefix": "prod/app",
  "credentials_adc": true
}
```

## Azure Blob Storage targets

| Field | Description | Requirement |
| --- | --- | --- |
| `account_name` | Azure storage account name. | Required; 3 to 24 lowercase letters or digits. |
| `container` | Blob container name. | Required; 3 to 63 lowercase letters, digits, or single hyphens. It must start and end with an alphanumeric character and must not contain `--`. |
| `blob_endpoint` | Full Blob service URL. Empty derives `https://<account_name>.blob.core.windows.net`. | Optional. Must use `https`; `http` is rejected unless `ALLOW_INSECURE_TRANSPORT=true` or `--allow-insecure-transport` is set. Query, fragment, and user information are rejected. A path is allowed for Azurite, Azure Stack, or a private endpoint. |
| `account_key` | Base64-encoded storage account key. | Exactly one credential mode is required. See [Azure credentials](#azure-credentials). |
| `sas_token` | Container or account SAS token, with or without a leading `?`. | Exactly one credential mode is required. The value must not contain `://`. See [Azure credentials](#azure-credentials). |
| `default_credential` | Use `DefaultAzureCredential` (Entra ID). | Exactly one credential mode is required; JSON boolean `true`. See [Azure credentials](#azure-credentials). |

The Azure provider rejects S3 and GCS fields such as `bucket`, `region`, `force_path_style`, `access_key_id`, `secret_access_key`, `credentials_file`, `credentials_json`, and `credentials_adc`.

```json
{
  "name": "primary",
  "role": "primary",
  "provider": "azure",
  "account_name": "myaccount",
  "container": "backups",
  "prefix": "prod/app",
  "account_key": "<base64-account-key>"
}
```

For Azurite, set `blob_endpoint` to the account URL, for example `http://127.0.0.1:10000/devstoreaccount1`, and allow insecure transport only for the disposable instance.

## SFTP targets

| Field | Description | Requirement |
| --- | --- | --- |
| `host` | SFTP server host name or IP address. | Required. No scheme, path, or user information. |
| `port` | SSH port. | Optional; default `22`; must be between `1` and `65535`. |
| `user` | SSH user name. | Required. No slashes or `@`. |
| `base_path` | Remote directory under which objects are stored. Empty uses the SSH user's home directory. | Optional. Must exist and be a directory. Must not contain `..` segments, backslashes, or NUL. |
| `password` | Password authentication. | Exactly one authentication mode. Secret. |
| `private_key` | Inline PEM private key. | Exactly one authentication mode. Secret. |
| `private_key_file` | Path to a PEM private key file. | Exactly one authentication mode. See [SFTP credentials](#sftp-credentials). |
| `private_key_passphrase` | Passphrase for an encrypted private key. | Optional; only with `private_key` or `private_key_file`. Secret. |
| `known_hosts` | Path to an OpenSSH `known_hosts` file used to verify the server host key. | Exactly one host-key mode. See [SFTP host verification](#sftp-host-verification). |
| `host_key` | Authorized-keys line with the expected server host public key. | Exactly one host-key mode. Must be a plain host key, not a certificate. |

The SFTP provider rejects fields from other providers, such as `bucket`, `region`, `credentials_file`, `account_name`, or `container`. It requires exactly one authentication mode and exactly one host-key mode. There is no insecure mode and no fallback from key authentication to password authentication.

The adapter resolves `base_path` at startup and fails closed if it is missing or not a directory. It creates the target prefix and run directories as needed, not `base_path` itself. `base_path` is a path boundary for the adapter, not a sandbox. Use a dedicated SSH account whose home or configured base path contains only backup data, and do not let untrusted users write to that tree. The adapter rejects symlinks and non-regular files, but a remote writer can still race path checks; server-side permissions are the real containment boundary.

`List` uses literal prefix matching and global lexicographic ordering. A prefix such as `prod/a` also matches `prod/ab`; it is not a directory boundary. Continuation pages resume after the last returned key.

```json
{
  "name": "primary",
  "role": "primary",
  "provider": "sftp",
  "host": "backup.example.com",
  "port": 22,
  "user": "backup",
  "base_path": "/srv/postgres-backups",
  "prefix": "prod/app",
  "private_key_file": "/run/secrets/sftp_key",
  "known_hosts": "/run/secrets/known_hosts"
}
```

`known_hosts` supports plain entries, `@revoked`, hashed host names, and `[host]:port`. The CLI rejects `@cert-authority`; host certificate authorities are not accepted in this delivery. A `host_key` must be a plain public key, not a certificate.

## Credentials

The `gcs`, `azure`, and `sftp` providers require exactly one authentication mode; the modes are provider-specific.

### GCS credentials

| Mode | Use when | Stored secret |
| --- | --- | --- |
| `credentials_file` | VPS, Docker, Kubernetes, or any host that can mount a file. Recommended outside GCP. | A service account JSON file. |
| `credentials_json` | The platform only injects environment variables, such as Railway, Fly.io, or Heroku. | A long-lived service account key in the environment. |
| `credentials_adc` | GKE with Workload Identity, Cloud Run, GCE, or a local `gcloud auth application-default login`. | No long-lived key on keyless platforms. |

`credentials_file` and `credentials_json` never fall back to ADC.

For `credentials_file`, the file must:

- exist and be a regular file;
- be no larger than 1 MiB;
- be readable by the owner;
- not be writable by group or others;
- contain a service account JSON document with `type`, `project_id`, `client_email`, and `private_key`.

Mode `0600` is recommended. A file readable by group or others is accepted with a warning because Docker and Kubernetes secret mounts often use `0444` or `0644`, but that weakens isolation. A file writable by group or others is rejected.

`credentials_json` is the full service account JSON document, for example:

```json
{
  "name": "primary",
  "role": "primary",
  "provider": "gcs",
  "bucket": "backups",
  "prefix": "prod/app",
  "credentials_json": "{\"type\":\"service_account\",\"project_id\":\"...\",\"client_email\":\"...\",\"private_key\":\"...\"}"
}
```

This is a long-lived service account key. Prefer `credentials_file` or `credentials_adc` when the platform supports them.

`credentials_adc: true` tells the Google client to resolve Application Default Credentials. It does not select a specific identity; it follows the standard chain:

1. `GOOGLE_APPLICATION_CREDENTIALS`, if set to a service account JSON file.
2. The local gcloud ADC file, usually `~/.config/gcloud/application_default_credentials.json`; on Windows, `%APPDATA%\gcloud\application_default_credentials.json`.
3. The metadata server, for example `http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token` or `169.254.169.254`.

If none is available, client construction fails before storage I/O. If `GOOGLE_APPLICATION_CREDENTIALS` is set while `credentials_adc` is enabled, the CLI emits a warning because that file takes precedence over the metadata server.

On GKE, prefer Workload Identity: bind a Kubernetes service account to a Google service account with `roles/iam.workloadIdentityUser`, grant the Google service account access to the bucket, and run the job with that Kubernetes service account. No service account key is stored.

### GCS emulator

`STORAGE_EMULATOR_HOST` is supported only for tests. If a GCS target is present and `ENVIRONMENT != test`, the CLI rejects the variable before any storage I/O. The E2E harness uses this path with `fake-gcs-server`.

### Azure credentials

| Mode | Use when | Stored secret |
| --- | --- | --- |
| `account_key` | Any host that can inject a storage account key. | Base64 storage account key. |
| `sas_token` | You need scoped, revocable access without sharing the account key. | A container or account SAS token. |
| `default_credential` | Azure-hosted workloads using managed identity, workload identity, or a service principal. | No long-lived account key; the CLI uses Entra ID. |

`account_key` is the standard base64 key shown in the Azure portal. The CLI validates that it is base64 without printing it. Prefer a key stored in a secret manager and rotate it regularly.

`sas_token` may be a container or account SAS. Prefer a container SAS scoped to the backup container with only the permissions the CLI needs. The CLI accepts an optional leading `?` and rejects values containing `://`.

`default_credential: true` uses `azidentity.NewDefaultAzureCredential`. The identity must have permission to read, write, list, and delete blobs in the container, for example the `Storage Blob Data Contributor` role. No account key is stored. The automated E2E suite validates shared key and SAS with Azurite; it does not validate `default_credential` against Entra ID.

Exactly one of `account_key`, `sas_token`, or `default_credential: true` must be set. `default_credential: false` does not select a mode.

### SFTP credentials

| Mode | Use when | Stored secret |
| --- | --- | --- |
| `password` | The server uses password authentication. | The password in `STORAGE_TARGETS`. |
| `private_key` | The platform only injects environment variables. | The private key in `STORAGE_TARGETS`. |
| `private_key_file` | A secret can be mounted as a file. Recommended. | A private key file. |

Exactly one mode is required. `private_key_passphrase` is optional and only valid with a private key.

For `private_key_file`, the file must:

- exist and be a regular file;
- be no larger than 1 MiB;
- be readable by the owner;
- not be writable by group or others.

Mode `0600` is recommended. A file readable by group or others is accepted with a warning because secret mounts vary; a file writable by group or others is rejected.

`known_hosts` is a trust file, not an authentication credential. It has the same regular-file, size, owner-readable, and not-group/other-writable checks, but group/other-readable files do not emit a warning.

`password`, inline `private_key`, and `private_key_passphrase` are secrets inside `STORAGE_TARGETS`. Prefer `private_key_file` and a mounted secret when the platform supports it.

### SFTP host verification

Exactly one host-key mode is required:

- `known_hosts`: path to an OpenSSH `known_hosts` file. The CLI reads it once, rejects `@cert-authority`, and accepts plain entries, `@revoked`, hashed host names, and `[host]:port`.
- `host_key`: a single authorized-keys line with the expected host public key. Certificates are rejected.

There is no option to skip host-key verification. `ALLOW_INSECURE_TRANSPORT` does not affect SFTP host-key verification; it only governs plain HTTP for HTTP-based providers.

## Validation rules

The CLI validates the document before creating storage clients:

- `version` must be `1`.
- `targets` must be non-empty and contain exactly one `primary`.
- Target names must be unique.
- The effective destination must be unique.
- `provider` must be `s3`, `gcs`, `azure`, or `sftp`.
- Provider-specific fields must belong to the selected provider; unknown fields are rejected.
- S3 and GCS endpoints must be origin URLs. Azure `blob_endpoint` is a service URL and may include a path. All HTTP endpoints must use HTTPS unless insecure transport is explicitly allowed. SFTP uses `host` and `port`; its `Endpoint()` value is diagnostic and is not an HTTP endpoint.
- Prefixes must not contain backslashes or `..` segments.
- GCS targets must set exactly one credential mode and pass the credential checks above.
- Azure targets must use a valid account and container name and set exactly one credential mode. An `account_key` must be valid base64, and a `sas_token` must not contain `://`.
- SFTP targets must use a valid host, port, SSH user, and base path, set exactly one authentication mode and exactly one host-key mode, and pass the sensitive-file checks. `host_key` must be a plain public key, not a certificate, and `known_hosts` must not contain `@cert-authority`.

Errors name the offending field without printing credentials, credential-file paths, or JSON documents.

## Mixed providers

Each target selects its own adapter. A run can combine S3, GCS, Azure, and SFTP in any primary and replica arrangement. Replication copies data objects first and the manifest last, so a partially copied run is not treated as complete.

```json
{
  "version": 1,
  "targets": [
    {
      "name": "primary",
      "role": "primary",
      "provider": "s3",
      "bucket": "backups",
      "region": "us-east-1",
      "endpoint": "",
      "prefix": "prod/app",
      "force_path_style": false,
      "access_key_id": "<access-key-id>",
      "secret_access_key": "<secret-access-key>"
    },
    {
      "name": "gcs-replica",
      "role": "replica",
      "provider": "gcs",
      "bucket": "backups-replica",
      "prefix": "prod/app",
      "credentials_adc": true
    },
    {
      "name": "azure-replica",
      "role": "replica",
      "provider": "azure",
      "account_name": "myaccount",
      "container": "backups-replica",
      "prefix": "prod/app",
      "default_credential": true
    },
    {
      "name": "sftp-replica",
      "role": "replica",
      "provider": "sftp",
      "host": "backup.example.com",
      "user": "backup",
      "base_path": "/srv/postgres-backups",
      "prefix": "prod/app",
      "private_key_file": "/run/secrets/sftp_key",
      "known_hosts": "/run/secrets/known_hosts"
    }
  ]
}
```

## Security

- Treat `STORAGE_TARGETS` as a secret when it contains access keys, inline service account JSON, SFTP passwords, or inline private keys. Do not commit it, paste it into issues, or pass it on the command line.
- Scope credentials to the bucket, container, base path, or prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Protect credential and key files with mode `0600` and mount them read-only where possible.
- Prefer `credentials_adc` on GCP or `credentials_file` elsewhere. `credentials_json` is a long-lived key stored in an environment variable.
- For SFTP, prefer a mounted `private_key_file` over a password or inline key, use a dedicated SSH account, and pin the server host key with `known_hosts` or `host_key`. Host certificate authorities (`@cert-authority`) are not accepted.
- `base_path` is not a sandbox; server-side permissions must prevent untrusted writers from modifying the backup tree.
- Client-side encryption remains mandatory. Provider-side encryption is defense in depth and does not replace it.

See [storage providers](providers/README.md) for the validation matrix, provider limitations, and security warnings. See [adding a storage provider](guides/adding-storage-provider.md) when extending the schema.
