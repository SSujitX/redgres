# ADR-004: Preserve the existing PostgreSQL Fernet vault during migration

Status: Accepted
Date: 2026-08-23

## Context

The Python console stores project passwords as Fernet tokens in `database_console_vault`, with a key derived from `SESSION_SECRET`. Existing application connection URLs depend on these credentials remaining recoverable.

## Decision

Redgres initially reads/writes the exact legacy vault format after Python↔Go and copied-record compatibility tests. The database, table, KDF prefix, SHA-256 derivation, URL-safe base64, Fernet format, and UTF-8 handling remain unchanged. No vault move to SQLite and no algorithm change occur during initial cutover.

## Consequences

- Existing passwords remain revealable without forced rotation.
- The legacy secret remains critical and must be backed up/protected.
- A Go Fernet dependency/implementation requires careful review and known-answer tests.
- Future dedicated keys/envelope versioning require a new ADR and reversible migration.
- PostgreSQL role alteration and vault update are cross-store operations needing explicit compensation/recovery state. Since 1.6.3 they are one transaction, see below.

## Addition of 2026-12-30: one transaction, and a check

**The fault.** Up to 1.6.2 a rotation ran `ALTER ROLE` first and then wrote the vault, on two connections, with three tries. When the console was killed, or the vault stayed away, between the two, PostgreSQL had the new password and the vault the old one. Reveal then showed the old one without a word. A new database and a copy had the same gap at their end, but there the password was missing and not wrong.

**The change.** The vault is a database of the same PostgreSQL, and a role belongs to the whole server. So Redgres now writes the vault row and changes the role in one transaction on the connection to `database_console_vault`. Both change or neither does, whatever stops the console, the connection or PostgreSQL itself, and an older or newer reader of the vault sees the two change at the same moment. A new role, its comment and its first password are made the same way. When the answer to `COMMIT` is lost, `pg_xact_status` tells what became of it.

**What stays.** The table, its columns, the key and the format of the tokens. Nothing is added, so the older console and every earlier version of Redgres read the vault as before, and a rollback needs nothing.

**Not chosen: a pending record.** The new password could be written beside the old one, then set, then declared valid, and compared with the server at the next look. That needs a place that older versions do not know, and it repairs afterwards what the transaction never lets happen.
