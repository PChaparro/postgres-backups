# Add an encryption provider

Encryption algorithms are explicit adapters. The project has no dynamic plugin system, and domain and application code know only the `Encryptor` and `Decryptor` contracts. Adding an algorithm means adding a stable configuration identifier, an adapter implementation, composition-root wiring, tests, and documentation.

## Before you start

Decide these values before writing code:

- **Algorithm identifier**: a lowercase, stable value such as `x25519` or `ml-kem-768-x25519`. This value is stored in every manifest, so renaming it later breaks old runs. Treat it as permanent.
- **Recipient format**: the public value stored in configuration and used for encryption.
- **Identity format**: the private value used by recovery commands. It must be read from a file, never from an environment variable or command-line argument.
- **Environment variable names**: use the algorithm identifier in uppercase with underscores, for example `X25519_RECIPIENTS` and `X25519_IDENTITY_FILE`.
- **Age-based or not**: the current adapters use age. A different library or format is allowed only if it provides audited streaming encryption; do not implement cryptographic primitives or formats yourself.

Do not change the default algorithm as part of adding an adapter. A default change is a separate decision with a migration and documentation plan.

## Implementation checklist

| Step | Where | What to change |
| --- | --- | --- |
| 1 | `internal/modules/shared/domain/constants/values.go` | Add the `EncryptionAlgorithm` constant and accept it in `ParseEncryptionAlgorithm`. Update the rejection message and tests. |
| 2 | `internal/modules/shared/infrastructure/config/config.go` | Add raw environment fields to `rawConfig`, add cases to `selectRecipients` and `selectIdentityFile`, and keep non-selected variables ignored with a warning. |
| 3 | `internal/modules/shared/infrastructure/implementations/<algorithm>/` | Implement `definitions.Encryptor` and `definitions.Decryptor`. Keep parsing and algorithm-specific validation in this package. |
| 4 | `cmd/cli/main.go` | Select the new adapter in `newEncryptor` and `newDecryptor`. Return a clear error for unknown values; do not fall back to a default. |
| 5 | Command configuration | Confirm each command passes the right `Requirements` flags: backup needs recipients, recovery commands need an identity, and commands that do not decrypt must not require one. |
| 6 | `internal/modules/shared/domain/manifest/manifest.go` | The manifest already stores `encryption`; no schema change is needed unless the new algorithm adds metadata. Do not put algorithm-specific fields in shared code. |
| 7 | Tests | Add adapter tests, CLI wiring tests, and E2E coverage for the new algorithm. |
| 8 | Documentation | Update `docs/commands/README.md`, the affected command pages, `README.md`, and `docs/operations.md` when operational steps change. |

## Configuration rules

The configuration loader is the only place that reads encryption environment variables. Keep these rules:

- The selected algorithm comes from `ENCRYPTION` or the `--encryption` flag; the flag wins.
- Only the variables for the selected algorithm are consumed. Variables for other algorithms are ignored with an explicit warning, so a leftover value cannot silently change behavior.
- A missing value for the selected algorithm is an error. The error names the variable and never prints its value.
- Recipient syntax and identity contents are validated by the adapter, not by the configuration loader. The loader only trims, splits, and checks that a value is present.
- `Requirements.Recipients` and `Requirements.Identity` decide whether a command validates those groups. A command that only reads storage must not fail because an unrelated identity variable is absent.

If the new algorithm uses more than one kind of recipient or identity, keep those names explicit. Do not add a generic `RECIPIENTS` variable that silently accepts every format; mixing algorithms must fail closed.

## Adapter contract

Implement the interfaces in `internal/modules/shared/domain/definitions/encryptor.go` and `decryptor.go`.

| Method | Requirements |
| --- | --- |
| `Encrypt` | Return an `io.WriteCloser` that streams ciphertext to the destination. Do not buffer the entire plaintext. Check the context, the destination, and that `request.Algorithm` matches the adapter. Validate recipients before returning the writer. |
| `Fingerprints` | Return one stable, non-secret fingerprint per recipient, preserving order. The current age adapters use the first 16 lowercase hexadecimal characters of the SHA-256 digest. Never treat a fingerprint as authentication. |
| `ValidateIdentity` | Check that the path is a regular file with mode `0600`. Parse the identity and reject an identity for another algorithm. Return an error that does not include the file contents. |
| `Decrypt` | Authenticate and decrypt the stream into the destination. Check the context and the algorithm. A truncated or tampered stream must return an error; the caller must not treat partially written plaintext as valid. |

Adapters must reject an algorithm they do not implement. The current adapters use a small `requireAlgorithm` helper for this; do not rely on the composition root alone.

If the algorithm is age-based, shared age helpers belong in `internal/modules/shared/infrastructure/implementations/agecommon`. Keep that package algorithm-neutral for age: it may parse recipients and identities for more than one age algorithm, but it must not become the only place where algorithm names are known. Every switch that maps an algorithm to a parser must be updated deliberately.

## Composition-root wiring

`cmd/cli/main.go` is the only place that constructs concrete adapters. Add the new case to both factories:

- `newEncryptor(algorithm)` returns the streaming encryptor.
- `newDecryptor(algorithm)` returns the streaming decryptor.

Do not import the adapter from application or domain code. Do not add a registry or `init`-time registration; explicit switches keep startup ordering and error handling visible.

## Manifest and object names

The manifest records the algorithm name and recipient fingerprints. Keep both stable:

- Old manifests must remain decryptable after a new algorithm is added. Do not remove an adapter while backups created with it are still inside the retention window.
- Object names are algorithm-neutral: `database.dump.enc`, `globals.sql.enc`, and `manifest.json.enc`. Never embed an algorithm name or file extension in object keys. The helpers live in `internal/modules/shared/domain/manifest/object_keys.go`.
- The manifest is the commit marker. Encryption must finish and the ciphertext size and plaintext SHA-256 must be known before the manifest is uploaded.

## Tests

Add tests at three levels:

1. **Adapter tests**: valid and invalid recipients, recipients for another algorithm, private identities passed as recipients, identity file permissions and type, fingerprint stability, round-trip encryption and decryption, and wrong-identity failure.
2. **CLI wiring tests**: the factory selects the right adapter, an unknown value fails before storage I/O, and the command validates the identity before creating a store.
3. **E2E tests**: run the real binary against real PostgreSQL and MinIO with the new algorithm. Cover backup, verify, decrypt, and restore. For age-based algorithms, also verify interoperability with the age CLI in both directions.

Run only the tests that cover the change while iterating, then the relevant package and E2E target before proposing the change.

## Documentation

Update every place that lists algorithms or environment variables:

- `docs/commands/README.md` for shared configuration.
- The `backup`, `verify`, `decrypt`, and `restore` command pages.
- `README.md` for the public feature summary and quick start.
- `docs/operations.md` when key generation, rotation, or recovery steps change.
- `docs/providers/README.md` only if storage behavior is affected; encryption changes usually do not belong there.

## Common mistakes

- Adding an environment variable without adding the matching case to `selectRecipients` or `selectIdentityFile`.
- Letting an unknown algorithm fall back to the default instead of failing closed.
- Parsing recipients in a use case or in domain code.
- Deriving object names from the algorithm.
- Logging an identity path with its contents, or including a recipient string in an error that is later logged without redaction.
- Removing an old adapter before old backups expire.
- Updating only the adapter tests and forgetting the CLI ordering tests.

## Security warnings

- Do not implement cryptographic primitives or formats. Use an established, audited library.
- Never accept a private identity inline, in an environment variable, or in a command-line argument. Read it from a file with mode `0600`.
- Never log recipients, identities, passphrases, or plaintext.
- Reject algorithm mixing instead of trying multiple parsers and accepting the first success.
- Authenticate the complete stream before treating plaintext as valid.
- Keep the private identity out of object storage. Only public recipients belong in configuration and manifests.
