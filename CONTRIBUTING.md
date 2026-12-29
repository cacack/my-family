# Contributing to My Family

Thank you for your interest in contributing to the my-family genealogy platform.

Everyone taking part in this project follows the [Code of Conduct](./CODE_OF_CONDUCT.md).

## Development Setup

See [README.md](./README.md) for prerequisites and quick start.

### Quick Setup

```bash
make setup
```

This installs tools and git hooks:
- `golangci-lint` - Linting
- `go-test-coverage` - Coverage threshold checking
- Pre-commit hook (fast: format, lint, vet, tests)
- Pre-push hook (coverage thresholds)

### Git Hooks

**Pre-commit** (runs on every commit):
- Code formatting (`scripts/gofmt`, the gofmt of the go.mod-pinned toolchain)
- Linting (`golangci-lint`)
- Static analysis (`go vet`)
- Fast test tier (`go test -short ./...`: skips `internal/integration` and PostgreSQL tests)

**Pre-push** (runs before push):
- Full test suite, with coverage thresholds (85% per-package, 75% total)

This split keeps commits fast while catching failures and coverage issues before CI. See
[Test Tiers](docs/TESTING-STRATEGY.md#test-tiers) for what each tier runs and how to mark a slow test.

### Manual Tool Installation

If not using `make setup`, install golangci-lint at the version pinned by `GOLANGCI_LINT_VERSION` in the `Makefile`:

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0
go install github.com/vladopajic/go-test-coverage/v2@latest
ln -sf ../../scripts/pre-commit .git/hooks/pre-commit
ln -sf ../../scripts/pre-push .git/hooks/pre-push
```

## Code Standards

Follow the patterns documented in [docs/CONVENTIONS.md](./docs/CONVENTIONS.md) - this is the **canonical source** for:
- Commit message format and types
- Go code style and naming
- Package organization
- API design patterns
- Testing conventions
- Database patterns
- Branch naming

### Key Points

- Code MUST pass `go vet` and `make fmt` without warnings or changes. Formatting is defined by the gofmt of the Go version on the `toolchain` line of `go.mod` (what CI uses); `make fmt` runs that version even if your host Go is newer
- All exported functions, types, and packages MUST have documentation comments
- Error handling MUST be explicit with wrapped context; never ignore returned errors
- Dependencies MUST be minimal and justified; prefer standard library
- Coverage target: 85% for core packages (enforced by CI)
- Tests MUST be deterministic and not depend on external services

### Performance Requirements

- Single record operations (add, view, edit): <100ms response time
- Bulk imports (1000 records): <10 seconds
- Search operations: <500ms for databases up to 10,000 individuals
- Memory usage: <100MB for typical family trees (<5000 individuals)

### Writing a command

Commands (`internal/command`) are the only way data changes, and every change is an event in an
append-only log ([ADR-001](./docs/adr/001-event-sourcing-cqrs.md)). A stored event cannot be taken
back, so a command must never leave half its work behind:

- **Validate before any write.** Check every input and every referenced record first, and only then
  append. A refused command stores nothing.
- **One append per command.** Pass all of a command's writes, even to several streams, to one
  `executeStreams` call, which stores them in one transaction. Two calls are two transactions, and
  a failure in the second leaves the first stored ([ADR-014](./docs/adr/014-multi-stream-append.md),
  invariant ES-010).
- **Add a failure-injection case.** Every exported `*Handler` method that appends needs an entry in
  `failureCases` in `internal/command/failure_injection_test.go`; one that never appends goes in
  `nonAppendingMethods`. The suite fails each append in turn and checks the log and read model are
  unchanged (except at the points listed in `knownPartialWrites`, e.g. `MergeBranch` keeping its first append), and `TestFailureInjection_CoversEveryCommand` fails until a new method is listed.
- **Schema changes go to both databases.** A read-model or store change is made in both
  `internal/repository/sqlite` and `internal/repository/postgres` and runs through the shared test
  suites against both (see [Migrations](./docs/CONVENTIONS.md#migrations) and
  [Dual-Database Testing](./docs/TESTING-STRATEGY.md#dual-database-testing-pattern)). PostgreSQL
  tests need Docker locally; CI always runs them.

## Feature Development Workflow

When implementing a feature from [GitHub Issues](https://github.com/cacack/my-family/issues)
(how issues are grouped and scheduled is in [PLANNING.md](./docs/PLANNING.md)):

### 1. Create Feature Branch

```bash
git checkout main
git pull origin main
git checkout -b feat/NNN-feature-name
```

### 2. Implement and Test

```bash
make build              # Build
make test               # Run all tests (Go + frontend unit/component)
make check-coverage     # Verify coverage thresholds
make lint               # Lint
```

Browser end-to-end tests are opt-in and not part of `make test`:

```bash
cd web && npx playwright install chromium   # one-time, downloads the browser
make test-e2e                               # builds the binary, then drives it with Playwright
```

On Linux use `npx playwright install --with-deps chromium` — without the system libraries that
flag installs, the browser downloads fine and then fails to launch with an opaque missing-`.so`
error. CI uses `--with-deps` for this reason.

If a local run shows stale data (a branch you already merged, say), check for a leftover server on
port 8181: Playwright reuses an existing one locally rather than booting a clean binary.

The specs that need sign-in (`sign-in.spec.ts`, `sign-out-redraw.spec.ts`, `branch-visitor.spec.ts`
and the signed-in block of `layout.spec.ts`) each start an accounts-mode server of their own (`web/e2e/accounts-server.ts`) on port
8182 (`E2E_ACCOUNTS_PORT`, default `E2E_PORT + 1`) and fail at once if something already listens there.

`make run` persists to `./myfamily.db` (gitignored, along with its `-wal`/`-shm` sidecars): data
survives restarts. Delete the file for a clean slate, set `SQLITE_PATH` to use another file, or run
`DEMO_MODE=true make run` for a throwaway in-memory sample tree. The E2E suite never touches it — it
boots the binary on a fresh temporary database each run.

When adding a new nav page, extend the demo seeder (`internal/demo/seeder.go`) so the page renders
non-empty under `DEMO_MODE`, and assert it in `internal/demo/seeder_test.go`.

PostgreSQL integration tests need Docker. Without it they skip rather than fail, so `make test`
still passes — but two backends get exercised instead of three. CI runs with Docker available.

### 3. Commit and Push

```bash
git add .
git commit -m "feat(scope): description"
git push -u origin feat/NNN-feature-name
```

### 4. Create Pull Request

```bash
gh pr create
```

**PR titles** use descriptive format (NOT conventional commits) to avoid duplicate changelog entries. See [CONVENTIONS.md](./docs/CONVENTIONS.md#commit-messages) for details.

The [PR template](./.github/pull_request_template.md) asks for the linked issue, what changed and
how it was tested.

#### Checks that block a merge

The `main` ruleset requires these status checks to pass:

- **CI Success**: passes only when every job it depends on in `.github/workflows/ci.yml` passes:
  backend tests and coverage thresholds, Go integration, release SQLite build,
  lint, frontend, E2E, security, integration, Docker smoke test and dependency review.
- **security**: the security scans in `ci.yml` (govulncheck, npm audit, gosec, gitleaks, Trivy);
  it is also part of CI Success.
- **codecov/patch**: at least 65% of the changed lines under `internal/` are covered (75% target,
  10-point threshold; see `codecov.yml`).
- **PR Title Check**: the PR title is descriptive, not a conventional commit
  (`.github/workflows/pr-title.yml`).
- **GitGuardian Security Checks**: secret scanning.

If the PR title check fails, rename the PR; the check runs again on its own (re-running the old
job reuses the old title). If `codecov/patch` never reports, the Codecov upload in
the backend job failed (it does not fail the job); re-run the backend job.

Every review thread must also be resolved. Codecov project coverage and CodeQL report on the PR
but do not block a merge. Update this list when the ruleset changes.

CodeRabbit reviews a PR once, when it opens or leaves draft, and not again on later pushes. When
it requests changes, push your fixes, then comment `@coderabbitai review` once to have it check
them; its "changes requested" review blocks the merge until it does.

To catch those findings before the PR, check your diff against the
[review checklist](docs/REVIEW.md), the bug classes reviews of this repo keep finding. When
CodeRabbit finds something the checklist would have missed, add a check for it in the same PR.

### 5. Answer the Acceptance Criteria

Issues state acceptance criteria as a `- [ ]` task list under `## Acceptance Criteria` (the issue
forms render this as `### Acceptance Criteria`). Before the issue closes, post a comment answering
each criterion by position: met (link the PR or test), deferred to #N, or not met.

## AI-assisted contributions

AI coding tools are welcome; most of this project was built with them. Agents working in the repo
read [AGENTS.md](./AGENTS.md). The ground rules, modeled on
[Fedora's](https://docs.fedoraproject.org/en-US/council/policy/ai-contribution-policy/) and
[LLVM's](https://llvm.org/docs/AIToolPolicy.html) policies:

- **You own what you submit.** Read and understand every line before you open a PR, and be able to
  explain it in review. "The tool wrote it" is not an answer to a review comment.
- **Attribute the tool.** A commit with substantial AI-written content carries a trailer naming the
  tool and model, such as `Assisted-by: Claude Code (Claude Opus)`. A tool's own `Co-Authored-By:`
  trailer, which Claude Code adds, counts. Name the tools in the PR description too. Attribution is
  not a judgment: it tells reviewers what they are looking at, and shows which kinds of mistakes
  slip past our checks.
- **Same gates as everyone.** AI-assisted changes go through the same hooks, CI, security scans,
  CodeRabbit review and [review checklist](docs/REVIEW.md) as any other change. Never bypass a
  hook or a check, and never resolve a review thread you haven't addressed. This holds for agents
  acting on your behalf too.
- **A human answers for every PR.** An agent that opens PRs by itself needs a person who reviews
  its work before marking the PR ready and who answers its review comments.
- **Keep secrets and private data out of prompts.** Don't give a hosted tool credentials, `.env`
  files, or family data you don't have the right to share.
- **Respect the license.** The project is AGPL-3.0. Don't submit generated code you have reason to
  believe copies code under an incompatible license.

## Architecture Decision Records

For project-wide architectural decisions, use the template in [docs/adr/TEMPLATE.md](./docs/adr/TEMPLATE.md).

Existing decisions are documented in [docs/adr/](./docs/adr/).

## Linked Library: gedcom-go

This project uses `github.com/cacack/gedcom-go`. When making changes:

1. Keep changes atomic (one logical unit per commit)
2. Add tests in the gedcom-go repo
3. Run tests in both repos: `go test ./...`
4. Commit separately with descriptive messages
5. Document which my-family feature required the change

## Questions?

Open an issue or discussion on GitHub.
