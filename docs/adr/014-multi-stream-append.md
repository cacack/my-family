# ADR-014: One Transaction per Command, Even Across Streams

**Status:** Accepted
**Date:** 2026-12-02
**Decision Makers:** Project maintainer
**Related Features:** [#1956](https://github.com/cacack/my-family/issues/1956) (this decision),
[#1957](https://github.com/cacack/my-family/issues/1957) (the failure-injection suite),
[#1955](https://github.com/cacack/my-family/pull/1955) (the command that exposed the gap)

## Context

`EventStore.Append` writes one stream, and the command handler's `execute` appends and projects
one stream per call. A command that writes several streams therefore made several appends, and a
failure partway left the earlier ones stored. Most commands keep to one stream by putting
everything in one event (`MergePersons` emits a single `PersonMerged`), but nothing enforced it:

- `UpdateMedia` wrote the item, then each other item of its media group (#1478). `RollbackMedia`
  did the same after its rollback.
- `CreateEvidenceAnalysis` and `UpdateEvidenceAnalysis` wrote the analysis, then any new evidence
  conflict it caused.
- `AddRelative` in #1955 saves a new person, then validates and saves the family, so a refused or
  failed family write leaves an orphan person.

Reviewers miss this class of bug. The fix has to make it impossible by construction, not by care.

## Decision Drivers

- A command's events land all together or not at all, whoever writes the next command.
- Optimistic concurrency stays per `(stream, branch)` (ADR-005, BR-005); no lock wider than a
  stream.
- Both SQL backends and the memory store behave the same (DB-001).
- Projections stay synchronous and run only after the commit (ADR-003).

## Considered Options

### Option 1: A rule that a command writes one stream

**Description:** Keep `Append` single-stream and require every command to fit its effects into
one stream's events, enforced by review and a test.

**Pros:**
- No interface change.

**Cons:**
- Some effects really belong to other aggregates: a group of media items, a new evidence
  conflict, a relative and the family that links them. Folding them into one stream means new
  events that project onto several aggregates, which every projection, history view, rollback and
  branch merge would have to learn.
- A rule enforced by review is what failed in #1955.

### Option 2: A multi-stream append

**Description:** Add `EventStore.AppendStreams(ctx, []StreamAppend)`. Every entry is checked and
written in one database transaction (SQLite and PostgreSQL) or under one lock (memory). Each entry
gets exactly `Append`'s optimistic-concurrency check and branch seeding against its stream as it
stood before the call; a conflict on any entry fails the call and stores nothing. `Append` becomes
`AppendStreams` with one entry in every store. The handler's one write path, `executeStreams`,
takes every write of a command, appends them with one `AppendStreams` call, then projects them in
order; `execute` is `executeStreams` for one stream.

**Pros:**
- Each aggregate keeps its own events, so projections, history and merges are unchanged.
- The SQL stores already wrapped `Append` in a transaction; this widens it to the batch.
- A command that needs several streams has one obvious way to write them.

**Cons:**
- A new interface method, so every `EventStore` fake has to implement it.
- A batch that names a stream twice has no well-defined version check. It is refused
  (`ErrDuplicateStreamAppend`); a command puts all of a stream's events in one entry.

## Decision

We chose **Option 2**, a multi-stream append. It closes the bug class by construction while
keeping one aggregate per stream, and it is a small step from the per-append transaction the SQL
stores already had.

Every domain command goes through `executeStreams`, so its appends are one `AppendStreams` call.
The exceptions call `EventStore.Append` directly: `ImportGedcom`, `MergeBranch` and `ResumeMerge`
(below), and the branch and snapshot commands, which each write a single stream. An audit of
command appends must cover both `executeStreams` and the direct `Append` calls.
A command with more than one write passes them in one call; two calls are two transactions.

The commands that wrote more than one stream and how each is handled:

| Command | Handling |
|---------|----------|
| `UpdateMedia` | Moved: the item's update and the group's private marks are one call. |
| `RollbackMedia` | Moved: the rollback and the group's private marks are one call. |
| `UploadMedia` | Added with #1924: a new profile photo and the clearing of the owner's other mark are one call. |
| `LinkMedia`, `DeleteMediaEverywhere` | Added with #1868: the copy and the group recorded on the item it links (which makes two concurrent links of the item conflict; links of two items of one group conflict on the check-only entries below), or the delete of every item of the group, are one call. |
| `DeleteMedia`, `DeletePerson`, `DeleteFamily`, `DeleteSource` | Added with #1868: the delete and the stored file it hands on to a copy linked from another owner are one call. |
| `CreateEvidenceAnalysis`, `UpdateEvidenceAnalysis` | Moved: conflict detection runs before the write and its new conflict is appended with the analysis. Detection itself stays non-critical: a failed detection read writes the analysis without a conflict. A failed append now fails the command. |
| `RollbackPerson`, `RollbackFamily`, `RollbackSource`, `RollbackCitation` of a deleted record | Added with #1613: the record, everything its delete removed and the rolled-back fields are one call, which `ExpectMainHead` refuses if `main` moved since the plan was made ([ADR-019 §2](./019-merge-revert.md)). |
| `RevertMerge` | Added with #842: the record of the revert, on the branch's stream, and every event that undoes the merge are one call, which `ExpectMainHead` refuses if `main` moved since the plan was made ([ADR-019 §5](./019-merge-revert.md)). |
| `PromoteBranchResearchLogs` | Justified: each log is an independent promotion with its own skip reason, and the result reports the logs promoted before a failure. |
| `RegenerateSidewaysThumbnails` | Justified (#2029): each photo's thumbnail stands alone, and running the command again does the rest. |
| `ImportGedcom` | All or nothing since [ADR-018](./018-gedcom-import-write-batching.md) (#2192): the import's store step is one transaction spanning the event store and the read model, with a savepoint per record. A record that fails is rolled back to its savepoint and reported, and the import goes on; an import that is stopped or fails leaves the tree as it was. |
| `MergeBranch`, `ResumeMerge` | Justified for now: the claim and the replay are separate appends by design, with a recorded replay plan that `ResumeMerge` (#685) finishes from. Folding them into one `AppendStreams` call is possible now and is a follow-up. |

### Check-only entries guard what a command relies on (#2047)

Optimistic concurrency protects only the streams a command writes. A media group (#1868) has rules
that span streams: one item stores the file, and each owner has one copy. It has no stream of its
own, and the delete of an owner removes its media without writing to their streams. So a command
could hand the file to an item that another command was removing, and both would succeed.

A `StreamAppend` **without events** is a check-only guard. It stores nothing, but the call fails
with `ErrConcurrencyConflict` unless its stream is at the expected version (0 for a stream with no
events) when the other entries are stored. The check and the writes are one step in every store:

- Memory holds its one lock.
- SQLite takes the database's write lock before the checks when a call has several entries.
- PostgreSQL locks the rows of all the call's streams in id order before the checks when a call has
  several entries or only checks one. Two calls that each write a stream the other checks then queue
  up, so the second conflicts instead of deadlocking. A stream that has never had an event has no
  row to lock, so another server can still start it between the check and the commit; no command
  relies on that case.

A command adds a guard for each stream it relies on but does not write:

| Command | Guards |
|---------|--------|
| `DeletePerson`, `DeleteFamily`, `DeleteSource` | Every media item the delete removes. |
| Those, `DeleteMedia` and `MergePersons`, when they remove an item that stores a group's file | The item that keeps the file (the heir, or another that stores it) and that item's owner. |
| `LinkMedia` | The item's owner, the owner it links to and the other items of its group. |
| `AttachMediaContent` to an item of a group | The item's owner and the other items of its group. |
| `MergePersons` | The families whose child links it reads (#2283). |

The owner is guarded because its delete leaves no mark on the item's stream. A guard can refuse a
command that would have been harmless, such as a link made while the item's owner is being renamed;
the user tries again, as after any version conflict.

The replay of a branch merge has no such guards. It appends one stream at a time, so a link made on
`main` between the merge's check for media files (`collectMediaFileBlockers`) and the replay of an
owner's delete can still leave the new copy without its file.

**Rejected: a stream per media group.** It needs a new event type through every layer (decoding,
projection, history, rollback, branch merge), whose only content would be "something changed". An
item in no group has no such stream either, and the first link of an item races its owner's delete
in the same way.

Out of scope: projection retries and cross-command sagas.

## Consequences

### Positive

- A failed multi-stream command leaves the log and the read model as they were.
- The failure-injection suite (#1957) can assert "nothing new in the log" for every command.
- The memory store no longer stores half an `Append` when an event fails to encode.

### Negative

- Test fakes that intercept a command's append must intercept `AppendStreams`, not `Append`.
  - Mitigation: the store fakes that only read implement it as a no-op; the wrappers that inject
    failures into command appends were moved to it.
- Evidence conflict detection reads before the write, so it sees the analysis's previous state.
  It skips that row by ID, as it did before.

### Neutral

- Projections still run per event after the commit; a projection failure is still recorded as a
  marker for `myfamily rebuild` (#845).

## References

- `internal/repository/eventstore.go` (`StreamAppend`, `AppendStreams`, `CheckStreamAppends`)
- `internal/command/handler.go` (`executeStreams`, `execute`)
- `eventstoretest.RunAppendStreams` and `RunCheckOnlyRace` in `internal/testutil/eventstoretest`, run by
  each store
- [ADR-003](./003-synchronous-projections.md), [ADR-005](./005-research-branch-data-model.md)
