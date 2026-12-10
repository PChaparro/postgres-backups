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
| `provider` | Storage provider: `s3` or `gcs`. | Required. |
| `prefix` | Object key prefix. Empty uses the bucket root. | Optional. Must not contain backslashes or `..` segments. |

Provider-specific fields are decoded against the concrete provider type. An unknown field, or a field that belongs to another provider, is rejected instead of being silently ignored. For example, a `gcs` target with `region` fails, and an `s3` target with `credentials_adc` fails.

Two targets must not resolve to the same effective destination. The destination is the tuple of provider, normalized endpoint, bucket, and normalized prefix. Reusing the same bucket and prefix across different providers is allowed.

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

## Credentials

The `gcs` provider requires exactly one credential mode. `credentials_file` and `credentials_json` never fall back to ADC.

| Mode | Use when | Stored secret |
| --- | --- | --- |
| `credentials_file` | VPS, Docker, Kubernetes, or any host that can mount a file. Recommended outside GCP. | A service account JSON file. |
| `credentials_json` | The platform only injects environment variables, such as Railway, Fly.io, or Heroku. | A long-lived service account key in the environment. |
| `credentials_adc` | GKE with Workload Identity, Cloud Run, GCE, or a local `gcloud auth application-default login`. | No long-lived key on keyless platforms. |

### `credentials_file`

The file must:

- exist and be a regular file;
- be no larger than 1 MiB;
- be readable by the owner;
- not be writable by group or others;
- contain a service account JSON document with `type`, `project_id`, `client_email`, and `private_key`.

Mode `0600` is recommended. A file readable by group or others is accepted with a warning because Docker and Kubernetes secret mounts often use `0444` or `0644`, but that weakens isolation. A file writable by group or others is rejected.

### `credentials_json`

The value is the full service account JSON document, for example:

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

### `credentials_adc`

`credentials_adc: true` tells the Google client to resolve Application Default Credentials. It does not select a specific identity; it follows the standard chain:

1. `GOOGLE_APPLICATION_CREDENTIALS`, if set to a service account JSON file.
2. The local gcloud ADC file, usually `~/.config/gcloud/application_default_credentials.json`; on Windows, `%APPDATA%\gcloud\application_default_credentials.json`.
3. The metadata server, for example `http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token` or `169.254.169.254`.

If none is available, client construction fails before storage I/O. If `GOOGLE_APPLICATION_CREDENTIALS` is set while `credentials_adc` is enabled, the CLI emits a warning because that file takes precedence over the metadata server.

On GKE, prefer Workload Identity: bind a Kubernetes service account to a Google service account with `roles/iam.workloadIdentityUser`, grant the Google service account access to the bucket, and run the job with that Kubernetes service account. No service account key is stored.

### GCS emulator

`STORAGE_EMULATOR_HOST` is supported only for tests. If a GCS target is present and `ENVIRONMENT != test`, the CLI rejects the variable before any storage I/O. The E2E harness uses this path with `fake-gcs-server`.

## Validation rules

The CLI validates the document before creating storage clients:

- `version` must be `1`.
- `targets` must be non-empty and contain exactly one `primary`.
- Target names must be unique.
- The effective destination must be unique.
- `provider` must be `s3` or `gcs`.
- Provider-specific fields must belong to the selected provider; unknown fields are rejected.
- Endpoints must be origin URLs and must use HTTPS unless insecure transport is explicitly allowed.
- Prefixes must not contain backslashes or `..` segments.
- GCS targets must set exactly one credential mode and pass the credential checks above.

Errors name the offending field without printing credentials, credential-file paths, or JSON documents.

## Mixed providers

Each target selects its own adapter. A run can use an S3 primary with a GCS replica, or the reverse. Replication copies data objects first and the manifest last, so a partially copied run is not treated as complete.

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
    }
  ]
}
```

## Security

- Treat `STORAGE_TARGETS` as a secret when it contains access keys or inline service account JSON. Do not commit it, paste it into issues, or pass it on the command line.
- Scope credentials to the bucket and prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Protect credential files with mode `0600` and mount them read-only where possible.
- Prefer `credentials_adc` on GCP or `credentials_file` elsewhere. `credentials_json` is a long-lived key stored in an environment variable.
- Client-side encryption remains mandatory. Provider-side encryption is defense in depth and does not replace it.

See [storage providers](providers/README.md) for the validation matrix, provider limitations, and security warnings. See [adding a storage provider](guides/adding-storage-provider.md) when extending the schema.
