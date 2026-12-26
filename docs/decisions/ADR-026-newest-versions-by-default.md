# ADR-026: The newest versions are the default

Status: Accepted
Date: 2026-12-26
Changes: [ADR-008](ADR-008-service-version-policy.md) (the matrix and the defaults)

## Context

ADR-008 gave a fresh installation PostgreSQL 18 and, as the careful choice, Redis 8.2. Newer final versions are out: PostgreSQL 19.0 since 19 November 2026, and Redis 8.12. The makers of Redis end 8.8, the other choice so far, on 29 January 2027.

What a new server starts with stays for years, because Redgres never changes the major version of PostgreSQL on a server. An older start means an earlier move. On 26 December 2026 the owner decided that new servers get the newest versions.

## Decision

1. **The newest final release is the default of a fresh installation.** Today that is PostgreSQL 19 and Redis 8.12. It is the first answer in the menu and what `--yes` takes. There is no second default for development.
2. **Only final releases, and only what this release of Redgres was tested with.** No beta and no release candidate. A version that comes out tomorrow is offered when a release of Redgres brings it, after the tests of [COMPATIBILITY.md](../COMPATIBILITY.md) section 7.
3. **Exact artifacts, never a floating tag.** Redis, pgAdmin and Redis Insight are images with their version and digest. PostgreSQL and PgBouncer are packages of the PostgreSQL project: the newest patch of the chosen major version on that day, written down after the installation.
4. **The older ones stay as a choice:** PostgreSQL 18 and 17, and Redis 8.2, which its makers support until 1 September 2030.
5. **Redis 8.8 is not offered to new servers.** Whoever names it with an option still gets it, with a warning. A server that has it goes on working and gets its patches until then, 29 January 2027.
6. **An update never changes the major version of PostgreSQL or the series of Redis**, neither an update of Redgres nor one of the system. Redgres does not run `pg_upgrade`. The way to a newer PostgreSQL is a new server and the restore of everything, which takes a backup from the same or an older one. There an empty Redis gets the newest series when the file needs it ([ADR-025](ADR-025-backups-to-take-away-and-bring-back.md), point 24).
7. **Patches of Redis come over the page Updates and clean-up**, within the series, with the image that the installed release of Redgres names ([ADR-020](ADR-020-live-stats-and-server-care.md)). It restarts Redis, so it is part of the updates that the owner chooses separately.
8. **`scripts/check-versions.py` compares the pinned versions with what the makers have published**, in every release and once a week. A missing patch stops the release. A new major version or series is a reason to test it, not yet support for it.

## Consequences

- A `.0` release is new. Few people have run PostgreSQL 19 for long, and its first patches will correct faults that nobody knows today.
- Extensions may lag behind. One that is not ready for PostgreSQL 19, such as TimescaleDB on that day, cannot be installed there, and a database that needs it does not come back there from a backup.
- PostgreSQL 19 does not have `standard_conforming_strings = off` any more. A database with it does not come there from a backup until its owner has turned it on. Redgres does not do that by itself: in a trial, a function then gave other values for a stored column, and no test noticed it.
- Whoever wants the calmer choice takes PostgreSQL 18 or Redis 8.2: one key in the menu, or `--postgres 18 --redis 8.2`.
- Only Redis 8.2 has the long support. The makers have not named a day for 8.12, but by their rule it is [six months after the next series comes out](https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/). A server that has it needs a way to the next series then, and Redgres has none so far.
- An upgrade of Redgres alone does not close a hole in Redis. The owner has to install the update of Redis after it. The changelog says so, and the page shows it.
- Three versions of each make nine pairs. Six are tested: every version with two partners, and among them the two defaults together.
- pgAdmin 9.20 is the first here that knows PostgreSQL 19. The new Redis Insight, 3.12.0, is a download of 406 MB instead of 111 MB.

## Rejected alternatives

- **18 and 8.2 stay the default, the newest is a choice**, as ADR-008 had it. The first weeks are calmer, but every new server begins with a PostgreSQL that ends a year earlier, and nothing on the server moves it on.
- **Wait for 19.1.** Whoever wants to wait can take 18.
- **Follow `latest`.** It changes on a day that somebody else chooses, and nobody has tested it with Redgres.
- **Drop Redis 8.2.** It is the only one with long support.
- **Move servers from Redis 8.8 to 8.12 with an update.** There is no way back: 8.12 writes its files in a format that 8.8 cannot read.
