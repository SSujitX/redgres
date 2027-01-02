# Contributing to Redgres

Redgres is currently specification-first. Contributions must preserve the migration safety and security invariants in [AGENTS.md](AGENTS.md).

## Workflow

1. Open an issue describing the problem, affected requirement, risk, and proposed acceptance criteria.
2. Keep each pull request focused. Include tests and documentation with behavior changes.
3. Use Conventional Commit-style subjects (`feat:`, `fix:`, `docs:`, `test:`, `build:`, `chore:`).
4. Never include real infrastructure addresses beyond already documented public hostnames, credentials, certificate material, `.env` files, runtime databases, or backups.
5. Complete the pull-request checklist and provide test output.

## Local checks

GitHub Actions on push/PR runs [`.github/workflows/install.yml`](.github/workflows/install.yml) only: a dry run of the installer and the short tests around it. All tests are in [`.github/workflows/ci.yml`](.github/workflows/ci.yml), which starts by hand (`gh workflow run ci.yml --ref BRANCH`) and before every release. [docs/TESTING.md](docs/TESTING.md) says what each job does.

The `Makefile` still mirrors the full local check set for Unix contributors; this workstation does not have `make`. From the repository root:

```text
go mod verify
gofmt -l cmd internal migrations integration
go vet ./...
go test ./...
go build ./cmd/redgres
bash deploy/tests/run.sh
cd web
bun install --frozen-lockfile
bun run lint
bun run fmt:check
bun run test
bun run build
bunx playwright install --with-deps chromium
bun run test:e2e
```

`bun run build` checks the types first. The version of [Bun](https://bun.com) is in `web/package.json` (`packageManager`), and Node is not needed. `bun run fmt` formats. After an update from a version that npm built, `bun install` and `bun prune` once put `web/node_modules` in order.

`go test -race`, the programs for linux/amd64 and linux/arm64, `govulncheck`, gitleaks, and the tests that need a server run in `ci.yml` only.

## Definition of done

- The implementation maps to an accepted PRD requirement.
- Unit, integration, frontend, security, and build checks required by [docs/TESTING.md](docs/TESTING.md) pass.
- Secret-bearing responses and logs are specifically tested where relevant.
- Migration, backup, and rollback behavior are documented.
- Accessibility and keyboard behavior are tested for UI changes.
- [docs/TRACEABILITY.md](docs/TRACEABILITY.md) links the requirement to code and tests.

Changes to security boundaries, persistence, vault cryptography, deployment topology, domain naming, or destructive-operation rules require an ADR.
