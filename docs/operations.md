# Operations

This guide covers running `postgres-backups` in production: scheduling, monitoring, retention, replica repair, recovery drills, and key management. Command syntax, environment variables, flags, and exit-code definitions live in the [command reference](commands/README.md).

## Deployment model

`postgres-backups` is a one-shot CLI. A scheduler starts it, it exits with a status code, and the scheduler records the result. It does not run a daemon, expose an HTTP endpoint, or keep state between runs. Run it from the container image or from a host that has the PostgreSQL client tools installed.

The PostgreSQL client major must be greater than or equal to the server major. The container image includes client tools for PostgreSQL 16, 17, or 18; build or pull the image for the major that matches your servers.

## Configuration

Configure each run from the environment documented in [Shared configuration](commands/README.md#shared-configuration), [storage targets](storage-targets.md), and [backup](commands/backup.md). Operationally, keep the source role read-only, point the storage targets at one primary and the replicas you need, and inject secrets from the scheduler's secret store. Do not put credentials in the repository, the backup bucket, or command-line arguments.

## Backup schedule

Schedule backups at an interval that satisfies your recovery point objective. A daily backup is a common starting point, but the correct interval depends on how much data you can afford to lose.

```cron
0 3 * * * /usr/local/bin/postgres-backups backup
```

Make the scheduler inject the environment variables and prevent overlapping runs. If the scheduler cannot enforce a single instance, use `flock`:

```cron
0 3 * * * flock -n /run/postgres-backups.lock /usr/local/bin/postgres-backups backup
```

Set `RUN_TIMEOUT` below the scheduler timeout so the CLI can stop before the scheduler kills it. Run only one backup at a time for the same prefix.

## Successful run

On success, `backup` logs a `run_id` and a plaintext `manifest_sha256`. Record both in your inventory. The digest is the provenance anchor for recovery; without it, recovery requires untrusted mode. See [backup](commands/backup.md) for the object layout and commit semantics.

## Monitoring and alerts

Alert on every non-zero exit, on a missing scheduled run, and on a latest successful run that is older than your recovery point objective. See the [backup exit codes](commands/backup.md#exit-codes) for their definitions. Treat exit `3` as degraded redundancy and repair the replicas.

Run [verify](commands/verify.md) on a recent run from a verification host with a private identity and read-only storage credentials. Verification downloads and decrypts every object, so account for egress and CPU. Run it after storage incidents and periodically.

Use JSON logs in production and ship them to your monitoring system. Use text logs for interactive debugging.

## Retention

The retention settings and deletion rules are documented in [Retention](commands/README.md#retention). Operationally, set the window longer than your audit and restore window, keep enough complete runs to cover restore drills, preview deletions with the dry-run setting, and investigate incomplete runs before changing retention policy.

## Replica repair

Use [replicate](commands/replicate.md) to repair one committed run and [reconcile](commands/reconcile.md) to scan and repair recent runs. Use their dry-run modes before repairing, then schedule `reconcile` daily or after a backup reports exit `3`.

## Recovery

Never restore directly to production. Restore into an isolated target, validate it, and only then promote or migrate the data. Use [verify](commands/verify.md), [restore](commands/restore.md), and [decrypt](commands/decrypt.md) for syntax and flags.

1. Find the `run_id` and the trusted `manifest_sha256` in your inventory. If the digest is missing, do not use untrusted mode for a production recovery.
2. Verify the run on a verification host with the private identity and read-only storage credentials.
3. Restore into an empty target database.
4. Validate schema, row counts, roles, extensions, and application reads. Destroy the target when finished.

Use [decrypt](commands/decrypt.md) for partial recovery or to inspect a damaged manifest. Run restore drills on a schedule, not only after an incident. A backup that has never been restored is unproven.

## Key management

The CLI does not generate identities. Use age v1.4 or newer:

```bash
umask 077
age-keygen -o ml-kem-768-x25519-identity.txt
age-keygen -pq=false -o x25519-identity.txt
chmod 600 ml-kem-768-x25519-identity.txt x25519-identity.txt
age-keygen -y ml-kem-768-x25519-identity.txt
age-keygen -y x25519-identity.txt
```

`age-keygen` creates a `ml-kem-768-x25519` (post-quantum hybrid) identity by default in age v1.4; `age-keygen -pq=false` creates an `x25519` (classical) identity. `age-keygen -y` prints the matching public recipient; configure only public recipients on the backup host.

Keep private identities off the backup host and out of the backup bucket. Store at least one recovery identity in a separate offline location. Test that the recovery identity can decrypt and restore a backup.

To rotate, generate a new identity, add its recipient to the corresponding recipient setting, run and verify a new backup, then keep the old identity until every run encrypted to it has expired. The CLI does not re-encrypt existing objects.

If an identity is compromised, rotate immediately and treat every backup encrypted to that recipient as readable by the attacker.

## Troubleshooting

When a run fails, start with the exit code in the relevant command page: [backup](commands/backup.md#exit-codes), [verify](commands/verify.md#exit-codes), [restore](commands/restore.md#exit-codes), [replicate](commands/replicate.md#exit-codes), or [reconcile](commands/reconcile.md#exit-codes). Then check the scheduler environment, PostgreSQL client and server major compatibility, storage reachability and credentials, and free space for temporary files.

Use text logs for a single interactive run when JSON is hard to read. Do not paste logs with secrets into tickets; storage errors are sanitized, but database URLs and identities are still sensitive.

## Operational checklist

- Before the first scheduled run: run `backup` manually, run `verify`, restore into an isolated target, and confirm alert delivery.
- Daily: check the scheduler result and investigate non-zero exits.
- Weekly: run `reconcile` in dry-run mode, confirm replicas are complete, and check retention behavior.
- Monthly or quarterly: run a restore drill and test recovery identity access.
- After storage or credential changes: run `backup`, `verify`, `replicate`, and `reconcile`.
