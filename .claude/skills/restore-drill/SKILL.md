---
name: restore-drill
description: Checklist for the monthly backup restore drill. Reads the drill evidence and reports whether the last backup was proven by a restore. Use monthly, or when asked whether backups work. Read-only. Stops before any change.
allowed-tools: Read Bash(git log:*) Bash(gh run list:*) Bash(gh run view:*)
---

# Restore drill check

This skill reads evidence and reports. It does not run the drill. It does not touch the server, R2, Infisical or a database.

Stop and ask the owner before any step that starts a container, downloads a dump, decrypts data or changes a setting.

## Checklist

For each line, report pass, fail or unknown, with the evidence.

1. The nightly backup ran in the last 24 h. Evidence: the Healthchecks.io status that the owner shares.
2. The last run of the `restore-drill` workflow in this repo is less than 35 days old. Evidence: `gh run list --workflow restore-drill.yml`. It calls the reusable drill of the Slipway commit that `.github/workflows/restore-drill.yml` pins.
3. That run succeeded. Evidence: `gh run view <id>`.
4. In the drill log, `pg_restore --single-transaction` finished with no error.
5. In the drill log, the restored database matched the receipt exactly: the `migration=` line and every row count.
6. In the drill log, the dump was younger than 26 hours.
7. The drill pinged its Healthchecks.io check.
8. The newest migration in `business/sdk/migrate/sql/` has the id of the `migration=` line, or is newer only by migrations merged after the dump.
9. `MIGRATIONS_TABLE` is `schema_migrations` and `MIGRATIONS_COLUMN` is `id` in the backup accessory of `config/deploy.yml`.

## Report

Write the checklist as a table:

| Item | Result | Evidence | Checked at (UTC) |

End with one line: `BACKUP PROVEN <date of the dump>` or `BACKUP NOT PROVEN: <reason>`.

If an item fails, say what the owner must do. Do not do it.
