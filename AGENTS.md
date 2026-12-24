# AGENTS.md

Guidance for AI coding agents working in this repository: Codex, Cursor, GitHub Copilot and
other tools that read `AGENTS.md`. Claude Code and Gemini CLI read it through the imports in
[CLAUDE.md](./CLAUDE.md) and [GEMINI.md](./GEMINI.md), which add only tool-specific notes. Human contributors start at
[CONTRIBUTING.md](./CONTRIBUTING.md). Its [AI-assisted contributions](./CONTRIBUTING.md#ai-assisted-contributions)
section sets the ground rules for tool use, including attribution, and applies to every change an
agent makes here.

## Project Overview

Self-hosted genealogy software written in Go. A premier self-hosted genealogy platform combining research rigor (GPS-compliant) with engaging storytelling, powered by a git-inspired workflow.

## Strategic Context

- [Project Ethos](./docs/ETHOS.md) - Vision, principles, and differentiators
- [Roadmap](./docs/ROADMAP.md) - Phased feature plan (Phase 1 = now)
- [GitHub Issues](https://github.com/cacack/my-family/issues) - Planned features and work
- [Planning](./docs/PLANNING.md) - Milestones, Rank and two-week sprints in the Roadmap project
- [Conventions](./docs/CONVENTIONS.md) - **Canonical source** for code patterns, commit types, and standards
- [Architecture Decisions](./docs/adr/) - Key technical decisions with rationale
- [Contributing Guide](./CONTRIBUTING.md) - Development workflow

## Feature Integration

When adding new features, consult these docs to ensure proper integration:

- [Integration Matrix](./docs/INTEGRATION-MATRIX.md) - What features must integrate with (checklists by category), includes **entity status matrix** showing current completion
- [Architectural Invariants](./docs/ARCHITECTURAL-INVARIANTS.md) - Rules that must always hold
- [Testing Strategy](./docs/TESTING-STRATEGY.md) - Cross-feature test scenarios
- [Review Checklist](./docs/REVIEW.md) - Bug classes reviews keep finding; check every diff against it
- [UI Design Guide](./docs/DESIGN.md) - Which nav group, page archetype and interaction pattern a screen uses, and the UX review checklist

**New entity types** require integration across 7 layers (domain, events, commands, projections, read model, API, GEDCOM). Use the 20-item checklist in the Integration Matrix.

## Build & Run

```bash
make help               # Show all available targets
make run                # Run backend server (go run ./cmd/myfamily serve)
make dev-frontend       # Run Svelte dev server with hot reload
make build              # Build all Go packages
make test               # Run all tests (Go + frontend)
make check-coverage     # Verify coverage thresholds (85% per-package)
make lint               # Run golangci-lint
make generate           # Regenerate Go + TypeScript from OpenAPI spec
make setup              # Install tools and git hooks
```

Run specific Go tests: `go test -v ./... -run TestName`

**Important**: When adding new code, always run `make check-coverage` before declaring tests complete. CI enforces 85% per-package coverage.

## Commit Conventions

Use conventional commits. Types and format are defined in [CONVENTIONS.md](./docs/CONVENTIONS.md#commit-messages) (single source of truth). PR titles use descriptive format, not conventional commits, to avoid duplicate changelog entries.

## Architecture

Event sourcing with CQRS-lite for a full audit trail (see [ADR-001](./docs/adr/001-event-sourcing-cqrs.md)):

```
internal/
├── domain/         # Pure domain types (Person, Family, events, enums)
├── command/        # Command handlers (CQRS write side)
├── query/          # Query services (CQRS read side)
├── repository/     # Interfaces (EventStore, ReadModelStore) + shared code
│   ├── postgres/   # PostgreSQL implementation
│   ├── sqlite/     # SQLite implementation
│   └── memory/     # In-memory implementation (tests)
├── api/            # HTTP handlers, OpenAPI spec, generated server code
├── gedcom/         # GEDCOM import/export
├── exporter/       # JSON/CSV export
├── media/          # Thumbnail generation
├── mediafiles/     # Uploads stored as files (MEDIA_DIR)
├── medialibrary/   # The user's own media folder, only read (MEDIA_LIBRARY_DIR)
├── config/         # Configuration
└── web/            # Embedded frontend (embed.go for prod, embed_dev.go for dev)
web/                # Svelte 5 frontend (SvelteKit)
```

Key architectural decisions:
- [Event Sourcing](./docs/adr/001-event-sourcing-cqrs.md) - Full audit trail, future branching support
- [Dual Database](./docs/adr/002-dual-database-strategy.md) - PostgreSQL primary, SQLite fallback
- [Synchronous Projections](./docs/adr/003-synchronous-projections.md) - Immediate consistency for MVP
- [Single Binary](./docs/adr/004-single-binary-deployment.md) - Embedded frontend for easy deployment
- [Research Branch Data Model](./docs/adr/005-research-branch-data-model.md) - Shared-log/`branch_id`-overlay branches, merge and conflict semantics

## Generated Code

The API layer uses code generation from `internal/api/openapi.yaml`:

- **Go server**: `internal/api/generated.go` - generated by oapi-codegen via `make generate-api`
- **TypeScript types**: `web/src/lib/api/types.generated.ts` - generated via `make generate-types`
- **Config**: `internal/api/oapi-codegen.yaml` controls Go generation

**Never hand-edit generated files.** Change `openapi.yaml` then run `make generate`. Use `make verify-generated` to check if generated code is in sync.

## Active Technologies

- **Backend**: Go 1.25+, Echo (HTTP router), oapi-codegen (OpenAPI), `github.com/cacack/gedcom-go` (GEDCOM processing)
- **Data**: Event store + read model projections (not ORM). PostgreSQL primary, SQLite fallback
- **Frontend**: Svelte 5 + SvelteKit + Vite + D3.js + Tailwind CSS + shadcn-svelte (Vega preset, component CLI: `npx shadcn-svelte@latest add <component>`)

## Linked Library Development

This project uses `github.com/cacack/gedcom-go`. For local development, uncomment the `replace` directive in `go.mod` and point it at your local checkout of gedcom-go.

When changes to gedcom-go are needed:

1. **File upstream first**: If you hit a gedcom-go gap (missing feature, awkward API, bug) and are about to add a workaround in `internal/gedcom/`, file an issue against `cacack/gedcom-go` first — workarounds rot, upstream fixes don't.
2. **Keep changes atomic**: Each gedcom-go enhancement should be a single logical unit
3. **Always add tests**: Any new gedcom-go functionality must include tests in that repo
4. **Run both test suites**: After gedcom-go changes, run `go test ./...` in both repos
5. **Commit separately**: gedcom-go changes should be committed to that repo independently
6. **Document the dependency**: Note what my-family feature required the gedcom-go change

## Gotchas

- **Both database implementations must stay in sync**: When adding read model operations, implement in both `postgres/` and `sqlite/`. Run shared test suites against both.
- **Events are append-only**: Never add Update/Delete methods to EventStore. This is an architectural invariant (ES-002).
- **Run `make generate` after changing `openapi.yaml`**: Both Go server code and TypeScript types must be regenerated. CI will catch drift via `make verify-generated`.
- **Projection handlers must cover all event types**: When adding new events, add corresponding cases in `repository/projection.go` (invariant PR-004).
- **`DecodeEvent()` switch must cover all event types**: When adding new events, add a case in `repository/eventstore.go` (invariant ES-007).
- **Pre-commit hooks run tests**: If commits seem slow, that's the pre-commit hook running `go fmt`, `go vet`, lint, and the `-short` test tier. Pre-push runs the full suite and checks coverage thresholds. Mark new slow tests with `testing.Short()` (see TESTING-STRATEGY.md#test-tiers).

## Before Opening a PR

- Check the diff against the [review checklist](./docs/REVIEW.md), the bug classes reviews of this repo keep finding.
- Run `make lint`, `make test` and `make check-coverage`.
- Attribute the tool in each commit, as [CONTRIBUTING.md](./CONTRIBUTING.md#ai-assisted-contributions) describes.
