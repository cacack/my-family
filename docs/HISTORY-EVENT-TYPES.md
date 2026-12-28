# History Event Types

Every change-log view — global history (`GET /history`), entity history (mainline and
`?branch=`), branch compare and merge review (`GET /branches/{id}/compare`), and snapshot
compare — renders events through **one** table: `historyEventCatalog` in
[`internal/query/history_catalog.go`](../internal/query/history_catalog.go)
([#739](https://github.com/cacack/my-family/issues/739),
[#827](https://github.com/cacack/my-family/issues/827)).

Each event type the event store can hold (the cases of `StoredEvent.DecodeEvent`) is either

- **mapped** to the `entity_type` and `action` its `ChangeEntry` reports, or
- **excluded** because it is not a change to anyone's family tree.

There is no third outcome: no response carries `unknown`. The same table filters the global
history **in the store** (`EventStore.ReadGlobalHistory` excludes the excluded types and every
research branch's own events before `LIMIT`/`OFFSET`), so `total` and `has_more` describe exactly
the set `items` is paged from. The `entity_type` query filter is derived from it too.

**Adding an event type:** add it to `DecodeEvent` (ES-007) *and* to `historyEventCatalog`.
`TestHistoryCatalog_CoversEveryEventType` parses `DecodeEvent`'s switch and fails for any type the
catalog does not classify (or classifies outside the OpenAPI enums);
`TestHistoryCatalog_MapsEveryBranchAwareEventType` fails for any branch-writable type that is not
mapped or not exercised by the every-type compare fixture
(`TestCompareBranch_EveryBranchWritableType`, memory/SQLite/PostgreSQL).

## Mapped

| Event type | `entity_type` | `action` | Entry name | Links to |
|---|---|---|---|---|
| `PersonCreated` / `PersonUpdated` / `PersonDeleted` | `person` | created / updated / deleted | person's name | person page |
| `NameAdded` / `NameUpdated` / `NameRemoved` | `person` | updated | person's name; `changes.name` holds the variant ("Given Surname") before/after | person page |
| `PersonMerged` | `person` | merged | surviving person; `changes.merged_person` and each resolved field | person page |
| `BrickWallSet` / `BrickWallResolved` | `person` | updated | person's name; `changes.brick_wall_note` (set) or `changes.brick_wall_resolved_at` (resolved), new value only (#802) | person page |
| `FamilyCreated` / `FamilyUpdated` / `FamilyDeleted` | `family` | created / updated / deleted | "Partner & Partner" | family page |
| `ChildLinkedToFamily` / `ChildUnlinkedFromFamily` | `family` | updated | family; `changes.children` names the child | family page |
| `SourceCreated` / `SourceUpdated` / `SourceDeleted` | `source` | created / updated / deleted | title | source page |
| `CitationCreated` / `CitationUpdated` / `CitationDeleted` | `citation` | created / updated / deleted | "Source title (Fact)" | its source (`parent_entity_*`) |
| `MediaCreated` / `MediaUpdated` / `MediaDeleted` | `media` | created / updated / deleted | title (else filename) | its owner (`parent_entity_*`) |
| `PersonRestored` / `FamilyRestored` / `SourceRestored` / `CitationRestored` / `NoteRestored` / `MediaRestored` / `MediaTagRestored` / `AssociationRestored` / `LifeEventRestored` / `AttributeRestored` / `EvidenceAnalysisRestored` / `EvidenceConflictRestored` / `ResearchLogRestored` / `ProofSummaryRestored` | as the type's created event | restored: a rollback brought a deleted record back, with every record its delete removed (#1613, [ADR-019 §2](./adr/019-merge-revert.md)) or a media item a person merge dropped (#2077) | as the type's created event | as the type's created event |
| `MediaContentAttached` | `media` | updated | title (else filename); `changes` holds the attached file's `mime_type`, `filename` and `file_size` (#1504). A rollback to before it keeps the attached file and these fields (#1771) | its owner (`parent_entity_*`) |
| `MediaTagCreated` / `MediaTagUpdated` / `MediaTagDeleted` | `media_tag` | created / updated / deleted | "Photo tag: Person" (else "Photo tag: unknown face"); a delete of its photo, the photo's owner or its person reaches the tag without an event (ADR-015 §2) | the tagged person (`parent_entity_*`) |
| `NoteCreated` / `NoteUpdated` / `NoteDeleted` | `note` | created / updated / deleted | text excerpt | — (no note page) |
| `SubmitterCreated` / `SubmitterUpdated` / `SubmitterDeleted` | `submitter` | created / updated / deleted | name | — (no submitter page) |
| `RepositoryCreated` / `RepositoryUpdated` / `RepositoryDeleted` | `repository` | created / updated / deleted | name | repository page |
| `AssociationCreated` / `AssociationUpdated` / `AssociationDeleted` | `association` | created / updated / deleted | "role: Person and Associate" | the person (`parent_entity_*`) |
| `LifeEventCreated` / `LifeEventUpdated` / `LifeEventDeleted` | `life_event` | created / updated / deleted | "Fact, date, place" | its person or family (`parent_entity_*`) |
| `AttributeCreated` / `AttributeUpdated` / `AttributeDeleted` | `attribute` | created / updated / deleted | "Fact: value, date" | its person (`parent_entity_*`) |
| `LDSOrdinanceCreated` / `LDSOrdinanceUpdated` / `LDSOrdinanceDeleted` | `lds_ordinance` | created / updated / deleted | "type, date, temple" | its person or family (`parent_entity_*`) |
| `EvidenceAnalysisCreated` / `EvidenceAnalysisUpdated` / `EvidenceAnalysisDeleted` | `evidence_analysis` | created / updated / deleted | "Fact: conclusion" | analysis page |
| `EvidenceConflictDetected` / `EvidenceConflictResolved` / `EvidenceConflictDeleted` | `evidence_conflict` | created / updated / deleted (only by a merge revert, #842) | "Fact: description" | conflict page |
| `ResearchLogCreated` / `ResearchLogUpdated` / `ResearchLogDeleted` | `research_log` | created / updated / deleted | "search description (repository)" | research log page |
| `ProofSummaryCreated` / `ProofSummaryUpdated` / `ProofSummaryDeleted` | `proof_summary` | created / updated / deleted | "Fact: conclusion" | proof summary page |
| `PlaceUpdated` | `place` | updated (a place has no created event: it exists once a record names it, ADR-009 §2) | display name, else the text the event carries beside the place's key; `changes` holds `name`, `latitude`, `longitude` and `coordinates_origin` (#1735), and `forms` and `external_ids` from a GEDCOM import (#1738) | — (no place page yet) |
| `PlaceAliased` / `PlaceUnaliased` | `place` | updated (on the absorbed place's stream, ADR-009 §3) | the absorbed place, named as for `PlaceUpdated`; `changes.alias_of` holds the recorded spelling of the place it joins (`new_value`) or leaves (`old_value`), and the entry is dropped unless both places are visible (#1736) | — (no place page yet) |
| `PlaceSuggestionDismissed` | `place` | updated (on the stream of the place dismissed, #1741) | the place, named as for `PlaceUpdated`; `changes.not_same_as.new_value` holds the recorded spelling of the place it is not, and the entry is dropped unless both places are visible | — (no place page yet) |
| `HistoricalEventCreated` / `HistoricalEventUpdated` / `HistoricalEventDeleted` | `historical_event` | created / updated / deleted (a user-entered historical event, #1893) | name | — (Historical events page) |
| `BundledHistoricalEventHidden` / `BundledHistoricalEventShown` | `historical_event` | updated (on a stream derived from the bundled event's id, #1893) | the bundled event's name; `changes.hidden` holds whether it is hidden | — (Historical events page) |
| `DuplicateDismissed` / `DuplicateRestored` | `duplicate_pair` | created / deleted (read as "marked not a duplicate" / "restored as a possible duplicate", #1036) | "Person and Person" | Quality page, Not duplicates tab |
| `BranchCreated` / `BranchMerged` / `BranchMergeReverted` / `BranchDeleted` | `branch` | created / merged / reverted (the merge was undone, #842) / deleted (closed and archived) | branch name (registry, else the `BranchCreated` payload); `changes.merge_note` on a merge, `changes.revert_reason` on a revert that gave one, `changes.description` on a creation, `changes.outcome` and `changes.close_reason` on a close (#836; a `BranchDeleted` written before #836 has none) | branch page |

Updates (and merges) carry field-level `changes` with **both** `old_value` and `new_value`. The
old value is derived from the entity's earlier events as the scope sees them (the mainline, or a
branch's overlay view of the stream — `branchVisibleStreamEvents`), read for the whole batch with
one set-based event-store read per side; names of persons, families, sources and citations still
come from the read model in one batched lookup per type (#697). A person a family, association
or child link refers to who is gone from the read model (deleted since) is named from their own
folded stream, read for all such people with one more set-based read per side — never a raw id
while the log still names them. Nothing is read per entry.

## Excluded (not genealogical changes)

| Event type | Why |
|---|---|
| `GedcomImported` | Import audit record; the persons, families and sources it created each have their own events. |
| `SnapshotCreated` / `SnapshotDeleted` | Research-artifact markers (#624): a snapshot names a position in the log, it changes no data. |
| `BranchMergeResumed` | A resume's decision record (#685): part of the merge it finishes, which the history shows once, as `BranchMerged`. Its decisions are on the branch's merge record (`merge_record` in `GET /branches/{id}/compare`). |
| `BranchUpdated` | A research-record edit (#835): the branch's description, hypothesis, subjects, outcome and linked proof summaries describe the research and are shown on the branch itself; it changes no genealogical data. |
| `ImportedValuesBackfilled` | A rebuild backfill (#1251): `myfamily rebuild` logs the place coordinates and EXIDs that an import made before #1225 wrote only to the read model. The import set them; the backfill changes no data. |
| `BrickWallBackfilled` | A rebuild backfill (#802): `myfamily rebuild` logs the brick walls set before #802, when they lived only in the read model. The wall was already set; the backfill changes no data. |
| `MediaThumbnailRegenerated` | Thumbnail upkeep (#2029): `myfamily regenerate-thumbnails` made a photo's thumbnail again from the photo it stores. The photo and what is recorded about it are unchanged. |

These events remain in the append-only log (ES-002) as the audit record; only the change-log
views leave them out. The branch diff's `researchMetadataEventTypes` is either excluded here or
mapped to the `branch` entity type — never to genealogy data
(`TestHistoryCatalog_ExcludesResearchMetadata`).

## Branch lifecycle and merged changes (#832)

The lifecycle of a research branch is **mapped**, as `branch` entries, because the mainline's
change log is where a researcher looks for "when did this research fork off, and when (and why) did
it come back". The events are written on each branch's own scope, so the global history asks the
store to keep them from every branch (`GlobalHistoryQuery.AnyBranchEventTypes`,
`HistoryBranchLifecycleEventTypes`); branch compare and merge review still strip them
(`researchMetadataEventTypes`), since they are not changes to the branch's data. Entity history
never contains them: they live on the branch's own stream.

A merge's **replayed changes** remain their own entries, and each carries `merged_from`: the branch
(id and name), the merge note, when it was merged and when the change was originally made. The
provenance is stamped in the replayed event's envelope metadata (`domain.MergeProvenance`), never
its payload, and the store records the replayed event at the merge's time — so the entry's
`timestamp`, and the global history's `from`/`to` window and ordering, place it when it reached
the mainline, while `merged_from.original_timestamp` keeps when the research was done. Changes
replayed by a merge made before #832 carry no provenance and keep their original time.

## Branch scope

- **Global history** is the mainline's: a research branch's own events are filtered out in the
  store, matching the `MainlineNotice` the history page shows. They appear once a merge replays them.
  The branch lifecycle is the exception (see above).
- **Entity history with `?branch=`**, **branch compare** and **merge review** render a branch's
  events with the same table; names resolve through the branch overlay and old values come from
  the branch's view of each stream.
