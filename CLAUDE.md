# CLAUDE.md

Claude Code guidance for this repository. The project guidance shared by every AI coding tool lives
in AGENTS.md, imported here:

@AGENTS.md

## Claude Code Specifics

- **Review a milestone before closing it**: run `delivery:milestone-review` on it first (the `deliver-milestone` workflow does this in its wrap-up when given `milestone`). See [PLANNING.md](./docs/PLANNING.md#milestones-rank-and-sprints).
- **Delivery workflows**: `.claude/workflows/deliver-milestone.js` (one PR per issue) and `deliver-milestone-integration.js` (one PR per milestone). Their reviewer agents check diffs against [docs/REVIEW.md](./docs/REVIEW.md).
- **Attribution**: keep the `Co-Authored-By:` trailer Claude Code adds to commits; it satisfies the attribution rule in CONTRIBUTING.md.
