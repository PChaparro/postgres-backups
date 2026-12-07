# Add a storage provider

Object storage is an infrastructure concern. Use cases depend on the `ObjectStore` contract in `internal/modules/shared/domain/definitions/objectstore.go`; only `cmd/cli/main.go` selects a concrete adapter. The `provider` field in `STORAGE_TARGETS` is a configuration-level discriminator, not a domain concept.

## Before you start

Decide these values before writing code:

- **Provider identifier**: a lowercase, stable value such as `s3`. It appears in configuration and errors, so keep it short and permanent.
- **API and client library**: use an established client for the provider. Do not hand-roll signing, retries, or multipart uploads.
- **Addressing and region**: determine whether the provider needs a custom endpoint, path-style addressing, and a signing region.
- **Credential model**: the current adapter supports static access keys only. If the provider needs another model, decide whether to extend the configuration schema or keep the adapter out of scope.
- **Object semantics**: confirm how the provider reports missing objects, lists paginated results, and handles multipart aborts.

## Implementation checklist

| Step | Where | What to change |
| --- | --- | --- |
| 1 | `internal/modules/shared/infrastructure/config/config.go` | Add the `StorageProvider` constant and accept it in `validateTarget`. Keep provider vocabulary in infrastructure config. |
| 2 | `internal/modules/shared/infrastructure/config/config.go` | Add target fields only if they are meaningful to every provider. Provider-specific settings belong in infrastructure, never in domain or application. |
| 3 | `internal/modules/shared/infrastructure/implementations/<provider>/` | Implement `definitions.ObjectStore`. Keep SDK types and provider-specific error mapping inside this package. |
| 4 | `cmd/cli/main.go` | Select the adapter in `newStore`. Return a clear error for an unknown provider; do not fall back to S3. |
| 5 | Commit ordering | Preserve the existing invariant: data objects first, manifest last. Replication copies the manifest last. |
| 6 | Tests | Add contract tests against a real disposable instance and E2E coverage for backup, verify, restore, replicate, reconcile, and retention. |
| 7 | Documentation | Update `docs/commands/README.md`, `docs/providers/README.md`, and `docs/operations.md` when operational behavior changes. |
| 8 | Provider matrix | Record the validation evidence and status in `docs/providers/README.md`. |

## Configuration rules

`StorageTarget` and `StorageProvider` live in `internal/modules/shared/infrastructure/config/config.go`. Keep these rules:

- `STORAGE_TARGETS` is versioned JSON. `version` is required and currently must be `1`. A breaking schema change needs a new version and an explicit rejection path for old documents.
- Exactly one target must have `role: primary`; the rest are replicas. Target names must be unique, and two targets must not resolve to the same provider, endpoint, bucket, and prefix.
- `provider` must be one of the supported values. An unknown provider is a configuration error, not a runtime fallback.
- Required fields are validated before any storage I/O. Constructors must not perform network calls.
- An endpoint, when present, is an origin URL with an `http` or `https` scheme and no path, query, fragment, or user information. Empty means the provider default.
- A prefix must not contain backslashes or `..` segments.
- Errors name the offending field but never print credentials.

Do not add provider-specific fields to `StorageTarget` unless every provider can ignore them safely. A nested provider configuration is acceptable inside infrastructure, but it must not leak into application or domain types.

## Adapter contract

Implement all five methods in `definitions.ObjectStore`.

| Method | Requirements |
| --- | --- |
| `Put` | Stream the body to the provider; do not buffer the entire object. Return the stored size. Check the context and reject an empty key. Abort multipart uploads on failure so incomplete parts do not accumulate. |
| `Get` | Return a body owned by the caller and the reported size, or `-1` when unknown. Check the context and reject an empty key. Map a missing object to `sharedErrors.ErrObjectNotFound`. |
| `Stat` | Report the stored size without downloading the object. Map a missing object to `sharedErrors.ErrObjectNotFound`. |
| `List` | Return objects in ascending lexicographic order, honor `Prefix`, `StartAfter`, `Token`, and `MaxKeys`, and set `NextToken` when more pages exist. Do not return only the first page when the provider paginates. |
| `Delete` | Remove one object. The current S3 adapter treats a missing key as success; match that idempotent behavior unless the contract changes deliberately. |

Additional rules:

- Check `ctx.Err()` before starting an operation and pass the context to every SDK call.
- Wrap errors with the operation and object key, but never with credentials or signed URLs.
- Keep provider-specific error codes inside the adapter. Callers only need `ErrObjectNotFound` and the wrapped cause.
- Constructors perform validation only. They must not list buckets, create buckets, or probe credentials.
- If the provider offers server-side encryption, do not enable it silently. Client-side encryption is the source of truth and must work independently.

## Commit ordering and invariants

The use cases depend on these invariants, regardless of provider:

- A run is committed only when the manifest is uploaded. Data objects must be present before the manifest.
- Replication copies data objects first and the manifest last, so a partially copied run is never mistaken for a complete one.
- Retention only deletes runs that have a manifest and the required data objects in every target.
- Object keys are provider-independent and live in `internal/modules/shared/domain/manifest/object_keys.go`. Do not add provider-specific path segments.
- Listing must include the manifest and data objects with their real sizes; size mismatches are treated as incomplete or corrupt.

## Composition-root wiring

Add the provider to the `newStore` switch in `cmd/cli/main.go`. Keep the wiring explicit:

- `newStore(config.StorageTarget)` returns the adapter for the configured provider.
- Unknown providers return an error before any command starts storage work.
- Do not add a registry, `init`-time registration, or reflection-based plugin loading.

## Tests

Storage is a core dependency; do not mock it in E2E tests.

1. **Contract tests** against a real disposable instance, usually a testcontainer:
   - `Put` then `Get` with exact bytes and size.
   - `Stat` on an existing and a missing key.
   - `List` with prefixes, pagination, `StartAfter`, and `MaxKeys`.
   - `Delete` on an existing key and on a missing key.
   - Context cancellation and an aborted multipart upload.
2. **CLI tests** for provider selection and configuration validation before storage I/O.
3. **E2E tests** with real PostgreSQL and the real provider or a compatible disposable instance: backup, verify, decrypt, restore, replicate, reconcile, and retention.
4. **Staging validation** for a managed provider that cannot run in CI. Record the evidence in the provider matrix.

Run focused tests while iterating, then the relevant package and E2E target before proposing the change.

## Documentation

Update every place that lists providers or target fields:

- `docs/commands/README.md` for `STORAGE_TARGETS` fields and validation.
- `docs/providers/README.md` for the compatibility matrix, configuration notes, and validation evidence.
- `docs/operations.md` when monitoring, repair, retention, or recovery behavior changes.
- `README.md` only when the public feature set changes.

## Common mistakes

- Putting provider-specific fields or SDK types in domain or application code.
- Uploading the manifest before the data objects, which can make an incomplete run look committed.
- Reading only the first page of a listing.
- Treating a missing object as a generic error instead of `ErrObjectNotFound`.
- Logging credentials, signed URLs, or raw provider responses.
- Assuming path-style addressing or a fixed region for every provider.
- Requiring an endpoint for a provider that uses its default endpoint.
- Adding a provider value to configuration without adding the adapter and composition-root case.

## Security warnings

- Use credentials scoped to the bucket and prefix. Do not use account-wide or administrative keys.
- Use HTTPS endpoints. Plain HTTP is only acceptable for a disposable local instance.
- Never log credentials, signed URLs, or object contents.
- Never commit credentials, bucket names tied to a private account, or provider configuration with secrets.
- Configure a lifecycle rule to abort incomplete multipart uploads; client-side cleanup is best-effort.
- Treat provider-side encryption and bucket policies as defense in depth, not as replacements for client-side encryption.
