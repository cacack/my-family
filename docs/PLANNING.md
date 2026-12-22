# Planning

How work is grouped, ordered and scheduled. Card content follows the issue standard (see
[Answer the Acceptance Criteria](../CONTRIBUTING.md#5-answer-the-acceptance-criteria)).

## Milestones, Rank and Sprints

- **Milestone**: what. A themed body of work small enough to finish and release: about five to ten
  issues as a guide, not a rule. A theme that needs more is split into milestones that each deliver
  something on their own. Its description has four parts: **Purpose** (who gains what, and what is
  wrong today), **Scope**, **Done when** (the outcome a reader could check, then the issue list) and
  **Work order**. A theme with an open design question starts with a decision issue (`type:spike`)
  that lists the owner questions; the build issues that wait on it carry the `blocked` label. Every
  open issue belongs to a milestone. **Backlog** holds only untriaged issues; ungroomed future
  features go in **Future Candidates**.
- **Release**: a release is cut when a milestone closes, so a milestone is also the unit of
  delivered value.
- **Milestone review**: a milestone is closed only after `delivery:milestone-review` has run on it
  and its gaps are filed or fixed. The `deliver-milestone` workflow runs the review in its wrap-up
  when the milestone it was given has no open issues left; the owner reads it and closes the
  milestone. A milestone finished any other way gets the review by hand first.
- **Rank**: order. The single-select `Rank` field on the
  [my-family Roadmap project](https://github.com/users/cacack/projects/3) ranks milestones
  (`01 …`, `02 …`). `v1.0 - Production Ready` is a release gate, not a step in the order: the four
  `v1.0: …` milestones that make it up carry a `Gate:` rank and are picked deliberately. A new
  milestone gets a Rank option at its place in the order; pass the existing option ids when
  updating the field so item values are kept. New issues are not added to the project
  automatically: add them and set their milestone's Rank.
- **Sprint**: when. The `Sprint` iteration field on the same project. Sprints run two weeks,
  Monday to Sunday. Sprint 1 was 2026-11-21 to 2026-12-06; Sprint 2 starts 2026-12-07.

## Cadence

**Planning: the Sunday before each sprint.** A scheduled routine opens a `Sprint N planning
brief` issue (label `planning`) that morning. Planning then:

1. Triages Backlog: each issue gets a milestone and Rank, or is closed.
2. Answers the owner questions on the issues about to be picked. An agent cannot start a card that
   is waiting on a decision.
3. Moves unfinished issues to the next sprint, and commits the next slice from the top of Rank,
   active in at most two or three milestones at once. Finishing milestones is what shrinks the
   list.
4. Plans by issue count: the number closed in recent sprints, not points.
5. Checks that every milestone closed since the last planning has its review (see Milestone review above), then
   closes the brief.

The brief issue is the one kind of open issue with no milestone.

**Direction review: every third sprint, before planning.** Engineering (`panels:panel-engineering`)
and product (`panels:panel-product`) reviews alternate, starting with engineering on 2027-01-03.
The product review reads a `CONSTITUTION.md`, which does not exist yet; derive it from
[ETHOS.md](./ETHOS.md) with `panels:constitution` before the first product review (2027-02-14).
Findings go to Backlog, never straight into a running sprint; planning triages them like anything
else. A review that produces more than about ten issues is itself a finding: the milestones are
pointed the wrong way, or the review needs a tighter scope.
