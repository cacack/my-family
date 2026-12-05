# AGENTS.md

Entry point for AI coding agents (Codex, Cursor, GitHub Copilot, Gemini CLI, Windsurf and others
that read `AGENTS.md`). The rules live in the docs below; this file only points to them, so read
the linked doc before acting on its topic.

My Family is self-hosted genealogy software: a Go backend (event sourcing with CQRS, PostgreSQL or
SQLite) and an embedded Svelte 5 frontend.

## Read first

- [CONTRIBUTING.md](./CONTRIBUTING.md): setup, build and test commands, git hooks, and the checks
  that block a merge.
- [CLAUDE.md](./CLAUDE.md): written for Claude Code, but its build commands, architecture map,
  generated-code rules and gotchas apply to any agent.
- [docs/CONVENTIONS.md](./docs/CONVENTIONS.md): the canonical code, commit and branch conventions.

## Before changing code

- [docs/ARCHITECTURAL-INVARIANTS.md](./docs/ARCHITECTURAL-INVARIANTS.md): rules that must always
  hold (append-only events, both databases in step, projection coverage).
- [docs/INTEGRATION-MATRIX.md](./docs/INTEGRATION-MATRIX.md): what a new feature or entity must
  integrate with.
- [docs/TESTING-STRATEGY.md](./docs/TESTING-STRATEGY.md): test tiers and the dual-database pattern.

## Before opening a PR

- Check your diff against [docs/REVIEW.md](./docs/REVIEW.md), the bug classes reviews of this repo
  keep finding. CodeRabbit reviews every PR against the same list.
- Run `make lint`, `make test` and `make check-coverage` (85% per package).
