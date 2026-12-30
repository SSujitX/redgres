# ADR-023: The passwords of Redis users are saved and can be shown again

Status: Accepted
Date: 2026-12-25
Changes: REDIS-007 (the password of a Redis ACL user was shown only once)

## Context

Redgres showed the password of a Redis ACL user when it was created and when it was rotated, and kept nothing. Redis keeps only its SHA-256. The page of a PostgreSQL database shows the connection URLs at any time, because the password lies encrypted in the vault ([ADR-004](ADR-004-fernet-vault-compatibility.md)). The owner asked for the same for Redis.

A URL that cannot be looked up again has its price. Whoever needs it a second time has kept the password somewhere, often in a worse place, or rotates it, and that stops an application that works.

The owner, who would see the password, reads and changes every key in the console already ([ADR-015](ADR-015-data-changes-from-the-console.md)).

## Decision

1. **Create and rotate save the new password in the vault**, `database_console_vault`, with the same key and in the same format as the passwords of project roles. It has a table of its own, `public.redis_credentials` (`username`, `encrypted_password`, `updated_at`), because a Redis user and a role can have the same name. The installer makes the table. A vault from 1.3 gets it with the first saved password. The vault itself is still never made by a request.
2. **Redis is changed first, the vault after.** Saving takes 5 seconds at most and goes on when the browser went away. When it fails, the new user or the new password stays, and the answer says `one_time: true`: the password is shown this once, as before. The same holds without a vault, as in an installation of the application alone. So Redis users never need PostgreSQL.
3. **The page of a user shows the URL with stars for the password.** `GET /api/v1/redis/users/{username}/connection` also says whether a password is saved and from where the URL works. It decrypts nothing.
4. **Showing the password is an action of its own**, `POST /api/v1/redis/users/{username}/connection/reveal`, with the capability `redis.credentials`, CSRF and `no-store`. The audit event `redis.user.reveal` is written first; when it cannot be written, there is no password. **Copy** on the page asks the same route, so it is recorded as well.
5. **Only a password that works is shown.** Somebody can change it with `redis-cli`, and an old backup can bring back an older one. Redgres compares the SHA-256 of the saved password with the hashes that Redis has. When none fits, the answer says that Redgres has no password for this user that works.
6. **Deleting a user deletes its saved password.** When the vault is away at that moment, the row stays behind and is never shown: Redis does not know the user, or a new one of that name has another password.
7. **Users from before 1.4 have no saved password**, and nobody can get it back from the SHA-256. Their page says so. **Rotate** makes a new one and saves it; the old one stops working.
8. **What stays as it was.** Redis answers on the server only, so a program on another computer needs an SSH tunnel ([ADR-019](ADR-019-database-access-from-other-computers.md), point 8). Protected users have neither a URL nor a password here. The control state holds no password of a project ([ADR-005](ADR-005-sqlite-control-plane.md)).

## Consequences

- **The vault is worth more to a thief.** Before, whoever got the vault and its key had the passwords of the project roles and none of Redis. Now they also have those of the Redis users that Redgres made or rotated. The vault is in the backups, encrypted; the key is not in them. A backup file that the owner downloads holds both, locked with a password ([ADR-025](ADR-025-backups-to-take-away-and-bring-back.md)).
- Whoever takes over the web process gains little: it can read the vault with its key, but it also holds the administrator password of Redis, as before.
- When the vault and its key are exposed, the Redis users have to be rotated too, not only the project roles.
- An API key with `redis.credentials` could only rotate, and the application noticed that. Now it can also read a saved password, and only the audit log shows it. This holds for keys that were made before the upgrade as well.
- When a rotation could not be saved, the vault keeps the password from before. The connection route still calls it `present`, because it compares nothing. Reveal refuses it.
- Without the key of the vault no saved password can be shown. The applications go on, and **Rotate** makes a password that is shown once.
- An older release does not know the table and leaves it alone. When it rotates a user after a rollback, the saved password no longer fits, and point 5 keeps it from being shown after the next upgrade.

## Alternatives

- **Only the hash, as before.** There is nothing to steal. But the owner gets the URL again only by stopping the application, and otherwise keeps the password where Redgres cannot protect it.
- **SQLite.** It would work without PostgreSQL. But the control state never holds a credential of a project (ADR-005), and a second store of passwords would need its own rules for key, backup and restore.
- **The same table with a column for the kind.** The primary key of `project_credentials` is the name of the role, so it would have to change, in a table whose format ADR-004 keeps for the older console.
- **Signing in to Redis with the saved password to see whether it works.** Redis refuses that for a user who is turned off, although the password is right, and writes the refused attempt into its `ACL LOG`.

## Addition of 2026-12-30: a change that is cut off

Points 2 and 5 stay as they are, and are tested now by killing the console at every message of a rotation and at random moments. Two servers cannot change in one transaction, as the password of a role and its saved copy do since the same day ([ADR-004](ADR-004-fernet-vault-compatibility.md)). So a console that dies after Redis took the new password and before the vault had it leaves a user whose password nobody knows. Reveal never shows the old one: it answers that Redgres has no password for this user that works, and **Rotate** makes a new one. The application has to get a new URL after a rotation in any case.

An answer of Redis can get lost as well, after Redis took the new password. Redgres then looks for the hash of the new password in the rules of that user and goes on when it is there. When it is not, or Redis does not answer that either, the page says that the password may have been changed.

**Not chosen: a pending record** with the new password, written first. It would save this one extra rotation, and needs a place that earlier versions do not know, a rule for who clears it, and PostgreSQL for a change in Redis, which point 2 does without.

**Not chosen: the vault first.** Then a Redis that refuses or does not answer leaves the vault with a password that never worked, and the one that still works is gone.
