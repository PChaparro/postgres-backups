# Extension guides

The project has no dynamic plugin system. Every encryption algorithm and object store is selected explicitly in `cmd/cli/main.go`, and domain and application code depend only on the contracts in `internal/modules/shared/domain/definitions`.

| Guide | Use when |
| --- | --- |
| [Add an encryption provider](adding-encryption-provider.md) | You need a new algorithm, recipient format, or identity format. |
| [Add a storage provider](adding-storage-provider.md) | You need an object store that is not the current S3-compatible adapter. |

Read [CONTRIBUTING](../../CONTRIBUTING.md#architecture-rules) before changing a boundary. These guides assume the layering rules described there.
