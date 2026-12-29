# Feature Integration Matrix

Quick reference for ensuring new features integrate properly across the my-family architecture.

---

## Quick Reference

**For any new feature, answer these questions:**

1. **Does it change state?** - Needs events, commands, projections
2. **Does it store data?** - Needs PostgreSQL + SQLite implementations
3. **Does it have a UI?** - Needs frontend component
4. **Is it a GEDCOM concept?** - Needs import/export support
5. **Is it searchable?** - Needs search integration
6. **Does it affect quality?** - Needs QualityService updates
7. **Is it user-facing?** - Needs 85% test coverage

---

## Feature Categories

| Category | Examples | Complexity | Integration Scope |
|----------|----------|------------|-------------------|
| **Core Entity** | Person, Family, Source | High | Full stack (all layers) |
| **Supporting Entity** | Citation, Media, Repository | High | Full stack (all layers) |
| **Life Data** | LifeEvent, Attribute | Medium | Event layer up + Person model |
| **Research Tool** | Snapshot, Tag, Branch | Medium | Domain + Events + History |
| **Visualization** | PedigreeChart, Timeline | Low | Frontend + Query service |
| **Analytics** | QualityScore, Statistics | Low | Query + Frontend |
| **Import/Export** | GEDCOM, CSV, JSON | Medium | All entity types |
| **Browse/Search** | Surname index, Place browser | Low | Query + Frontend |

---

## Integration Requirements by Category

### Core/Supporting Entity Checklist (20 items)

New entity types (Person, Family, Source, Citation, Media, Repository) require integration at ALL layers.

#### Domain Layer (4 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 1 | Struct with `ID` (UUID) field | Unique identification | `NewX()` sets UUID |
| 2 | `Version` field for optimistic locking | Concurrent write safety ([ADR-001](./adr/001-event-sourcing-cqrs.md)) | Schema inspection |
| 3 | `GedcomXref` field (if GEDCOM-representable) | Lossless round-trip ([ETHOS](./ETHOS.md): Respect the Data) | Field check |
| 4 | `Validate()` method returning `ValidationError` | Consistent validation | Unit test |

#### Event Layer (4 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 5 | `XCreated`, `XUpdated`, `XDeleted` event types | Event sourcing ([ADR-001](./adr/001-event-sourcing-cqrs.md)) | Event exists |
| 6 | `NewXCreated()` factory using `NewBaseEvent()` | Consistent timestamps | Factory test |
| 7 | Events implement `Event` interface | Type safety | Compile check |
| 8 | Case in `DecodeEvent()` switch, and a row in `historyEventCatalog` (mapped or excluded, see [HISTORY-EVENT-TYPES.md](./HISTORY-EVENT-TYPES.md)) | Event deserialization; every change-log view renders it | Integration test; `TestHistoryCatalog_CoversEveryEventType` |
| 8a | If deleting a person, family or source removes X with it: an `XRestored` event, and X in `internal/command/restore.go` (`removedRecords`, the `read*` functions, `removedFrom` and `restorePlan.build`) | Restoring the owner brings X back; nothing fails if it is left out ([ADR-019](./adr/019-merge-revert.md)) | Add X to the restore tests in `internal/integration/` |
| 8b | If a branch can hold the entity's events: an entry per event type in `mergeInverses`, and its kind in `recordSpecs` (every change key its `*Updated` projection takes, in `fields`) and `revertOrder` (`internal/command`). If it refers to other records, `refsOf` and a listing in `checkLeftBehind`; if a delete removes it with its owner, `keysUnder` | Reverting a merge must know what undoes each event ([ADR-019](./adr/019-merge-revert.md) §1) | `TestMergeInverses_CoverEveryBranchAwareEventType`, `TestRecordSpecs_CoverEveryChangeKey`, `TestRefsOf_CoverEveryReference`; nothing fails if `checkLeftBehind` or `keysUnder` is left out |

#### Command Layer (2 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 9 | `CreateX`, `UpdateX`, `DeleteX` handlers | CQRS write side | Handler tests |
| 10 | Use `execute()` for persistence, or `executeStreams()` with every write in one call when the command writes several streams | One transaction per command ([ADR-014](./adr/014-multi-stream-append.md)) | Code review |

#### Projection Layer (2 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 11 | `projectXCreated/Updated/Deleted` functions | Read model sync ([ADR-003](./adr/003-synchronous-projections.md)) | Projection tests |
| 12 | Case in `Projector.Project()` switch | Event routing | Integration test |

#### Read Model Layer (4 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 13 | `XReadModel` struct with denormalized data | Query optimization | Schema review |
| 14 | Interface: `GetX`, `ListX`, `SaveX`, `DeleteX` | Consistent API | Interface check |
| 15 | PostgreSQL implementation | Primary database ([ADR-002](./adr/002-dual-database-strategy.md)) | Shared test suite |
| 16 | SQLite implementation | Fallback database ([ADR-002](./adr/002-dual-database-strategy.md)) | Shared test suite |

#### API Layer (2 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 17 | OpenAPI spec endpoints, each with its `x-min-role` | API-first architecture; default-deny roles (AC-004) | Spec review; `TestRoles_EveryRouteForEveryRole` |
| 18 | Handler implementation with type conversion | Contract compliance | Handler tests |

#### GEDCOM Integration (2 items)

| # | Requirement | Why | Verify |
|---|-------------|-----|--------|
| 19 | Import parsing (if GEDCOM concept) | No vendor lock-in ([ETHOS](./ETHOS.md): Respect the Data) | Round-trip test |
| 20 | Export generation (if GEDCOM concept) | Data portability | Round-trip test |

---

### Life Data Checklist (LifeEvent, Attribute)

Life data entities are attached to persons, not standalone.

| Layer | Requirement | Why | Verify |
|-------|-------------|-----|--------|
| **Domain** | Struct with `PersonID` reference | Ownership linkage | Schema review |
| **Events** | Events include `PersonID` | Stream grouping | Event structure |
| **Projections** | Update both life data AND person read model | Denormalization | Integration test |
| **GEDCOM** | Parse from person record | GEDCOM structure | Import test |
| **Rest** | Same as Core Entity items 5-18 | Full integration | Checklist |

---

### Research Tool Checklist (Snapshot, Tag, Branch)

Version control features leveraging the event stream.

| Layer | Requirement | Why | Verify |
|-------|-------------|-----|--------|
| **Domain** | Struct representing research milestone | Git-inspired workflow ([ETHOS](./ETHOS.md): Differentiator #2) | Domain model |
| **Events** | Events capture state reference | Full audit trail | Event content |
| **History** | Queryable via HistoryService | Time travel capability | Query test |
| **Note** | Minimal read model, no GEDCOM mapping | N/A for export | - |

---

### Visualization Checklist (Charts, Maps, Timelines)

Frontend-heavy features with backend query support.

| Layer | Requirement | Why | Verify |
|-------|-------------|-----|--------|
| **Query** | Service providing structured data | Data shaping for visualization | Query tests |
| **API** | Endpoint returning visualization data | Frontend consumption | API test |
| **Frontend** | Svelte component (D3/canvas if complex) | User experience | Visual test |
| **Accessibility** | Keyboard nav, screen reader support | a11y ([ETHOS](./ETHOS.md): Success Factor) | a11y audit |

---

### Import/Export Checklist

Cross-cutting concern touching all entity types.

| Layer | Requirement | Why | Verify |
|-------|-------------|-----|--------|
| **All Entities** | Each entity type handled | Completeness | Entity inventory |
| **Round-trip** | Import -> Export produces equivalent data | No data loss ([ETHOS](./ETHOS.md): Respect the Data) | Diff test |
| **Xref Preservation** | GedcomXref fields maintained | GEDCOM compliance | Field check |
| **Error Handling** | Graceful handling of unknown tags | Forward compatibility | Error test |

---

## Entity Status Matrix

Current implementation status for tracking completeness.

| Entity | Domain | Events | Commands | Projections | ReadModel | API | GEDCOM | Branch | Status |
|--------|--------|--------|----------|-------------|-----------|-----|--------|--------|--------|
| Person | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ | Complete |
| PersonName | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ | Complete |
| Family | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ | Complete |
| Source | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| Citation | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| Media | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| Note | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| MediaTag | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| Submitter | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | Complete |
| Association | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| LDSOrdinance | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | Complete |
| LifeEvent | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Complete |
| Attribute | ✅ | ✅ | ⚠️ | ✅ | ✅ | ⚠️ | ✅ | ⚠️ | Partial |
| Repository | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | Complete |
| EvidenceAnalysis | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| EvidenceConflict | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| ResearchLog | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| ProofSummary | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| Snapshot | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| DuplicateDismissal | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | ✅ | Complete |
| Place | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ | N/A | Partial |
| HistoricalEvent | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | N/A | Complete |
| Branch | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | N/A | Complete |

Legend: ✅ Complete | ⚠️ Partial/Needed | ❌ Missing/pending | ⛔ Blocked on a decision | N/A Not applicable

The **Branch** column means "this entity can be written on a research branch"
([ADR-005](./adr/005-research-branch-data-model.md); `?branch=` on the API). Both ❌ and N/A mean
main-only today — the API does not expose `?branch=` on those operations, and an event-sourced write
attempted on a branch scope is rejected with `ErrEventTypeNotBranchAware` (BR-006) — but they mean
it for opposite reasons:

- **❌ = pending.** The entity is destined for branch scoping and simply is not there yet. No row
  is in this state today: Snapshot, the last one, became branch-scoped with
  [#839](https://github.com/cacack/my-family/issues/839) (see its note below). Brick walls are
  pending too, but they are fields of the person's row rather than an entity, so they have no row
  here: [#802](https://github.com/cacack/my-family/issues/802) made them event-sourced
  (`BrickWallSet` / `BrickWallResolved` on the person's stream, decoded, projected onto the
  person's row and shown in its history), and branch-scoping them is follow-up under
  [#676](https://github.com/cacack/my-family/issues/676).
- **⛔ = blocked on a decision.** Branch scoping is neither scheduled nor ruled out, because a prior
  question has to be answered first. Nothing is in this state today. Snapshot left it when
  [#624](https://github.com/cacack/my-family/issues/624) made it event-sourced, and brick walls when
  #802 did the same for them. See
  [ADR-005, "Entities that stay main-only"](./adr/005-research-branch-data-model.md#entities-that-stay-main-only).
- **N/A = decided.** Branch scoping does not apply to the entity. Submitter, Repository and
  LDSOrdinance — along with RepositoryExternalID, which has no row in this matrix — are permanently
  main-only: file-/archive-level metadata and transcribed sacramental records, not claims a research
  hypothesis forks. See
  [ADR-005, "Entities that stay main-only"](./adr/005-research-branch-data-model.md#entities-that-stay-main-only).
  Place facts are main-only by the same decision ([ADR-009 §6](./adr/009-place-data-model.md#6-branches)):
  what a branch forks is a record's place text, and every branch reads main's facts.
  (Branch itself is N/A for the structural reason that a branch cannot live on a branch.)

The column says nothing about branch *reads*: the browse and map aggregates are branch-aware without
being entities of their own — see
[Branch coverage detail](#branch-coverage-detail-669-read--670-write--756-aggregates--757-facts--758-evidence--759-media--760-gps) below.

Notes on partial rows:

- **EvidenceAnalysis / EvidenceConflict / ResearchLog / ProofSummary** (the GPS artifacts): GEDCOM is N/A — GEDCOM has no record for a research analysis, conflict, log or proof argument, so they are neither imported nor exported. Branch ✅ since [#760](https://github.com/cacack/my-family/issues/760). An *evidence* conflict is a genealogical finding (two analyses disagree about a fact); it is unrelated to a branch *merge* conflict.
- **DuplicateDismissal** ([#1036](https://github.com/cacack/my-family/issues/1036)): a suggested duplicate pair marked "not a duplicate". Each pair is its own aggregate, keyed by a name-based id of the two person ids in canonical order (`domain.DuplicatePair.ID`), so either order names the same stream. `DuplicateDismissed` / `DuplicateRestored` are decoded (ES-007), projected into the branch-keyed `duplicate_dismissals` table on all three backends (PR-004), on the BR-006 allowlist, compared by the merge conflict scan, and shown in history as `duplicate_pair` entries. Duplicate detection (`GET /persons/duplicates` and the branch health check) leaves dismissed pairs out; `GET /persons/duplicates/dismissed` lists them and `DELETE /persons/duplicates/{a}/{b}/dismiss` restores one. The Quality page labels the action "Not a duplicate" and lists dismissed pairs under "Not duplicates"; the Compare / Merge page offers it too. GEDCOM is N/A. No cascade: a dismissal naming a deleted or merged-away person simply never matches a detected pair again, and is not listed.
- **Place** ([ADR-009](./adr/009-place-data-model.md), [#1735](https://github.com/cacack/my-family/issues/1735)): a place exists once a record's text names it, so there is no `PlaceCreated` or `PlaceDeleted` (the stated departure from checklist item 5); `PlaceUpdated` on the place's own stream sets its name and coordinate pair, projected to the `places` table on all three stores, decoded (ES-007) and in the history catalog. `PUT /places/{id}` writes it; person, family, life-event and attribute reads add the resolved place beside their own pair, and the map reads effective coordinates. `PlaceAliased` and `PlaceUnaliased` ([#1736](https://github.com/cacack/my-family/issues/1736)) on the absorbed place's stream join and separate two spellings, projected to `place_aliases` on all three stores and resolved one level deep wherever a place ID is read; `PUT`/`DELETE /places/{id}/alias` write them, and the join screen is `/places/join`. That screen also lists `GET /places/suggestions` ([#1741](https://github.com/cacack/my-family/issues/1741)): pairs whose keys differ only in accents, compatibility characters or inner spaces, accepted with the alias operation or dismissed with `PlaceSuggestionDismissed` on the place's stream, projected to `place_dismissals` on all three stores. No record's text changes (PL-001). GEDCOM ✅ since [#1738](https://github.com/cacack/my-family/issues/1738): import stores each `PLAC`'s `FORM` (or `HEAD.PLAC.FORM`) and its EXIDs on the place, in `place_forms` and `place_external_ids` on all three stores, and export writes them back under each `PLAC` with the place's pair under each record that has none of its own (ADR-009 §8).
- **LifeEvent**: `Handler.CreateLifeEvent` / `UpdateLifeEvent` / `DeleteLifeEvent` ([#1360](https://github.com/cacack/my-family/issues/1360)) back `POST /persons/{id}/life-events`, `POST /families/{id}/life-events`, `PUT /life-events/{id}` and `DELETE /life-events/{id}`, all `?branch=`-scoped; they are read per owner through `GET /persons/{id}/life-events` and `GET /families/{id}/life-events` (date order, [#1620](https://github.com/cacack/my-family/issues/1620)). A life event is entered as one of `domain.PersonLifeEventFactTypes` or `domain.FamilyLifeEventFactTypes` (the importer's life-event types without the record facts `person_birth`, `person_death` and `family_marriage`, which are edited on the person or family); a row of a record fact is not updated through these operations, and is deleted through them only when it does not hold the record's own detail (`holds_record_detail`), so an editor can remove an imported negative assertion such as `NO BIRT` or a competing birth or death that proves wrong from the person page ([#1951](https://github.com/cacack/my-family/issues/1951)) or a `NO MARR` from the family page, which lists and edits a family's life events as the person page does ([#1949](https://github.com/cacack/my-family/issues/1949)), and a life event a citation names by its `fact_id` cannot be deleted (409, naming the citation and its source in `details`), while a media item placed under a deleted life event moves onto the owner's record in the same write ([#1945](https://github.com/cacack/my-family/issues/1945)). The read model, projections and BR-006 allowlist are branch-scoped ([#757](https://github.com/cacack/my-family/issues/757)): a branch delete of the owner tombstones them, the cemetery index and the group sheet's negated events read them through the overlay (the group-sheet endpoint takes `?branch=` since [#829](https://github.com/cacack/my-family/issues/829)), and a branch merge carries their events.
- **Attribute**: no dedicated CRUD commands; read only through the bulk export (`/export/attributes`). Branch ⚠️: branch-scoped like LifeEvent ([#757](https://github.com/cacack/my-family/issues/757)) — a branch delete of the owner tombstones them, and a branch merge can carry their events — but with no command of its own there is no API path that writes one on a branch.
- **Snapshot**: event-sourced since [#624](https://github.com/cacack/my-family/issues/624) — `Handler.CreateSnapshot` / `DeleteSnapshot` emit `SnapshotCreated` / `SnapshotDeleted` and the projection writes the registry, so snapshots created from that point on rebuild from the log. Rows predating #624 have no event; `myfamily rebuild` logs a `SnapshotCreated` for each ([#680](https://github.com/cacack/my-family/issues/680), ADR-006). GEDCOM is N/A (a research marker is not a genealogy record). Branch ✅ since [#839](https://github.com/cacack/my-family/issues/839): the registry carries a `branch_id` on all three backends (existing rows migrate to the mainline), a snapshot taken on a branch marks `(branch_id, position)`, the events carry the branch in their payload (an older event without one decodes as mainline), and list/get/create/delete plus both comparisons take `?branch=` and answer for the active branch's snapshots only. A branch comparison reads the branch's view of the log — its own events plus the mainline events it inherits, labelled by `origin` — and comparing snapshots from different branches is refused (409 `snapshot_branch_mismatch`). `GET /snapshots/{id}/compare-current` compares a snapshot with the current log head, on the mainline or a branch (or, with `until`, up to a given position). See ADR-005, *Implementation Note — branch-scoped snapshots and compare to now*. A merge can take a mainline "Before merging <branch>" snapshot first (`snapshot_before`, on by default in the merge dialog) and the merged branch links to the exact range the merge changed ([#833](https://github.com/cacack/my-family/issues/833); ADR-005, *merge safety net*).
- **Branch**: create, delete/archive (#670) and merge ([#55](https://github.com/cacack/my-family/issues/55), delivered) are implemented, with list/get/compare queries and a `/branches` API. `BranchMerged` is emitted by `Handler.claimMerge` and projected to the registry. `BranchMergeResumed` ([#685](https://github.com/cacack/my-family/issues/685)) is emitted by `Handler.ResumeMerge` when a resume records its decisions; it is decoded (ES-007) and handled as a projection no-op (PR-004). `BranchMergeReverted` ([#842](https://github.com/cacack/my-family/issues/842), [ADR-019](./adr/019-merge-revert.md)) is emitted by `Handler.RevertMerge` (`POST /branches/{id}/merge/revert`) with the events that undo the merge, and projected to the registry (`reverted_at`) on all three branch stores. `BranchUpdated` ([#835](https://github.com/cacack/my-family/issues/835)) is emitted by `Handler.UpdateBranch` (`PATCH /branches/{id}`) to edit the description and the research record — hypothesis, person/family subjects, outcome and linked proof summaries — and projected to the registry on all three branch stores (memory, SQLite, PostgreSQL, with an additive column migration); `BranchCreated` carries the same record from `POST /branches`. Closing a branch without merging ([#836](https://github.com/cacack/my-family/issues/836), `POST /branches/{id}/close`, `Handler.CloseBranch`) records an outcome (disproved / inconclusive / superseded / abandoned) and a reason on `BranchDeleted`, projected by `BranchStore.MarkClosed` on all three stores; the closed branch's research logs, evidence analyses and proof summaries are rebuilt from its events by `GET /branches/{id}/research`, and its research logs can be promoted to main with `POST /branches/{id}/research-logs/promote`. In the UI the record is shown on the branch list cards, the banner and the `/branches/{id}` header (compare/merge page and merged-branch record), edited in place there (a merged branch can still record its outcome), and the create dialog takes the question and outcome; subjects link to their person/family pages and proof summaries to theirs. The frontend surface (switcher, banner, `/branches` list and comparison view) ships with [#94](https://github.com/cacack/my-family/issues/94) and [#95](https://github.com/cacack/my-family/issues/95): `/branches/{id}` is the merge review, so `POST /branches/{id}/merge` is driven from the UI — conflict resolution, per-entity exclusion, and the merge itself. A merged branch's page also reverts its merge ([#1614](https://github.com/cacack/my-family/issues/1614)). GEDCOM and the Branch column are N/A: a branch is not a genealogy record and cannot itself live on a branch.

### Branch coverage detail (#669 read / #670 write / #756 aggregates / #757 facts / #758 evidence / #759 media / #760 GPS)

Nineteen read-model types carry a `branch_id` of their own and are branch-aware by copy-on-write
overlay: the seven-type #669 slice, the three person/family fact types of #757, the four
evidence types of #758, media metadata (#759; the file bytes are shared, never copied) and the
four GPS artifact types of #760. Branch
**writes** cover a narrower set, because a write also needs a branch-scoped command path:

| Read-model type | Branch reads (#669) | Branch writes (#670) | How it is written on a branch |
|---|---|---|---|
| Person | ✅ | ✅ | `createPerson` / `updatePerson` / `deletePerson` / `mergePersons` (#834; the merge re-links every row below that names the merged person) |
| PersonName | ✅ | ✅ | `addPersonName` / `updatePersonName` / `deletePersonName` |
| Family | ✅ | ✅ | `createFamily` / `updateFamily` / `deleteFamily` |
| FamilyChild | ✅ | ✅ | `addChildToFamily` / `removeChildFromFamily` |
| PedigreeEdge | ✅ | ✅ | derived — reprojected from branch-scoped child link/unlink, and re-pointed to the survivor by a branch `mergePersons` (#834) |
| PersonExternalID | ✅ | ❌ | written only by GEDCOM import, which is main-only by design (#670 non-goal) |
| FamilyExternalID | ✅ | ❌ | same as PersonExternalID |
| LifeEvent (#757) | ✅ | ✅ | `createPersonLifeEvent` / `createFamilyLifeEvent` / `updateLifeEvent` / `deleteLifeEvent` (#1360); tombstoned by a branch `deletePerson` / `deleteFamily` |
| Attribute (#757) | ✅ | ⚠️ | no command of its own; tombstoned by a branch `deletePerson` |
| Association (#757) | ✅ | ✅ | `createAssociation` / `updateAssociation` / `deleteAssociation` |
| Source (#758) | ✅ | ✅ | `createSource` / `updateSource` / `deleteSource` (the delete cascades to the source's external IDs and citations on the branch) |
| SourceExternalID (#758) | ✅ | ⚠️ | written only by GEDCOM import (main-only); tombstoned by a branch `deleteSource` |
| Citation (#758) | ✅ | ✅ | `createCitation` / `updateCitation` / `deleteCitation`; the denormalized source title and the source's citation count resolve on the branch. Known gap: bumping the count writes a branch copy of the source, which then hides later main edits to that source on the branch (stale view, tracked in [#815](https://github.com/cacack/my-family/issues/815)) |
| CitationExternalID (#1175) | ✅ | ⚠️ | written only by GEDCOM import (main-only; an Ancestry `_APID`); tombstoned by a branch `deleteCitation` |
| Note (#758) | ✅ | ✅ | `createNote` / `updateNote` / `deleteNote` |
| Media (#759) | ✅ | ✅ | `uploadPersonMedia` / `uploadFamilyMedia` / `uploadSourceMedia` / `updateMedia` / `deleteMedia`; metadata only — a branch row stores no copy of the file or thumbnail, which are read from main's row. Also tombstoned by a branch `deletePerson` / `deleteFamily` / `deleteSource` |
| EvidenceAnalysis (#760) | ✅ | ✅ | `createEvidenceAnalysis` / `updateEvidenceAnalysis` / `deleteEvidenceAnalysis`; the automatic evidence-conflict check compares the analyses the branch sees and records its conflict on the branch. Also tombstoned by a branch `deletePerson` / `deleteFamily` of its subject |
| EvidenceConflict (#760) | ✅ | ✅ | recorded by `createEvidenceAnalysis` / `updateEvidenceAnalysis`; `resolveEvidenceConflict`. `ListUnresolvedConflicts` resolves the overlay before it filters on status, so a branch resolution hides main's open row on the branch only |
| ResearchLog (#760) | ✅ | ✅ | `createResearchLog` / `updateResearchLog` / `deleteResearchLog` |
| ProofSummary (#760) | ✅ | ✅ | `createProofSummary` / `updateProofSummary` / `deleteProofSummary` |
| DuplicateDismissal (#1036) | ✅ | ✅ | `dismissDuplicate` / `batchDismissDuplicates` / `restoreDuplicate`; `getPersonsDuplicates` and `listDismissedDuplicates` read the branch's view. A main dismissal the branch restores is a tombstone on the branch; main and a branch deciding the same pair differently since the fork is an edit-vs-edit merge conflict on `not_a_duplicate` |

Those 11 write operations plus 5 reads (`listPersons`, `getPerson`, `getFamily`, `getPersonNames`,
`getPedigree`) were the original #669/#670 slice. Sub-issue A of #676
([#756](https://github.com/cacack/my-family/issues/756)) added six aggregate reads that derive from
that slice's overlay and own no `branch_id` column of their own:

| operationId | Method | Path |
|---|---|---|
| `browseSurnames` | GET | `/browse/surnames` |
| `getPersonsBySurname` | GET | `/browse/surnames/{surname}/persons` |
| `browsePlaces` | GET | `/browse/places` |
| `getPersonsByPlace` | GET | `/browse/places/{id}/persons` |
| `getPersonsByCemetery` | GET | `/browse/cemeteries/{place}/persons` |
| `getMapLocations` | GET | `/map/locations` |

Sub-issue B ([#757](https://github.com/cacack/my-family/issues/757)) added seven more: the cemetery
index, now that `life_events` carries a `branch_id`, and the six association operations:

| operationId | Method | Path |
|---|---|---|
| `browseCemeteries` | GET | `/browse/cemeteries` |
| `listAssociations` | GET | `/associations` |
| `createAssociation` | POST | `/associations` |
| `getAssociation` | GET | `/associations/{id}` |
| `updateAssociation` | PUT | `/associations/{id}` |
| `deleteAssociation` | DELETE | `/associations/{id}` |
| `listAssociationsForPerson` | GET | `/persons/{id}/associations` |

[#1981](https://github.com/cacack/my-family/issues/1981) added `listAssociationsForFamily`
(GET `/families/{id}/associations`): an association's owner is a person or a family, and one under
an event names it by `fact_type`/`fact_id`, as a citation does; one on the `INDI` or, in GEDCOM
7.0, `FAM` record itself has neither ([#2330](https://github.com/cacack/my-family/issues/2330)).
An imported associate with no person record (GEDCOM 7.0 `ASSO @VOID@`) has no `associate_id`; the association's `phrase`, when
present, names them
([#2121](https://github.com/cacack/my-family/issues/2121)).

Sub-issue C ([#758](https://github.com/cacack/my-family/issues/758)) added eighteen for the
evidence. Source and citation history, restore points and rollback stay mainline, as rollback does
for every entity:

| operationId | Method | Path |
|---|---|---|
| `listSources` | GET | `/sources` |
| `createSource` | POST | `/sources` |
| `searchSources` | GET | `/sources/search` |
| `getSource` | GET | `/sources/{id}` |
| `updateSource` | PUT | `/sources/{id}` |
| `deleteSource` | DELETE | `/sources/{id}` |
| `getCitationsForSource` | GET | `/sources/{id}/citations` |
| `createCitation` | POST | `/citations` |
| `getCitation` | GET | `/citations/{id}` |
| `updateCitation` | PUT | `/citations/{id}` |
| `deleteCitation` | DELETE | `/citations/{id}` |
| `formatCitation` | GET | `/citations/{id}/format` |
| `getCitationsForPerson` | GET | `/persons/{id}/citations` |
| `listNotes` | GET | `/notes` |
| `createNote` | POST | `/notes` |
| `getNote` | GET | `/notes/{id}` |
| `updateNote` | PUT | `/notes/{id}` |
| `deleteNote` | DELETE | `/notes/{id}` |

Sub-issue D ([#759](https://github.com/cacack/my-family/issues/759)) added seven for media. The
content and thumbnail reads take the scope although the bytes are shared, so a branch-deleted item
is not-found there too:

| operationId | Method | Path |
|---|---|---|
| `listPersonMedia` | GET | `/persons/{id}/media` |
| `uploadPersonMedia` | POST | `/persons/{id}/media` |
| `getMedia` | GET | `/media/{id}` |
| `updateMedia` | PUT | `/media/{id}` |
| `deleteMedia` | DELETE | `/media/{id}` |
| `downloadMedia` | GET | `/media/{id}/content` |
| `getMediaThumbnail` | GET | `/media/{id}/thumbnail` |

[#1505](https://github.com/cacack/my-family/issues/1505) added the family and source media lists,
which read the branch's view as the person's does, and
[#1538](https://github.com/cacack/my-family/issues/1538) their uploads, which create the item on the
branch only as the person's does:

| operationId | Method | Path |
|---|---|---|
| `listFamilyMedia` | GET | `/families/{id}/media` |
| `uploadFamilyMedia` | POST | `/families/{id}/media` |
| `listSourceMedia` | GET | `/sources/{id}/media` |
| `uploadSourceMedia` | POST | `/sources/{id}/media` |

[#1579](https://github.com/cacack/my-family/issues/1579) added the list of the media items that show
no file, across all owners, read from the branch's view:

| operationId | Method | Path |
|---|---|---|
| `listMediaAwaitingFile` | GET | `/media/awaiting-file` |

Sub-issue E ([#760](https://github.com/cacack/my-family/issues/760)) added twenty-two for the GPS
artifacts:

| operationId | Method | Path |
|---|---|---|
| `listEvidenceAnalyses` | GET | `/evidence-analyses` |
| `createEvidenceAnalysis` | POST | `/evidence-analyses` |
| `getEvidenceAnalysis` | GET | `/evidence-analyses/{id}` |
| `updateEvidenceAnalysis` | PUT | `/evidence-analyses/{id}` |
| `deleteEvidenceAnalysis` | DELETE | `/evidence-analyses/{id}` |
| `getAnalysesByFact` | GET | `/evidence-analyses/by-fact` |
| `listEvidenceConflicts` | GET | `/evidence-conflicts` |
| `getEvidenceConflict` | GET | `/evidence-conflicts/{id}` |
| `resolveEvidenceConflict` | POST | `/evidence-conflicts/{id}/resolve` |
| `getConflictsBySubject` | GET | `/evidence-conflicts/by-subject/{subjectId}` |
| `listResearchLogs` | GET | `/research-logs` |
| `createResearchLog` | POST | `/research-logs` |
| `getResearchLog` | GET | `/research-logs/{id}` |
| `updateResearchLog` | PUT | `/research-logs/{id}` |
| `deleteResearchLog` | DELETE | `/research-logs/{id}` |
| `getResearchLogsBySubject` | GET | `/research-logs/by-subject/{subjectId}` |
| `listProofSummaries` | GET | `/proof-summaries` |
| `createProofSummary` | POST | `/proof-summaries` |
| `getProofSummary` | GET | `/proof-summaries/{id}` |
| `updateProofSummary` | PUT | `/proof-summaries/{id}` |
| `deleteProofSummary` | DELETE | `/proof-summaries/{id}` |
| `getProofSummaryByFact` | GET | `/proof-summaries/by-fact` |

[#824](https://github.com/cacack/my-family/issues/824) added ten more. The two history reads return
the branch's view of the entity's stream, each entry labelled `origin` (`branch` or `main`). The
restore-point and rollback operations declare the scope **only to refuse it** with 409
`rollback_mainline_only`, because rollback stays mainline-only
([ADR-005, "Entity history and rollback on a branch"](./adr/005-research-branch-data-model.md#implementation-note--entity-history-and-rollback-on-a-branch-823-824-delivered)):

| operationId | Method | Path |
|---|---|---|
| `getPersonHistory` | GET | `/persons/{id}/history` |
| `getFamilyHistory` | GET | `/families/{id}/history` |
| `getPersonRestorePoints`, `getFamilyRestorePoints`, `getSourceRestorePoints`, `getCitationRestorePoints`, `getMediaRestorePoints` (#2081) | GET | `/{persons,families,sources,citations,media}/{id}/restore-points` (refused) |
| `rollbackPerson`, `rollbackFamily`, `rollbackSource`, `rollbackCitation`, `rollbackMedia` (#2081) | POST | `/{persons,families,sources,citations,media}/{id}/rollback` (refused) |

[#829](https://github.com/cacack/my-family/issues/829) added six reads that answered from the
mainline while a branch was active: search, the families list and the kinship reports. Descendancy
and the relationship calculator walk the tree through set-based overlay reads, one batch per
generation (`GetFamiliesForPersons`, `GetFamilyChildrenByFamilyIDs`, `GetPedigreeEdgesByPersonIDs`,
`GetPersonsByIDs`), rather than a chain of single-row reads per person:

| operationId | Method | Path |
|---|---|---|
| `searchPersons` | GET | `/search` |
| `listFamilies` | GET | `/families` |
| `getFamilyGroupSheet` | GET | `/families/{id}/group-sheet` |
| `getAhnentafel` | GET | `/ahnentafel/{id}` (JSON and text) |
| `getDescendancy` | GET | `/descendancy/{id}` |
| `getRelationship` | GET | `/relationship/{personId1}/{personId2}` |

[#839](https://github.com/cacack/my-family/issues/839) scoped research snapshots (a snapshot marks
a position in one branch's view), and [#834](https://github.com/cacack/my-family/issues/834)
admitted person merges on a branch:

| operationId | Method | Path |
|---|---|---|
| `listSnapshots`, `createSnapshot` | GET, POST | `/snapshots` |
| `getSnapshot`, `deleteSnapshot` | GET, DELETE | `/snapshots/{id}` |
| `compareSnapshots` | GET | `/snapshots/{id1}/compare/{id2}` |
| `compareSnapshotToCurrent` | GET | `/snapshots/{id}/compare-current` |
| `mergePersons` | POST | `/persons/merge` |
| `batchMergePersons` | POST | `/persons/merge/batch` |

[#1734](https://github.com/cacack/my-family/issues/1734) added the place list (ADR-009 §6): a place
named only on a branch is in use on that branch alone, with the ID it keeps after a merge:

| operationId | Method | Path |
|---|---|---|
| `listPlaces` | GET | `/places` |
| `getPlace` | GET | `/places/{id}` |

[#1561](https://github.com/cacack/my-family/issues/1561) added the no-coordinates worklist over the
same records:

| operationId | Method | Path |
|---|---|---|
| `listUnmappedPlaces` | GET | `/places/unmapped` |

That is **114 API operations carrying `?branch=`**. Treat `internal/api/openapi.yaml` as the count
of record — the drift test described below re-derives it from the spec on every run.

The frontend mirrors exactly those 114 in `isBranchScopedRequest()`
(`web/src/lib/api/client.ts`), matching on method as well as path, since two methods on one path
need not agree. The free-text `{surname}` and `{place}` segments are
matched as a single non-empty, non-slash segment rather than as a UUID, so a percent-encoded place
name still resolves. A drift test in `web/src/lib/api/client.test.ts` parses `openapi.yaml` and
fails in **both** directions, so the allowlist cannot silently fall behind the spec.

Branch scoping is no longer confined to the seven-type slice, so "everything else is main-only" is
not the rule. The pages that *are* still mainline-only while a branch is active render
`MainlineNotice.svelte` or withdraw their mainline-only controls (the component's header lists
each one). With #824, #825 and #829 delivered, no page shows mainline-only data unlabelled on a
branch. One field still can: the brick-wall flag on a person page is stored on the person's row,
which a branch copies the first time it writes that person, so for a person the branch has edited
it shows the flag as it stood then rather than a later mainline change. Within browse and
map the only mainline-only surface is brick walls (event-sourced since
[#802](https://github.com/cacack/my-family/issues/802), with branch scoping pending —
[ADR-005, "Entities that stay main-only"](./adr/005-research-branch-data-model.md#entities-that-stay-main-only)). The surname index and per-surname list,
the place index and per-place list, the cemetery index and per-cemetery person list, and the map
all follow the active branch, and so do the source list and source detail pages (#758), the
person media gallery (#759) and the `/evidence` pages and person evidence panel (#760). Since #829
so do every search surface (`/search`, the header search box and the person picker), the families
list, the dashboard's family count and recent families, `/analytics`, the family group sheet,
`/ahnentafel/{id}`, `/descendancy/{id}` and `/relationship`, and since #839 `/snapshots` and its
comparisons. With every #676 sub-issue delivered, what still renders the notice is mainline by
nature (quality checks, research suggestions, the global change history) or by decision (brick
walls, repositories, exports); grow the allowlist and the notice coverage together if that changes.
A branch's own quality, validation and duplicate findings are not a `?branch=` read of `/quality`
but the merge review's branch health (`GET /branches/{id}/health`, #838), which reports only what
the branch introduces over the mainline; the review also warns about changed facts the branch has
not documented with evidence (`GET /branches/{id}/evidence-coverage`). The person and
family history panels follow the branch (#824); their Restore tab and rollback dialog are withdrawn
on a branch instead of labelled.

Mainline-only *writes* get a guard, not a notice. GEDCOM import always writes the mainline, so
`/import` and the onboarding import step withdraw their upload controls while a branch is active
(`BranchImportBlocked.svelte`, offering the switch back to the mainline), the onboarding wizard
never opens on a branch, and the API refuses an import request carrying `?branch=` with a 400
(#825). Repositories, main-only by decision, stay editable on a branch but say they are shared
across all branches. Rollback is refused the same way: the UI withdraws it and the API answers
`?branch=` with a 409 (#824).

**Isolation is complete for these types.** Branch writes never touch `main` (proven end to end in
`internal/api/branch_handlers_test.go`), and the command layer resolves its *reads* — existence
checks, validation, and the expected version — through the same branch overlay, so a branch
behaves like a normal working copy:

- A person, name, or family may be created on a branch and then edited, renamed, or deleted on that
  same branch; the mainline never sees any of it.
- Repeated edits to the same record on one branch work: the expected version comes from the
  branch's own row, which matches the per-`(stream_id, branch_id)` event version (BR-005).
- Records the branch has not touched still resolve to `main`, so corrections made on `main` after
  the branch was created show through (the deliberate "live overlay" of ADR-005).

Remaining gaps, both deliberate: GEDCOM import/export is main-only (a stated non-goal of #670), and
rollback is main-only (`Handler.rollbackEntity`; a `?branch=` rollback or restore-point request is
refused with 409 `rollback_mainline_only`, #824). [#676](https://github.com/cacack/my-family/issues/676)
widened branch writes to every entity type that is not main-only by decision, and
[#834](https://github.com/cacack/my-family/issues/834) admitted the last command it still refused:
`mergePersons` / `batchMergePersons` take `?branch=`, so two duplicates can be merged on a branch
as a hypothesis. The merge's projection re-links the merged person's names, life events,
attributes, associations, citations, media, GPS artifacts, family partner slots, child link and the
pedigree edges of their children to the survivor, gives the survivor the merged person's REFNs, UIDs,
external IDs and kept GEDCOM extensions, and tombstones the merged person, all through the
overlay. An association between the two persons is removed, as it would link the survivor to
themselves. Main keeps both persons until the branch merges, and the main-only LDS ordinances move
when that replays the `PersonMerged` on main. When both are children of one family,
the survivor's child link takes the details only the merged person's has, and the merge summary
lists the values dropped (`MergeChildLinks`, #2283). The branch merge replays the
`PersonMerged` after every stream that mentions the merged person (and after the creation of a
survivor the branch created), refuses a merge whose merged person main has merged elsewhere or
given a different child family than the survivor's, reports main's later edits of
the merged person as a `delete_edit` conflict on the survivor's stream, refuses a merge into a
survivor main has removed as a dangling reference, and pins the merged person's stream against
staleness (see ADR-005, "Implementation Note — person merge on a branch").

Merging a branch back into `main` is **not** a gap: [#55](https://github.com/cacack/my-family/issues/55)
delivered the command and `POST /branches/{id}/merge`, and the merge *review* UI
([#95](https://github.com/cacack/my-family/issues/95)) drives it from `/branches/{id}` — resolve
each conflict (branch, mainline and fork-point values side by side, [#828](https://github.com/cacack/my-family/issues/828)),
or leave a whole entity behind as a `main` resolution. The review pre-checks the references a merge
would break (`POST /branches/{id}/merge/precheck`, [#831](https://github.com/cacack/my-family/issues/831)),
warns about undocumented facts and the findings a branch introduces (#838), and can take a
pre-merge snapshot (#833); the merged branch keeps its merge record, with every decision, and
merged changes carry `merged_from` in the history ([#832](https://github.com/cacack/my-family/issues/832)). A merge interrupted mid-replay
is finished with `POST /branches/{id}/merge/resume` ([#685](https://github.com/cacack/my-family/issues/685);
surfaced in the UI by [#830](https://github.com/cacack/my-family/issues/830): `GET /branches`,
`GET /branches/{id}` and the comparison report `merge_state: incomplete` with the named pending
entities — computed read-only from the resume's own plan and read-model repair check, so a merge whose last replay landed but failed to project reads as incomplete too — the list, the stale-branch notice and the
branch page flag it, and the branch page's "Finish merge" resolves any pending entity and resumes). The resume covers every stream a branch can write — persons, families, associations, (#758) sources, citations and notes, (#759) media, and (#760) evidence analyses, evidence conflicts, research logs and proof summaries — replayed in the merge's evidence order under its evidence rules, including the media-owner rule and the three GPS rules (an artifact must land on a subject main will have, an edit on an artifact main still has, and a subject delete must not cascade onto research main added or changed after the fork, or changed after the branch's own edit of it landed); an auto-planned stream that breaks one is reported pending. A media stream's read-model repair re-projects main's own events onto main only, so it never copies file bytes into a branch or drops shared ones; a GPS row missing because main deleted its subject is recognised as cascaded, not resurrected. The one case neither can repair soundly (an item or artifact whose projection failed before main merged its owner or subject person away) is refused before anything is written. What is still outstanding is partial merge
([#684](https://github.com/cacack/my-family/issues/684)): excluding an entity is not the same as
promoting a subset of one entity's changes.

---

## See Also

- [ARCHITECTURAL-INVARIANTS.md](./ARCHITECTURAL-INVARIANTS.md) - Rules that must always hold
- [TESTING-STRATEGY.md](./TESTING-STRATEGY.md) - How to verify integrations
- [ADR-001: Event Sourcing](./adr/001-event-sourcing-cqrs.md) - Why events are required
- [ADR-002: Dual Database](./adr/002-dual-database-strategy.md) - Why both implementations
- [ADR-003: Synchronous Projections](./adr/003-synchronous-projections.md) - Why projections in transaction
- [ADR-004: Single Binary](./adr/004-single-binary-deployment.md) - Deployment architecture
- [ETHOS.md](./ETHOS.md) - Guiding principles

---

## Related

- [CONVENTIONS.md](./CONVENTIONS.md) - Code patterns and standards
- [../CONTRIBUTING.md](../CONTRIBUTING.md) - Development workflow
