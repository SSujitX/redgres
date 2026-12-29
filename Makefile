# Mirrors .github/workflows/ci.yml. The workflow is authoritative; update both in the same change.
.PHONY: fmt vet test test-race frontend-test frontend-build installer integration-test playwright-test build verify

fmt:
	gofmt -w cmd internal migrations integration

vet:
	go vet ./...

test:
	go test ./...

test-race:
	go test -race ./...

frontend-test:
	cd web && bun install --frozen-lockfile && bun run lint && bun run fmt:check && bun run test

frontend-build:
	cd web && bun install --frozen-lockfile && bun run build

installer:
	bash deploy/tests/run.sh

integration-test:
	go test -count=1 ./integration

playwright-test:
	cd web && bun install --frozen-lockfile && bunx playwright install --with-deps chromium && bun run test:e2e

build: frontend-build
	go build -o redgres ./cmd/redgres

verify: vet test frontend-test frontend-build
	go build -o redgres ./cmd/redgres
