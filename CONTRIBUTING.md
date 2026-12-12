# Contributing to Postgres Backups

Thanks for taking the time to contribute. This guide explains how to propose changes, run the checks, and get your work merged.

## How to contribute

1. **Fork the repository.** Fork `https://github.com/PChaparro/postgres-backups` on GitHub and clone your fork locally.

2. **Keep your fork in sync.** Add the original repository as an `upstream` remote and merge its `main` branch regularly:

   ```bash
   git remote add upstream https://github.com/PChaparro/postgres-backups
   git fetch upstream
   git checkout main
   git merge upstream/main
   ```

3. **Create a branch from `development`.** Do not work directly on `main` or `development`. Name the branch with the same type as your commits, for example `feat/replica-repair` or `fix/manifest-trust`. Include the issue number when one exists, for example `feat/#123-replica-repair`.

4. **Keep commits small and focused.** Prefer several understandable commits over one large one. Each commit should be easy to review and revert on its own.

5. **Follow Conventional Commits.** Write commit messages in English using `type(scope): imperative summary`, for example `feat(backup): commit manifest after data objects`.

6. **Test your changes.** Run the tests that cover your change and make sure they pass. Prefer real dependencies over mocks.

7. **Open a pull request against `development`.** Give it a title in the same Conventional Commits style and fill in [`.github/pull_request_template.md`](.github/pull_request_template.md).

## Review and merge workflow

```mermaid
flowchart TB
    A["Create pull request (you)"] --> B["CI workflow (automated)"]
    B --> C{"CI passes?"}
    C -->|"Yes"| D["Manual review (maintainers)"]
    C -->|"No"| E["Make changes (you)"]
    E --> B
    D --> F{"Approved?"}
    F -->|"Yes"| G["Merge to development"]
    F -->|"No"| H["Make changes (you)"]
    H --> D
    G --> I["Merge to main"]
```

Pull requests land in `development`. Maintainers promote `development` to `main` when preparing a release.

## Architecture rules

Each feature is split into three layers:

1. **Domain**: the core of the feature. It defines entities, rules, errors, and interfaces, and must not import infrastructure packages, AWS, age, `os/exec`, or Cobra.
2. **Application**: use cases that coordinate domain contracts. It may depend on the domain and shared interfaces, but never on concrete implementations.
3. **Infrastructure**: Cobra commands and adapters for external systems such as PostgreSQL, S3, and age.

Put contracts shared by more than one feature in `internal/modules/shared/domain/definitions`, and shared helpers in `internal/modules/shared`. Wire concrete implementations only in `cmd/cli/main.go`, the single composition root. The project does not use a dynamic plugin system; keep wiring explicit.

## Extension guides

Use the [extension guides](docs/guides/README.md) when adding an adapter:

| Change | Guide |
| --- | --- |
| Encryption algorithm | [`docs/guides/adding-encryption-provider.md`](docs/guides/adding-encryption-provider.md) |
| Object storage provider | [`docs/guides/adding-storage-provider.md`](docs/guides/adding-storage-provider.md) |

Storage provider validation status is tracked in [`docs/providers/README.md`](docs/providers/README.md).

Dependencies point inward:

```text
cmd/cli
        │
        ├── shared/infrastructure/cli
        ├── feature/infrastructure/cli
        ├── feature/application/use_cases
        ├── feature/domain
        ├── shared/domain/definitions
        └── shared/infrastructure/implementations
```

## Folder structure

Use this map to decide where a change belongs:

```text
cmd/
  cli/                         # Entry point and composition root
internal/
  modules/
    backup/                    # backup, replicate, reconcile
    verify/                    # verify
    decrypt/                   # decrypt
    restore/                   # restore
    retention/                 # retention policy and execution
    shared/
      domain/
        constants/             # stable enums and limits
        definitions/           # Dumper, Encryptor, Decryptor, ObjectStore, Restorer
        errors/                # cross-cutting sentinel errors
        manifest/              # manifest model and object keys
      application/
        backupobject/          # download, decrypt, validate objects
        manifest/              # authenticate and validate manifests
      infrastructure/
        cli/                   # Cobra root and shared CLI helpers
        config/                # centralized configuration loader
        implementations/       # encryption and storage adapters
      utils/                   # logging, redaction, run IDs, secure files
docs/
  assets/                      # logo and static assets
  commands/                    # one page per CLI command
  guides/                      # extension guides
  providers/                   # storage provider matrix
tests/
  e2e/                         # real E2E suite
```

Keep the tree tidy: do not create empty folders, and add a folder only when it contains code or documentation that is actually used.

## Configuration and flags

All configuration is read in `internal/modules/shared/infrastructure/config`. Precedence is **CLI flags > environment variables > built-in defaults**, and validation happens once in `config.Load` before database or storage I/O.

Do not add a flag for every environment variable. A setting gets a flag only when all of these are true:

- it is **not a secret** (no database URLs, access keys, passwords, or private identities);
- it is a **short scalar** that stays readable in shell history and process listings;
- it makes sense **per invocation**, so an operator can override it without redeploying or editing `.env`;
- the flag has a clear command scope and is consumed by that command.

Keep a setting environment-only when any of these apply:

- it is sensitive, or points to sensitive material, and would leak through `ps`, shell history, or CI logs;
- it is structured or large, such as the `STORAGE_TARGETS` document;
- it bootstraps configuration itself, such as `ENVIRONMENT`, which decides whether `.env` is loaded;
- it is deployment-wide logging or runtime policy that should not change per run;
- the value is tied to another setting that already has a selector, such as the algorithm-specific identity files selected by `ENCRYPTION`.

When adding a flag:

1. Register it only on commands that consume the value.
2. Extend `config.Overrides` and apply it in `applyOverrides`; do not read flags inside the config package.
3. Use `Flags().Changed` so an unset flag leaves the environment value untouched. For booleans, keep explicit `--flag=false` working so it can override an environment `true`.
4. Validate invalid values through the existing config validation and name the setting without printing its value.
5. Update the command page in `docs/commands/` and the shared configuration table.

## Tests

- Use real dependencies wherever possible: testcontainers, a disposable PostgreSQL instance, MinIO, and the real age CLI.
- Do not mock the database, object storage, or encryption in E2E tests.
- Add unit tests only when they protect custom logic, such as configuration validation, recipient checks, object keys, retention decisions, or exit-code mapping.
- Do not test standard library behavior or trivial wrappers.

## Security rules

- Never log secrets. Redact database URLs, passwords, access keys, passphrases, and private identities.
- Never commit credentials, identities, dumps, or manifests with sensitive metadata. Keep `.env*` ignored except `.env.example`.
- Read private identities only from files with mode `0600`; never pass them inline, in command-line arguments, or through logs.
