# ADR-019: Reverting a Merge and Restoring Deleted Records

**Status:** Accepted, implemented (#1613, #842, #1614)
**Date:** 2026-12-23
**Decision Makers:** The [#1612](https://github.com/cacack/my-family/issues/1612) design spike
**Related Features:** [#1613](https://github.com/cacack/my-family/issues/1613) (restore a deleted
record), [#842](https://github.com/cacack/my-family/issues/842) (the revert),
[#1614](https://github.com/cacack/my-family/issues/1614) (the page action),
[#1723](https://github.com/cacack/my-family/issues/1723) (rollback may leave a person nameless)

## Context

A merge replays a branch's events onto `main` ([ADR-005](./005-research-branch-data-model.md)
§Merge). History is append-only (ES-002), so undoing it means appending events that cancel the
replayed ones. Facts checked in the code at `6d181f4b`:

- `branchAwareEventTypes` (`internal/command/handler.go`) holds **49** types. The issue counted 46
  at `fb67eb34`; the three `MediaTag*` types came with ADR-015.
- A delete is not one record. `DeletePerson` in the read models also removes the person's names,
  external ids, life events, attributes, associations on either side, media (with their photo tags)
  and GPS artifacts, and leaves every other tag naming them an unknown face. None of that has an
  event. Citations are not cascaded from a person: their rows stay.
- One restore exists already: `MediaRestored` (#2077) carries the item as a `MediaCreated` does,
  rebuilt by replaying its events through the real `Projector` into a memory store
  (`internal/command/media_restore.go`).
- `AppendStreams` ([ADR-014](./014-multi-stream-append.md)) appends to many streams in one
  transaction, each entry with its own branch scope. `MergeBranch` predates it, which is why a merge
  can stop partway.
- **A cleared field is not always cleared.** `ComputeRollbackChanges` writes `nil` for a field that
  was unset at the target version, but most text and date cases in the `*Updated` projections accept
  only a string and ignore `nil`. Verified: set a person's birth place and notes, roll back to
  before, and the command succeeds while the read model keeps both values. A revert built on the
  same events would report success and change nothing.

## Decision Drivers

- Nothing is skipped silently: a record is undone, or the caller is told by name why not.
- A later mainline edit is never overwritten without an explicit decision.
- One pattern per job: reuse `MediaRestored`, `AppendStreams` and the merge's resolution shape.
- Replaying the log rebuilds exactly what the live projection wrote (PR-005).

## Decision in brief

1. A revert works on each record's **net effect**: how it stood before the merge's first event that
   affected it, and after the last. The inverse table maps each event type to what is appended.
2. A deleted record comes back with a new `<Type>Restored` event carrying its whole state. Records
   the delete cascaded away get their own, except names and child links (§2).
3. Merges are identified by claim id, and by payload id for merges older than #832. Both are
   revertible once the merge is complete.
4. A record changed on `main` since the merge is a conflict, decided per record: `revert` or `keep`.
5. The revert and its record, `BranchMergeReverted`, are one append: all or nothing, and only if
   `main` has not moved since the plan was made.
   A merge is reverted at most once, and the branch stays `merged`.
6. The role is `editor`.

## 1. Inverse table

Read the table through the net effect, not event by event. For each record the merge affected, take
its row before and after:

| Before | After | Append |
|--------|-------|--------|
| absent | present | its `*Deleted` event |
| present | absent | its `*Restored` event, with the state before (for a name or a child link, see the table below) |
| both, differing | | an `*Updated` event setting the fields the merge set to their values before |
| absent | absent, or no difference | nothing |

So a record the merge edited and then deleted gets one restore, to its state before the edits, and
one it created and then deleted gets nothing. A record a replayed delete cascaded away is a
"present, absent" record although the merge wrote no event on its stream.

"Earlier value" below means the value `main`'s read model held just before the merge's first event
that set it. A field that was unset is written as `nil`, which the projection of every `*Updated`
type in the table must accept as a clear. #1613 makes it so for all of them, not only the four record
types rollback supports.

Two payloads gain an optional field for this: `NameUpdated` a `gedcom_value`, which a name change drops
today, and `MediaUpdated` a `places` change key.

| Event the merge replayed | Appended to undo it |
|---|---|
| `PersonCreated` | `PersonDeleted` |
| `PersonUpdated` | `PersonUpdated` with the earlier values. If the change renamed the person, also a `NameUpdated` for the primary name, to bring back its `gedcom_value` |
| `PersonDeleted` | `PersonRestored`, and the cascade (§2) |
| `NameAdded` | `NameRemoved` |
| `NameUpdated` | `NameUpdated` with the earlier name |
| `NameRemoved` | `NameAdded` with the same name id and the earlier name |
| `FamilyCreated` | `FamilyDeleted` |
| `FamilyUpdated` | `FamilyUpdated` with the earlier values |
| `FamilyDeleted` | `FamilyRestored`, and the cascade (§2) |
| `ChildLinkedToFamily` | `ChildUnlinkedFromFamily`; if the child was already linked, `ChildLinkedToFamily` with the earlier link |
| `ChildUnlinkedFromFamily` | `ChildLinkedToFamily` with the earlier link (relationship, sequence, phrase, notes, extensions) |
| `LifeEventCreated` | `LifeEventDeleted` |
| `LifeEventUpdated` | `LifeEventUpdated` with the earlier values |
| `LifeEventDeleted` | `LifeEventRestored` |
| `AttributeCreated` | `AttributeDeleted` |
| `AttributeUpdated` | `AttributeUpdated` with the earlier values |
| `AttributeDeleted` | `AttributeRestored` |
| `AssociationCreated` | `AssociationDeleted` |
| `AssociationUpdated` | `AssociationUpdated` with the earlier values |
| `AssociationDeleted` | `AssociationRestored` |
| `SourceCreated` | `SourceDeleted` |
| `SourceUpdated` | `SourceUpdated` with the earlier values |
| `SourceDeleted` | `SourceRestored`, and the cascade (§2) |
| `CitationCreated` | `CitationDeleted` |
| `CitationUpdated` | `CitationUpdated` with the earlier values (an earlier `source_id` moves it back) |
| `CitationDeleted` | `CitationRestored` |
| `NoteCreated` | `NoteDeleted` |
| `NoteUpdated` | `NoteUpdated` with the earlier values |
| `NoteDeleted` | `NoteRestored` |
| `MediaCreated` | `MediaDeleted`, handing its file on as `DeleteMedia` does (#1868) |
| `MediaUpdated` | `MediaUpdated` with the earlier values. Places are set whole with a new `places` change key, as `unplace_fact_id` and `add_places` are one-way. `group_id` is left, as rollback leaves it (#1868) |
| `MediaDeleted` | `MediaRestored`, with the file when no item of its group stores it, and its tags (§2) |
| `MediaTagCreated` | `MediaTagDeleted` |
| `MediaTagUpdated` | `MediaTagUpdated` with the earlier values |
| `MediaTagDeleted` | `MediaTagRestored` |
| `EvidenceAnalysisCreated` | `EvidenceAnalysisDeleted` |
| `EvidenceAnalysisUpdated` | `EvidenceAnalysisUpdated` with the earlier values |
| `EvidenceAnalysisDeleted` | `EvidenceAnalysisRestored` |
| `EvidenceConflictDetected` | `EvidenceConflictDeleted`, a **new** type: nothing deletes one today |
| `EvidenceConflictResolved` | `EvidenceConflictResolved` with the earlier resolution and status (`""` and `open` reopen it) |
| `ResearchLogCreated` | `ResearchLogDeleted` |
| `ResearchLogUpdated` | `ResearchLogUpdated` with the earlier values |
| `ResearchLogDeleted` | `ResearchLogRestored` |
| `ProofSummaryCreated` | `ProofSummaryDeleted` |
| `ProofSummaryUpdated` | `ProofSummaryUpdated` with the earlier values |
| `ProofSummaryDeleted` | `ProofSummaryRestored` |
| `DuplicateDismissed` | `DuplicateRestored` |
| `DuplicateRestored` | `DuplicateDismissed` with the earlier reason |
| `PersonMerged` | **Not revertible.** The whole revert is refused: "This merge combined *merged person* into *survivor*. Combining two people can't be undone yet, so this merge can't be reverted. Nothing was changed." |

A merge also writes `MediaUpdated` events of its own, which move media off life events it deleted
(#2067). They carry the claim id and are undone like any other `MediaUpdated`.

**Why `PersonMerged` is refused.** Its one event makes the projection re-own families, child links,
names, citations, life events, attributes, media, tags and GPS artifacts on other streams, drops the
merged person's associations, and joins notes. Undoing it needs events that change the owner of
records whose owner is fixed at creation today. Reverting the rest around it is refused too: the
other changes may be about the person who is now gone. The refusal covers only merges that replayed
a person merge, and [#2232](https://github.com/cacack/my-family/issues/2232) tracks lifting it.

**Order.** A stream may appear once in an `AppendStreams` call, so everything for one stream is one
entry. Entries, and so projections, run in this order whatever order the merge used:

1. Restores, owners first: persons, sources, families, life events and attributes, citations,
   associations, notes, media, tags, GPS artifacts.
2. Updates, including child links and names. Within a person, `NameRemoved` comes last, once another
   name is primary.
3. Deletes, dependents first: the reverse of 1.

## 2. Restoring a deleted record

**A new event type per record type, embedding its created event**, as `MediaRestored` does:
`PersonRestored`, `FamilyRestored`, `SourceRestored`, `CitationRestored`, `LifeEventRestored`,
`AttributeRestored`, `AssociationRestored`, `NoteRestored`, `MediaTagRestored`,
`EvidenceAnalysisRestored`, `EvidenceConflictRestored`, `ResearchLogRestored` and
`ProofSummaryRestored`. Each is appended to the record's own stream, keeps its id and carries its
whole state just before the delete, so the projection needs nothing but the event. All are
mainline-only, as rollback is, so none joins `branchAwareEventTypes`. `DuplicateRestored` is not one
of them: it removes a dismissal, so no reader may tell a restore by the suffix.

The created payloads hold everything the read models keep, with these additions:

| Event | Also carries |
|---|---|
| `PersonRestored` | the person's names (all fields, `gedcom_value` and the primary mark included) and brick wall |
| `FamilyRestored` | its child links |
| `EvidenceConflictRestored` | its resolution |
| `MediaRestored` | the file and thumbnail, only when no item of its media group stores them |

**A media item takes its group's current title, description and private mark**, not its own from
before the delete, whether it was deleted itself or cascaded away. `takeGroupFields` does this for a
rollback today (#2077). Without it, a copy marked private while the item was gone would be served
again through the restored one. In a revert, "current" means as the revert leaves the group. An item
whose group has none left on `main` keeps its own.

Rejected:

- *A second `*Created` on the same stream.* It projects correctly, but history would say "created"
  twice, folds would keep fields the first create set, and nothing would tell a restore from a
  create.
- *One generic `RecordRestored`.* The history catalog and its SQL filter map an event **type** to an
  entity type (ES-008); one type for all would break the `entity_type` filter.
- *Recording the cascade on the delete event.* It cannot help deletes already in the log.

**Where the state comes from.** `main`'s events are replayed through the real `Projector` into a
memory store, as `restoreScratch` does for media. The projector is the one authority on what a delete
cascades, and person merges move owners in ways no single stream shows. *Now* in §4, and the checks
on it, come from the end of the same replay and not from the live read model, which can lag the log
after a failed projection (#845).

This replays the whole of `main`, where `restoreScratch` replays one item, so its cost is bounded:

- **One replay per request.** The positions at which a state is needed (before each delete, before
  and after the merge's events on a record) are collected first, and each state is copied out as the
  replay passes its position.
- **Time about linear in the log.** The memory store is not there yet: `ListEventsForPerson`, which
  every `PersonCreated` calls, `GetFamiliesForPersons` and `GetPersonName` scan every row, so a replay
  is quadratic. #1613 indexes the lookups the projector makes, and holds it with a benchmark.
- **Memory of one tree without its files.** Events that carry file bytes are read a few at a time and
  the bytes dropped before projecting; the items that need a file read it afterwards. A server runs
  one such replay at a time.

**The cascade.** Every record the delete removed from the read model comes back in the same append,
with its own `*Restored` event. Names and child links have none: names are in `PersonRestored`, and
child links in `FamilyRestored` or as below. A tag the delete turned into an unknown face gets a
`MediaTagUpdated` naming the person again, if it still names no one. A child link a replayed person
delete removed is linked again on the family's stream. Citations of a person's facts need nothing.

**References.** Each is first followed through person merges made on `main` since
(`livePerson`). Then:

- a reference of the record being restored that `main` no longer has (a family's partner or child, a
  source's repository, a citation's source, owner or fact) refuses the restore, naming it;
- a cascaded record that also depends on something gone since (an association whose other person was
  deleted) stays gone, as that later delete would have removed it, and is named in the result.

**Rollback of a deleted record** (#1613) is the restore, followed in the same append by the
`*Updated` event an ordinary rollback to that version appends, if any. Attached records come back as
they were just before the delete, whatever version was asked for: a rollback has never rolled them
back. A person who was merged away is not "deleted": their stream has no delete, and rollback keeps
refusing, naming the survivor.

**Readers.** Every reader that treats `*Deleted` as final must know a restore ends it:

- History: a new action `restored`, which `MediaRestored` takes too (it says `created` today).
- `streamState`, `applyEventToState`: replace the state, as `MediaRestored` does.
- Merge conflict detection (`summarizeStreams`): clears `deleted`, and gives each field `main`'s
  earlier events had asserted the restored record's value, as a revert restores the state before the
  merge's edits. It asserts no other field, so a delete and restore after a branch forked is no
  change. `MediaRestored` is missing there today.
- The merge's own folds, `gpsOutcomeOf` and `citationOutcomeOf`: a restore counts as a create, with
  the subject or source it carries. Otherwise a resume takes restored research for deleted and skips
  the blocker that protects it.
- Restore points: read `main`'s events only (`ReadMainStream`). `GetRestorePoints` mixes in every
  branch's, and a record a merge deleted always has branch events.

## 3. Finding what to undo

An event belongs to the merge when it is on `main`, after the claim, and either

- its metadata names the claim (`MergeProvenance.ClaimID`, #832), or
- its payload id is the id of one of the branch's own events. A replay has always kept it, and
  `isReplayedCopy` and resume already rely on it.

**So merges recorded before #832 are revertible.** The payload id identifies a replayed copy exactly,
and those merges wrote nothing but copies: the merge's own media moves came later, with provenance.

**An incomplete merge is refused** with "finish the merge first", using `MergeCompleteness`, the test
the branch page shows. Undoing half a merge while a resume may still add the rest would need the two
to exclude each other, and finishing it first is always possible. A merge from before #685 recorded
no plan, so it may need one resume to settle what was left out.

A merge with no net effect left to undo is refused: a revert that reverts nothing is not recorded.

## 4. Later edits

Conflicts are judged **by value, per field, and decided per record**. With *before*, *after* (what
the merge left) and *now*:

| Situation on `main` now | Result |
|---|---|
| A field the merge set still holds *after* | undone |
| It already holds *before* | nothing to do |
| It holds anything else | conflict |
| Fields the merge did not set changed | kept; no conflict |
| A record the merge created has changed, or has had records attached since | conflict: undoing deletes it, and what was attached |
| The record was merged into another person since | conflict; only `keep` is offered |
| A record the merge created or edited has been deleted since | nothing to do, listed in the result |
| A record the merge deleted has been restored since | nothing to do, listed in the result |

By value rather than by event, so that editing a field and putting it back is not a conflict, and
two merges can be reverted newest first without a decision at each step. A name, a child link and a
media item's places each count as one field. The owner's profile photo is judged as the owner's: if
another photo was chosen since, restoring the old mark is a conflict.

**The decision** is an entry `{stream_id, resolution, rationale, state}` as in a merge's `resolutions`,
with `revert` or `keep` as the resolution. The rationale is optional and recorded. An id that is not
in the plan, or a resolution the record's conflict does not support, is a 400, as for a merge.
`keep` leaves the record as it is now, all of it. It may also be given for a record without a
conflict, which is how one is left out. Per record rather than per field because that is how a merge
is decided, and a half-undone record is one nobody ever wrote.

**Records attached to a kept one** (#2269). Keeping a record does not keep what the merge added to it.
A kept person's life events, attributes, citations, associations, media, tags, research records and
dismissed duplicate pairs are records of their own, and one without a decision is undone. The plan says which they are: each record
the merge created carries `added_to`, the ids of the plan's records it was added to (the person of a
life event; the source, the owner and the fact of a citation). For a person merged away since, it
names them and who they are now, except that a dismissed pair names only its own two. A family is not added to its members, nor a citation to an analysis
that uses it, so neither is listed under the other. The dialog lists them under a kept record, unticked,
where each one or all of them can be kept too. A `keep` by itself takes nothing along, because the
user may want the person and not the claims. Keeping one may need another record kept, such as the
source of a citation: that is a blocker, as below.

**What it was made against** (#2254). Each conflict carries a `state`: a digest of the record as it is
now, of the records undoing it would delete, and of the profile photo it would replace. An entry
sent back with that `state` holds only while it still matches. If it does not, the revert is a 409
`merge_revert_conflicts` that lists the record with its current values, even one that no longer
conflicts, and nothing is stored. A record sent with a `state` is always listed, so that a decision
made on the second asking is not lost when another record is refused. A `state` per record rather than one `main` position, so that an
edit to another record asks nothing again. Optional: an entry without one holds whatever the record
is now.

**Blockers.** The outcome is then checked as a merge's is, and refused naming both records if it
would leave

- a reference to a record `main` will not have (a mainline family linking a person the merge created,
  a kept citation of a source that is undone, a restore under a missing owner);
- a person their own ancestor (the check `RollbackFamily` makes);
- the items of one media group with different private marks (#1676).

`keep` on the record the merge changed (`stream_id`) is always a way to clear one, or the user removes
the reference first. The other record named may be one the merge did not change, which takes no decision.
The dialog offers `keep` on each blocker's `stream_id`. When the plan's blockers show that keeping those
would leave nothing to revert, it says the merge can't be reverted instead (#2255).

Undoing a name that `main` has made primary since gives the mark back to the last name left that had it.

The nameless-person rule does not apply: like a rollback (#1723), a revert restores recorded history.

## 5. Record and failure

**`BranchMergeReverted`** is appended to the branch's own stream, like the claim it answers. It
carries the claim's id, the user's optional reason, the decisions, the records found already undone,
and the number of records changed. Its projection sets `reverted_at` on the branch registry in all
three stores, so the branch list shows it (`Branch.reverted_at`) without reading the log.
`merge_record` gains `reverted_at`, `reverted_by`, `reverted_by_name` and `revert_reason`, read from
the event. History maps it to the `branch` entity with a new action `reverted`.

Every event the revert adds to `main` is stamped with `EventMetadata.reverts_merge` (branch id and
name, claim id, the `BranchMergeReverted` id and time, the reason). A stamped event is not given the
acting user (`domain.Stamp`), so the revert sets `UserID` itself. `EventMetadata.IsZero` must count
the new field, or a revert with no acting user would store no link.

**All or nothing.** The record and every compensating event go in **one multi-stream append**, the
record first, each entry at the version the plan read. A revert therefore cannot stop partway and
needs no resume. A merge needs one only because its claim and replay are separate appends (#2090).

**The append also requires that `main`'s last event is still the one the plan read.** Entry versions
are not enough: they cover only the streams the revert writes, and a citation, note or link added to
a record is written on another stream. Added between the plan and the append, it would be cascaded
away with no decision. So `AppendStreams` gains an optional expected `main` head, compared in the same
transaction as the writes, or under the same lock in memory. On PostgreSQL that transaction first
takes the lock `EmptyTree` takes on `streams` and `events`, so another server cannot append in
between; on SQLite, whose appends are single-writer, the transaction is an immediate one. This is an
exception to ADR-014's "no lock wider than a stream", for this rare call only: an append that expects
no head is unchanged. The price is that any edit to `main` meanwhile, related or not, makes the
revert stale. A rollback that restores a deleted record (#1613) uses the same check.

One window stays, the one every delete has today: a command that checked a record just before the
revert deleted it, and appends just after.

What can still fail:

| Failure | Outcome |
|---|---|
| `main` moved since the plan | nothing stored; 409 `merge_revert_stale`, try again |
| A decided record changed since its decision | nothing stored; 409 `merge_revert_conflicts`, decide it again (§4) |
| Any other append failure | nothing stored; 500, as for any command |
| Two reverts at once | one wins; the other re-reads the branch's stream and gets 409 `merge_already_reverted` if the revert is there, else `merge_revert_stale` |
| A projection, after the commit | reported and marked as for any command (#845); `myfamily rebuild` repairs it |

**Once only.** A second revert is refused by the `BranchMergeReverted` in the log. The branch stays
`merged`: its status is terminal, its overlay is purged, and re-opening it would show it over a
`main` that has since undone it. So it cannot be merged again, and a resume is refused. To bring
changes back, start a new branch, or roll single records forward. A revert is not a merge, so it
cannot itself be reverted.

**Readers of a merged branch.** `CompareBranch` must leave revert events out of the mainline's
independent changes, as it does the merge's copies. `MergeCompleteness` must report a reverted merge
as complete without looking for missing rows. `BranchMergeReverted` is in the branch's scope, as the
resume's record is, so it joins `researchMetadataEventTypes`, or it would count as one of the
branch's own changes. Both readers of the merge's markers (`internal/query/merge_record.go`,
`internal/command/branch_merge_resume.go`) must know it.

**API.**

- `POST /branches/{id}/merge/revert` takes `reason` and `resolutions`.
- `POST /branches/{id}/merge/revert/precheck` takes the same `resolutions`, writes nothing, and
  returns the plan: the number of records by kind, the records, the conflicts, the blockers and any
  refusal. The confirmation needs that count before anything is sent, and no existing response has
  it: a merge record counts events, not records.
- Each record in the plan has its stream id, kind, name and what happens to it: deleted, restored,
  changed, kept, already undone, or staying gone (§2). So the user sees what will be skipped before
  confirming, and a client has the ids it needs to leave a record out. One the merge created has
  `added_to`, the records it belongs to (§4).
- A successful revert returns the branch, the count and the same list of records.
- Each conflict has the record's stream id, kind and name, a `reason` (`changed`, `attached` or
  `merged_away`) and `supported_resolutions`, as a merge's conflicts have; `merged_away` supports only
  `keep`. `changed` lists the fields' *before*, *after* and *now*, and `attached` the records attached.
- Decisions change the blockers but not which records conflict, so a client need not call the precheck
  again for each choice: the revert itself checks the blockers. Every call costs a replay (§2).

| 409 code | When |
|---|---|
| `branch_not_merged` | the branch is active or closed |
| `merge_incomplete` | finish it with `/merge/resume` first |
| `merge_already_reverted` | also returned by `/merge/resume` |
| `merge_nothing_to_revert` | no change would be made |
| `merge_revert_unsupported` | lists each record and the reason from the inverse table |
| `merge_revert_conflicts` | lists the undecided conflicts, as the precheck does |
| `merge_revert_blocked` | lists the blockers |
| `merge_revert_stale` | `main` moved while the revert was planned |

## 6. Role

**`editor`**, the role a merge needs. Most of a revert is what an editor can already do by hand, one
record at a time: create, edit and delete. Two things are not: bringing a deleted record back under
its old id, with what was attached, and removing an evidence conflict. They are accepted because a
revert reaches only what one merge changed, and an editor could make that merge, deletions included.
It overrides a later edit only where the user says so. Requiring `owner` would let an editor make
the largest change in the app and leave them unable to take it back.

Record rollback stays `owner` ([ADR-007](./007-access-model.md)), and so does restoring a deleted
record through it: it can discard any number of anyone's later edits, back to any version.

## Consequences

### Positive

- A merge without a person merge can be reverted, including records it deleted. The exceptions are the
  missing references (§2), the blockers (§4) and the limits under Negative.
- A deletion becomes recoverable for every record type a merge can delete.
- No partial state exists, so there is no revert-resume to build.

### Negative

- Fifteen new event types: thirteen `*Restored`, `EvidenceConflictDeleted` and `BranchMergeReverted`.
  Each needs `DecodeEvent` (ES-007), the projector (PR-004), the catalog (ES-008) and its
  documentation row.
  - Mitigation: the thirteen embed the created payload and reuse its projection. Person, family and
    evidence conflict then need a further step for what §2 adds: names and brick wall, child links,
    the resolution. Restored names replace the primary name the created projection derives.
- A merge that contains a person merge cannot be reverted.
- A restore or revert, and a precheck, reads all of `main`'s log and holds a second copy of the tree
  in memory while it plans.
- On a busy tree a revert may need a second try, as any edit to `main` makes its plan stale.
- Restored and undone records get new versions and timestamps: `created_at` is the restore's.
- A child of two families has one pedigree edge, from the first family linked (#1848). Unlinking and
  relinking can leave it on the other family.
- An item a branch linked to a second owner keeps its media group id after the link is undone. A
  group of one behaves as no group.

### Neutral

- Other active branches see a revert as ordinary mainline edits, through the live overlay and at
  their own merge.
- The home person setting is outside the event log and is not reverted. Only a replayed person merge
  moves it, and that merge cannot be reverted.

## References

- `internal/command/handler.go` (`branchAwareEventTypes`), `internal/command/media_restore.go`,
  `internal/command/branch_merge_life_event_media.go`, `internal/repository/projection.go`
- [ADR-005](./005-research-branch-data-model.md) §Merge, *merge record and provenance* and *merge
  safety net*; [ADR-014](./014-multi-stream-append.md); [ADR-015](./015-photo-person-tags.md) §2
- [HISTORY-EVENT-TYPES.md](../HISTORY-EVENT-TYPES.md),
  [ARCHITECTURAL-INVARIANTS.md](../ARCHITECTURAL-INVARIANTS.md) (BR-004)
- Mock: [recoverable-merges.html](../mocks/recoverable-merges.html)
