# Source baseline

The exact revisions of the two older consoles against which Redgres is compared. Change it only through review.

| System | Local path | Git remote | Commit | Working tree | Recorded at |
|---|---|---|---|---|---|
| PostgreSQL console | `D:\code\github\database-app` | `https://github.com/onelifeproject/database-app` | `1c3e8e2fe77345e6a40955a22a28b7bafe6fc4ad` | Clean when recorded | 2026-08-23 |
| Redis console | `D:\code\github\redis-ui` | No `.git` directory observed during initial review | Establish/import provenance | Runtime artifacts present; source baseline not yet immutable | 2026-08-23 |

Initial inspection notes (2026-08-23):

- `database-app` reported `master...origin/master` with no short-status changes.
- `redis-ui` was not a Git repository at the supplied path and contained `redact.exe`, `redact.db`, `redact.db-wal`, and `redact.db-shm`. These are runtime/build artifacts and must never be imported into Redgres.

Provisional Redis anchor hashes from the inspected folder:

| File | SHA-256 |
|---|---|
| `go.mod` | `0E1E8E4D99651744BA148665B05AE271FF5E86439D9074BA92826BBDDB496FB7` |
| `go.sum` | `478C54A8E3B827AAE1CE8F02C88C2C59EFFACE29D3279BD5701B7A6B3950289B` |
| `cmd/redact/main.go` | `BC1423E0BDAB2D824C03142FC67BCF14145E08CCE9C382B49068E76C943E3C94` |
| `internal/httpapi/server.go` | `85ADDB1296F3D1A6A6815A9B0B142FB02AF96626F4776EF386A7A255DF9E3F45` |
| `internal/redisadmin/presets.go` | `592E75FB475A90DC79231DCE2EB7EEDFFC06651AD5E8210FDB50C5D6823C7929` |

These hashes help detect accidental drift in critical files, but they are not a substitute for importing the complete source with verified authorship, license, and Git history.

No whole file of either console was copied into Redgres. These parts came from them:

- The commands of the preset `cache-read-write` in `internal/redisadmin/presets.go` were written off the file of the same name in `redis-ui` (its hash is above). `internal/redisadmin/acl_test.go` holds the list a second time, to compare. The names of the presets and the rules for the names of users and prefixes follow `redis-ui` too.
- The condition in `internal/postgresadmin/adapter.go` that finds `CONNECT` for everybody is that of `modules/security_ops.py` in `database-app`.

Until 1.6.2 this page said that nothing was copied. On 2026-12-24 `redis-ui` still had no Git history.

Do not claim reproducible source parity until the Redis source has provenance and both baselines are pinned.
