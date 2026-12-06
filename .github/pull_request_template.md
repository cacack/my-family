<!--
PR title: describe the change in plain words ("Add a relative from the person page"), not a
conventional commit ("feat: ..."). Commits use conventional commits; the title does not, to
avoid duplicate changelog entries. See docs/CONVENTIONS.md#commit-messages.
-->

## Linked issue

Closes #<!-- issue number; use "Refs #N" if this PR delivers only part of it -->

## What changed

<!-- What this PR does and why, in a few sentences. Note anything you left out or did differently from the issue. -->

## How it was tested

- [ ] `make test` passes
- [ ] `make test-e2e` passes (required when the UI changes)
- [ ] `make check-coverage` passes (85% per package, 75% total)
- [ ] New or changed commands have failure-path tests: an entry in `failureCases` in
      `internal/command/failure_injection_test.go` (see
      [Writing a command](https://github.com/cacack/my-family/blob/main/CONTRIBUTING.md#writing-a-command))
- [ ] Schema or read-model changes are made, and tested, in both SQLite and PostgreSQL

<!-- Anything a reviewer should run or look at by hand: -->

## AI assistance

<!-- Tools and models used, if any (e.g. "Claude Code, Claude Opus"), or "None". See
CONTRIBUTING.md#ai-assisted-contributions. -->

## Checklist

- [ ] The PR title is descriptive, not a conventional commit
- [ ] Documentation updated if behavior changed
- [ ] `make lint` passes
- [ ] No commented-out code
