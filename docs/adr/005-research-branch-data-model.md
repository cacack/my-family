# ADR-005: Research-Branch Data Model

**Status:** Accepted
**Date:** 2026-07-20
**Decision Makers:** Chris
**Related Features:** v0.12 - Git Workflow (#54)

## Context

The git-inspired research workflow is the project's flagship differentiator: let researchers
explore an unproven hypothesis on an isolated branch, then merge it back to the main tree with
a reviewable diff when the evidence supports it (ETHOS.md, ROADMAP.md Phase 1). Epic #54 frames
this as "branches are pointers to event-stream forks, not copies of data," and ADR-001 anticipates
it ("branch = filtered event stream"). That framing is true — but *only at the event-store layer.*

The query/projection side breaks under that assertion. ADR-003 chose **synchronous, single-lineage
projections**: one linear event stream projected into one read model, updated in the same
transaction as the append. A branch introduces a second lineage of state that queries must be
able to see in isolation from `main`. Nothing in the current model expresses this — there is no
notion of "which branch is this row / this query / this event on."

This is the foundation the rest of v0.12 builds on, so it must be settled before any branch code
is written:

- **#669** (branch-aware read model & projections) needs concrete branch event types to project
  and a decided query-scoping mechanism to implement.
- **#670** (branch lifecycle: create / isolate / compare / delete) needs the storage model and
  the command/event surface.
- **#55** (merge with review) needs a defined merge operation and a semantic definition of a
  *conflict*.

This ADR produces the model. **It is a design artifact — no production code is introduced here.**

### What already exists (the substrate)

The branch model is built on machinery the codebase already has, not new invention:

- **A single append-only global event log with a monotonic `Position`.** `StoredEvent.Position`
  (`internal/repository/eventstore.go`) orders every event across all aggregate streams, and
  `EventStore.ReadAll(ctx, fromPosition, limit)` reads forward from any position. Streams are
  per-aggregate (keyed by UUID) with per-stream optimistic versioning, but they all share one
  ordered log.
- **Snapshots are named pointers to a global `Position`.** `domain.Snapshot`
  (`internal/domain/snapshot.go`) is `{Name, Description, Position}`; comparison
  (`internal/query/snapshot_queries.go`) diffs two snapshots by reading the events between their
  positions. A branch's *base point* reuses exactly this idea.

## Decision Drivers

- **Preserve ES-002 (append-only).** Whatever represents a branch must not introduce mutation or
  deletion of the event log.
- **Preserve the ADR-003 sync-projection model.** Branch scoping should extend the one
  projection path, not fork it into a second architecture.
- **Dual-database parity (DB-001/DB-004).** Every read-model operation is implemented twice
  (PostgreSQL + SQLite) and must stay in sync. The chosen mechanism must be *symmetric* across
  both engines — a design that is cheap on Postgres but awkward on SQLite doubles the maintenance
  surface.
- **Branches are lightweight and possibly numerous.** A hypothesis branch typically touches a
  handful of entities and may be short-lived; several may exist at once. Cost should scale with
  what a branch *changes*, not with the size of the whole tree.
- **Merge must be reviewable and conflicts must be well-defined** (drives #55).

## Considered Options

The design splits into three sub-decisions. Each is presented with its options; the overall
decision combines the chosen option from each.

### Sub-decision 1 — How are branch events stored?

#### Option 1A: Shared global log, tagged with a `branch_id`

**Description:** Branch events append to the same global log as `main`, each carrying a `branch_id`.
A branch is a small record: a name, an id, and a base `Position` on `main`. `main`'s events are
tagged with a reserved branch id.

**Pros:**
- One append-only log — ES-002 holds unchanged.
- Reuses the existing global `Position` ordering and the snapshot base-pointer idea directly.
- A branch stores only its own appended events (deltas), nothing copied.

**Cons:**
- Every event-log read that should be branch-scoped must filter on `branch_id`.

#### Option 1B: A separate event stream per branch

**Description:** Each branch gets its own physically separate event stream/log.

**Pros:**
- Strong physical isolation between branches.

**Cons:**
- Fragments the single global ordering that `Position`, snapshots, and history all depend on.
- Multiplies the storage/optimistic-locking model per branch.
- "Merge" becomes cross-stream reconciliation rather than a replay onto one log.

### Sub-decision 2 — How does a query scope to a branch?

#### Option 2A: `branch_id` dimension on read-model rows (copy-on-write overlay)

**Description:** Read-model tables gain a `branch_id` column. A branch edit projects a *shadow*
row tagged with the branch id; a query for entity `X` on branch `B` resolves `(branch_id=B, id=X)`
first and falls back to the reserved-`main` row when the branch hasn't touched `X`. A branch
*delete* writes a **tombstone** row so the entity is not resurrected by the `main` fallback.

**Pros:**
- Stores only deltas — a branch that edits five people stores five rows.
- One projection path and one query path, parameterized by `branch_id` — symmetric across
  PostgreSQL and SQLite (identical `ADD COLUMN` in both).
- Scales cheaply to many branches.

**Cons:**
- Every read-model query and projection handler must become branch-aware (thread `branch_id`
  through). Broad, but mechanical and shallow.
- Requires an explicit tombstone convention for branch deletes.

#### Option 2B: Replay-on-read

**Description:** Persist no branch rows. A branch read re-derives state on demand by folding
`main`'s events up to the base position plus the branch's own events.

**Pros:**
- No read-model schema change; strongest, most git-like isolation.

**Cons:**
- Reintroduces the exact cost projections exist to eliminate: list/search/tree queries would
  re-fold large portions of the tree on every request. Caching the result just recreates the
  "where is branch state stored?" problem (i.e. Option 2A or 2C).

#### Option 2C: Separate read-model tables per branch

**Description:** Each branch gets its own full set of projected tables / namespace; queries route
to the branch's table set.

**Pros:**
- Query logic barely changes — it points at a different namespace.

**Cons:**
- Duplicates the whole tree per branch even for a one-entity edit.
- The isolation mechanism *differs by engine* — Postgres has schemas, SQLite does not — so the
  dual-DB code splits into two divergent shapes, defeating the parity the architecture protects.
- Every migration must fan out across N branch namespaces.

### Sub-decision 3 — What is `main`?

#### Option 3A: A reserved, distinguished branch id

**Description:** `main` is a branch like any other, with a well-known id. Every query and
projection has one uniform, always-present scope.

**Pros:**
- One code path — no branch-vs-not special-casing anywhere.
- Existing rows/events backfill to the reserved id on migration.

**Cons:**
- A reserved-value convention every layer must know and honor.

#### Option 3B: The absence of a branch id (`NULL`)

**Description:** `main` rows/events carry no branch id; branch-ness is special-cased where it matters.

**Pros:**
- No sentinel value to reserve.

**Cons:**
- Every query and projection must special-case the `NULL`/non-`NULL` split.
- `NULL` semantics in SQL (indexing, `IN` matching) differ between engines, straining dual-DB parity.

## Decision

We adopt **1A + 2A + 3A**: a **shared append-only log tagged with `branch_id`**, queried through
a **`branch_id` copy-on-write overlay** on the read model, with **`main` as a reserved branch id**.

### The model

- **A branch** is a lightweight record: `{ id, name, description, base_position, created_at,
  status }`, where `base_position` is a `main` global `Position` — the same base-pointer concept
  as a snapshot. `status` is one of **`active`**, **`merged`**, or **`archived`**. Legal
  transitions: `active → merged` (on a successful merge) and `active → archived` (on discard/delete);
  `merged` and `archived` are terminal — a branch in either state accepts no further writes. Only
  an `active` branch is merge-eligible (see Merge).
- **`main`** is the reserved branch id, fixed as **`uuid.Nil`** and exposed as the constant
  `domain.MainBranchID` so downstream code cites one literal rather than re-deciding it. It is
  always present; there is no "not on a branch" state to special-case.
- **Branch events** append to the one global log, each tagged with its `branch_id`. Concretely,
  `branch_id` is added as a **column on `StoredEvent`** and a **new parameter on
  `EventStore.Append`**; the domain event structs (`PersonUpdated`, etc.) are **unchanged** —
  branch-ness is envelope metadata, not payload. `main` events carry `branch_id = MainBranchID`.
  ES-002 is untouched — nothing is mutated or deleted.
- **Optimistic versioning becomes per-`(streamID, branch_id)`.** Today `Append`/`GetStreamVersion`
  key the version counter on the aggregate `streamID` alone. Branch writes must not contend with
  `main` (or other branches) on that counter, or two isolated hypotheses touching the same person
  would spuriously fail at *write* time. So the version dimension gains `branch_id`: a branch's
  first write to an existing aggregate seeds its expected version from that aggregate's **current**
  `main` version — the version the live overlay shows the branch (or, for a row the branch already
  shadows through another stream's event, that shadow's version) — then increments within the
  branch (originally the `main` version *at `base_position`*; changed by #844, see the
  implementation note below). Divergence between a branch and
  `main` is surfaced at *merge* time by conflict detection (below), never as a write-time
  concurrency error (preserves DB-002's meaning per scope).
- **Read-model rows** carry a `branch_id`. Branch edits write shadow rows; branch deletes write
  **tombstone** rows (the branch's shadow row for that entity with a `deleted = true` marker and
  no other fields) so the `main` fallback does not resurrect the entity. A branch-scoped query
  returns the branch's row for an entity when present (a tombstone resolves to "absent"),
  otherwise the `main` row.
- **Overlay semantics are *live*, not frozen.** Because unmatched entities fall back to the
  current `main` row, a branch reflects corrections made on `main` after the branch was created —
  *except* for entities the branch has overridden. This is a deliberate choice: unlike a git
  checkout (frozen for reproducible builds), a genealogy branch sits over a *living* dataset, and
  meanwhile-corrections on `main` are usually *wanted*. The `base_position` still anchors
  comparison and conflict detection (below); it does not freeze reads.

### Branch domain/event types (named for #669/#670)

These are the concrete events #669 projects and #670 emits. Field lists are indicative, to be
finalized in implementation:

- **`BranchCreated`** — `{ BranchID, Name, Description, BasePosition, OccurredAt }`. Establishes a
  branch off `main` at `BasePosition`.
- **`BranchUpdated`** — `{ BranchID, Description, Hypothesis, Subjects, Outcome, ProofSummaryIDs,
  ChangedFields, OccurredAt }`. Added by #835: edits a branch's description and research record
  (the question it explores, the persons/families it concerns, its verdict and the proof summaries
  that argue it). It carries the full post-edit value of every editable field, so the projection
  is a plain overwrite of the registry row. Like the other lifecycle events it lives on the
  branch's own stream, is research metadata (never a comparison change, never replayed by a
  merge), and leaves status and the merge record alone. An active branch accepts every field; a
  merged branch accepts only `Outcome`, so the verdict can be recorded once the merge has landed;
  an archived branch accepts nothing. `Outcome` (`open | proved | disproved | inconclusive |
  superseded | abandoned`, default `open`; `abandoned` added by #836) is independent of the
  lifecycle `status` and is reused when a branch is closed without merging (#836).
- **`BranchDeleted`** — `{ BranchID, Outcome, Reason, OccurredAt }`. Closes (archives) a branch
  without merging. Append-only: this records the close as a new event; it does not remove the
  branch's prior events from the log (ES-002). Projections record the close in the registry and
  drop the branch's overlay rows. `Outcome` and `Reason` were added by #836 (see *Implementation
  Note — closing a branch*); both are optional in the payload, so an event written before #836
  still decodes.
- **`BranchMerged`** — `{ BranchID, BasePosition, MergedAtPosition, OccurredAt }`. Records that a
  branch's changes were promoted to `main` (see Merge, below).
- **`BranchMergeResumed`** — `{ BranchID, MergedAtPosition, ReplayStreamVersions, Resolutions,
  OccurredAt }`. Added by #685: records the decisions a resumed merge made, and the replay plan
  they produce (see "Resuming an interrupted merge" in the merge implementation note).
- **`BranchMergeReverted`** — added by #842: the branch's merge was undone, with the decisions taken.
  The branch stays `merged` ([ADR-019 §5](./019-merge-revert.md)).

All of them satisfy the existing `Event` interface (ES-005) and must be added to `DecodeEvent()`
(ES-007) and to projection handling (PR-004) when implemented.

**Entity-level deletes on a branch are not `BranchDeleted`.** Deleting a *person* (or any entity)
while working on a branch reuses the existing domain delete event (`PersonDeleted`, etc.) tagged
with the branch's `branch_id`; its projection writes the tombstone row described above.
`BranchDeleted` is the distinct *branch-lifecycle* event that discards the whole branch and drops
all of its overlay rows (shadows and tombstones alike). The two are separate code paths that must
agree on tombstone handling.

### Merge

A **merge** is the replay of a branch's own **entity/domain mutation events** onto `main`: each
such event is re-applied as a new `main` event (new `Position`, `main` branch id), and a single
`BranchMerged` event records the promotion with the source `BranchID` and base position. The
replay set is restricted to the events that changed genealogy data (`PersonUpdated`,
`PersonDeleted`, `ChildLinkedToFamily`, …); the branch-**lifecycle** events (`BranchCreated`,
`BranchDeleted`) and the merge **marker** (`BranchMerged`) are explicitly **excluded** — replaying
them onto `main` would be meaningless or corrupting. This preserves append-only history on both
sides — the branch's original events remain in the log as branch events; the merge adds new `main`
events rather than rewriting anything. Partial merge (promoting a subset of a branch's changes) is
a future extension and is out of scope for this ADR.

Three properties the merge operation must hold, so `main`'s audit trail stays trustworthy (#55
implements these):

- **Provenance is preserved.** A replayed `main` event carries the *original* branch event's
  `OccurredAt` and originating actor — the audit trail must reflect when the research was actually
  done, not when it was promoted. The merge timestamp lives on the `BranchMerged` event, not on
  the replayed events' payloads. *(#832 refinement: the replayed event's **envelope** also links
  it to its merge — `metadata.merged_from_branch` names the branch, the claim and the note — and
  the store records it at the merge's time, so the mainline's history orders and windows it by
  when it reached the mainline. The payload, and so `OccurredAt`, is untouched.)*
- **Merge is idempotent, and the guard is atomic.** A read-then-act check (`status != merged`
  before replaying) is not enough — two concurrent merge requests can both observe `active` and
  each append the branch's changes. The `active → merged` transition must be an **atomic
  compare-and-set** (or a unique merge token) performed **in the same transaction** as the replay,
  reprojection, and `BranchMerged` emission, so exactly one request wins and any retry is a no-op.
  Concurrent merges of the same branch are serialized on that CAS.
- **Replay is batched.** The re-append + reprojection of the branch's mutation events, the status
  CAS, and the `BranchMerged` emission all run in a single transaction (per ADR-003's
  synchronous-projection model) rather than one round trip per event.

### Conflict definition (drives #55)

A **conflict** exists when `main` and the branch have made **incompatible changes to the same
aggregate after the branch's `base_position`**. For each aggregate the branch modified, compare
the branch's changes against `main`'s events with `Position > base_position`. Three conflict
classes must be detected — the definition covers all event shapes, not just field updates:

1. **Edit vs. edit** — both sides change the same field (from an `*Updated` event's `Changes`
   map) to different values. That field is in conflict.
2. **Delete vs. edit** — one side deletes the aggregate (a `*Deleted` event / branch tombstone)
   while the other modifies it. The aggregate is in conflict; a merge must never silently
   resurrect a `main`-deleted entity or silently discard a `main` edit to a branch-deleted one.
3. **Create vs. create** — both sides independently create an aggregate that resolves to the same
   identity (e.g. same GEDCOM xref). Treated as a conflict pending review rather than a blind
   double-insert.

Non-`*Updated` structural events (e.g. link/unlink child, add/remove marriage) are compared at
the granularity of the relationship they assert: the same relationship changed divergently on
both sides is a conflict, following the same "incompatible change to the same target" rule.

A field/target changed on only one side (the other side untouched since `base_position`) is **not**
a conflict — it merges cleanly. Any conflict requires review before the merge can complete.

Conflict detection is computed from the **event log plus the base position alone** — it does not
depend on the read-model scoping mechanism (2A). This keeps merge/review logic (#55) decoupled
from the projection design.

### Interaction with snapshots and rollback (coordinates with #624)

Snapshots and branch base points are the same primitive — a named pointer to a global `Position`
— so they compose cleanly:

- A snapshot taken *on a branch* points to `(branch_id, position)`; on `main` it points to
  `(main, position)`, i.e. today's behavior. (Delivered by #839 — see *Implementation Note —
  branch-scoped snapshots and compare to now* below.)
- **Rollback** to a snapshot is a read/compare operation over positions and, under the overlay
  model, is naturally scoped by `branch_id`. *Entity* rollback (restore points and
  `Rollback*`) is nevertheless kept **mainline-only** — see *Implementation Note — entity history
  and rollback on a branch* below (#824).

This ADR did **not** change how snapshots are created. It surfaced a coupling that **#624** had
to resolve: `SnapshotCreated` existed and decoded (ES-007) but was never emitted —
`SnapshotService.CreateSnapshot` wrote directly to the `SnapshotStore`, bypassing the
event-sourced pipeline. The recommendation recorded here was to route snapshot creation and
deletion through the event pipeline.

#### Implementation Note — snapshot event model (#624, delivered)

The recommendation was adopted. Snapshots are now event-sourced, exactly like the branch registry:

- **`CreateSnapshot` / `DeleteSnapshot` are commands** on `command.Handler`, not query-service
  methods. They append `SnapshotCreated` / the new `SnapshotDeleted` on the snapshot's own stream
  (stream type `snapshot`, the snapshot id as stream id) on `repository.MainScope`.
- **The registry is projection-written.** `projectSnapshotCreated` upserts the row and
  `projectSnapshotDeleted` drops it, so rebuilding the projection reconstructs the registry — the
  property a directly-written store could never have. `SnapshotStore` gained `Upsert` (all three
  backends) for idempotent replay, and a replayed delete against a missing row is a no-op.
- **The marker never perturbs what it marks.** `CreateSnapshot` reads the log head *before*
  appending, so the snapshot's `Position` excludes its own creation event. This is the answer to
  the chicken-and-egg the issue raised, and it matches how `CreateBranch` pins a base position.
- **Snapshot events are hidden from the change log.** The history event-type table excludes both
  types: they are audit records on the log, not genealogical changes, and a snapshot comparison
  reads a range that contains one of the two markers. Since #739 the exclusion is applied in the
  store for the global history, so it no longer under-fills pages or inflates `total` — see
  [HISTORY-EVENT-TYPES.md](../HISTORY-EVENT-TYPES.md), which records the mapped-or-excluded
  decision for every event type, including the branch lifecycle events.

**Branch-scoped snapshots — delivered by #839.** Until #839 the bullet above ("a snapshot taken *on
a branch* points to `(branch_id, position)`") was not implemented: the `snapshots` table had no
`branch_id` column, and both commands refused on a branch-scoped handler with
`ErrSnapshotNotBranchScoped` rather than record a branch snapshot as a mainline one. The registry
now carries the branch and that refusal is gone; see *Implementation Note — branch-scoped
snapshots and compare to now*.

**Snapshots created before #624 — backfilled by #680.** Rows written by the old direct-store path
carry no `SnapshotCreated` event. `myfamily rebuild` logs one for each, with the snapshot's original
creation time, before its reset, so the registry rebuilds from the log for every snapshot (see
[ADR-006](./006-schema-evolution.md)). Deleting such a snapshot before a rebuild has logged it works: `DeleteSnapshot` reads the
snapshot's stream (`ReadStream`, then `scanSnapshotStream` over its mainline events), finds version
0 because the stream has no events, and appends the tombstone with `expectedVersion` -1 (a new
stream).

## Entities that stay main-only

Branch scoping is a bounded set, not a migration in progress. Three different reasons keep a
read-model entity on `main`, and they must not be confused:

- **Pending** — the entity is destined for a `branch_id` and simply has not been done yet. The last
  sub-issue of [#676](https://github.com/cacack/my-family/issues/676), the GPS artifacts
  ([#760](https://github.com/cacack/my-family/issues/760)), is delivered, so no #676 entity is
  pending. (Media metadata, [#759](https://github.com/cacack/my-family/issues/759), is delivered
  too; its file bytes are shared by design, not pending — see the implementation note below.)
  Snapshots were pending too, though not as a #676 sub-issue: #624 made them event-sourced, and
  #839 gave the registry its `branch_id` (see *Implementation Note — branch-scoped snapshots and
  compare to now*). **Brick walls are pending now**: [#802](https://github.com/cacack/my-family/issues/802)
  made them event-sourced (below), so scoping them is ordinary follow-up work under #676.
- **Blocked** — branch scoping is neither scheduled nor ruled out, because a prior question has to
  be answered first. No entity is blocked now. Snapshots were here until
  [#624](https://github.com/cacack/my-family/issues/624) made them event-sourced, and brick walls
  until #802 did the same for them.
- **Decided** — the entity will not gain a `branch_id` at all. That set is fixed here.

### The decided set

**Submitter**, **Repository**, **RepositoryExternalID**, **LDSOrdinance** and the **place facts**
are permanently main-only. Place facts joined the set through ADR-009; see the amendment below.

Submitters, repositories and their external identifiers are *file-* and *archive-level metadata* —
who supplied a GEDCOM, which archive holds a source document, and what that archive calls it. They
describe the provenance of the dataset and the identity of real-world institutions, not a
genealogical claim. LDS ordinance records are sacramental records transcribed from an external
authority. None of them is an artifact a **research hypothesis** forks: a branch exploring "was Mary
the daughter of John?" does not produce a competing version of an archive's street address, and a
branch that changed one would be asserting a fact about the world rather than about a family.

The cost side is the same as for any branch-scoped entity, and it buys nothing here: a `branch_id`
column, a composite `(id, branch_id)` primary key, a `branch_id`-leading index, overlay resolution
on three backends, tombstones, a manual cascade in every Delete method, and triplicate cross-backend
tests — for no expressible research use case.

**The decision is reversible.** The pattern is mechanical, so if a real use case appears the work is
ordinary rather than exploratory. This section is the place to revisit it; changing it means
amending this ADR, not silently adding a column.

**Amendment (ADR-009): place facts join the set.** The facts a place record holds (name,
coordinates, form, parent, external IDs and aliases) are main-only for the same reason: they
describe the world, not a hypothesis. Which place a record names is that record's own place text,
which is branch-scoped already, so the list of places in use still follows the overlay. See
[ADR-009](./009-place-data-model.md), section 6.

**Amendment (#1893): user-entered historical events join the set.** A historical event a user
enters (a mill fire, a county flood) and a bundled event hidden for the tree are local context for
every line of research, not a claim about a family, so they are main-only for the same reason as
the place facts ([ADR-012](./012-historical-events.md) §4). A branch's timelines show main's.

### Brick walls — event-sourced, branch scoping pending

**Decided in [#802](https://github.com/cacack/my-family/issues/802): brick walls are event-sourced.**
Marking a person as a brick wall is a research assertion about that person, the kind of claim the
event log exists to record, so it belongs in the audit trail ADR-001 promises for every other
mutation. This follows the precedent [#624](https://github.com/cacack/my-family/issues/624) set for
snapshots (emit the events, let a projection write the read model); unlike a snapshot, a brick wall
is not a position marker that could live outside the log as a ref.

- **Events.** `BrickWallSet` and `BrickWallResolved` live on the **person's stream**. Each states the
  whole brick wall (note and since, plus resolved-at for a resolution), so the latest one fully
  determines the person's status and neither depends on the other being replayed first. They are
  decoded (ES-007), projected onto the person's row (PR-004), and shown in the person's history.
- **Commands.** `SetBrickWall` / `ResolveBrickWall` are command handlers; the read-model store has no
  brick-wall write any more, only `GetBrickWalls`.
- **Backfill.** A database from before #802 holds brick walls only in the read model.
  `myfamily rebuild` logs each one the person's main stream does not carry yet, as a `BrickWallBackfilled`
  event keeping its original times, before it resets the read model, so the replay restores it —
  the same pattern as the #1251 backfill of imported coordinates and EXIDs. Like
  `ImportedValuesBackfilled`, it is research metadata for merge and drift (it changes no data, so it
  never reads as main editing a person a branch deleted) and is left out of history.

**Still main-only, now as a pending entity.** The events are not on the BR-006 allowlist, so a
branch-scoped handler refuses them, and the endpoints ignore `?branch=`. Branch scoping them is an
ordinary follow-up under [#676](https://github.com/cacack/my-family/issues/676): the `branch_id` +
overlay + tombstone + cascade pattern, the allowlist entry and the `MainlineNotice.svelte` coverage
change together. Until then a branch row of a person copied from main keeps the brick wall it was
copied with. Sub-issue A ([#756](https://github.com/cacack/my-family/issues/756)) had already
constrained the mainline brick-wall writes to mainline rows (BR-003); the projection keeps that by
writing only the row of the branch it is given, which is always main today.

**Snapshots were in the same state, for the same reason, until #624.** `SnapshotService.CreateSnapshot`
used to write straight to the `SnapshotStore`, so `SnapshotCreated` decoded but was never emitted.
#624 routed creation and deletion through the event pipeline (see *Implementation Note — snapshot
event model*, above), which unblocks branch scoping: a snapshot now has events a `branch_id` can tag.
Snapshots therefore moved from blocked to pending, and #839 then delivered the `(branch_id,
position)` registry, so `docs/INTEGRATION-MATRIX.md` now marks their Branch column ✅.

## Consequences

### Positive

- Branches are true event-stream forks with **zero data copying** — only deltas are stored, on
  both the log and the read model.
- ES-002 and the ADR-003 sync-projection model both remain intact; branch scoping is an
  *extension* (one added dimension), not a second architecture.
- `main` as a reserved id means one uniform code path — no branch-vs-not special-casing.
- Dual-DB parity is preserved: `branch_id` is an identical column addition in PostgreSQL and
  SQLite.
- Merge and conflict logic key off the event log + base position, so #55 is decoupled from the
  read-model design.

### Negative

- **Every read-model query and projection handler becomes branch-aware.** This is the bulk of
  #669's work — broad but mechanical, and done once across both stores.
  - Mitigation: default the scope to the reserved `main` id so all existing (non-branch) call
    sites behave unchanged. Both schemas add `branch_id` with a `MainBranchID` default, so
    existing read-model rows *and* existing event-log rows backfill to `main` on migration — no
    data rewrite, and BR-001 holds for historical events.
- **Branch deletes require a tombstone convention** so a deleted-on-branch entity is not
  resurrected by the `main` fallback.
  - Mitigation: the tombstone shape is specified above (a branch shadow row with `deleted = true`);
    treat it as a first-class projection case (parallels PR-003).
- **Live-overlay semantics can surprise** a user who expects a frozen snapshot of `main`.
  - Mitigation: the semantic is documented here and surfaces in the branch UI (#94, delivered in
    #837): the create dialog, the branches page and the branch banner's help explain it, and the
    banner and each active branch card show how far `main` has moved since the fork ("main changed
    N times, K on entities this branch touched", linking to compare). The counts come from
    `GET /branches/{id}/drift` and `GET /branches?include_drift=true`, backed by one set-based,
    capped `EventStore.CountMainDrift` query rather than a full compare. Like compare and history,
    the counts skip research metadata (branch and snapshot events) and the `GedcomImported` summary
    record. The banner re-reads them after each successful write to the branch and when the tab
    regains focus. The `base_position` remains available for explicit as-of comparison.

### Neutral

- Storage grows with branch *activity*, not branch *count* — consistent with the event-sourcing
  storage profile already accepted in ADR-001.
- The reserved-`main`-id constant becomes a small piece of shared vocabulary across domain,
  repository, and query layers.

## New Invariants

This ADR introduces the **Branch (BR)** invariant category — **BR-001 through BR-006**, covering
`branch_id` tagging with a reserved `main`, append-only branch events on the shared log,
`branch_id` read-model rows with copy-on-write overlay + tombstones, non-rewriting merges,
per-`(stream_id, branch_id)` optimistic versioning, and the branch-aware event-type restriction on
branch-scoped writes. Their canonical text and verification methods live in
[ARCHITECTURAL-INVARIANTS.md](../ARCHITECTURAL-INVARIANTS.md) (the single source of truth for
invariants, cited by ADRs rather than restated in them).

## Implementation Notes (for #669 / #670 / #55)

- **#669** — add `branch_id` to read-model tables in **both** `repository/postgres/` and
  `repository/sqlite/`; thread a branch scope (defaulting to reserved `main`) through query
  services and projection handlers; implement the shadow-row + tombstone resolution in the read
  path. Add all three lifecycle events — `BranchCreated`, `BranchDeleted`, **and `BranchMerged`** —
  to `DecodeEvent()` (ES-007) and projection handling (PR-004); the `BranchMerged` projection
  applies the `active → merged` status transition and triggers the affected read-model rebuild.
  **Performance
  constraints (load-bearing — get these right up front, they are expensive to retrofit once
  `branch_id` is threaded through both backends):**
  - **The overlay must resolve in one set-based query, never per-row (N+1).** List/search/tree
    queries — the ones ADR-003's projections exist to keep cheap — must fetch the branch overlay
    in a single statement, e.g. `SELECT DISTINCT ON (id) * … WHERE branch_id IN (:branch, :main)
    ORDER BY id, (branch_id = :branch) DESC` on Postgres, with an equivalent window-function /
    correlated-subquery form on SQLite. Both backends require a composite index `(id, branch_id)`.
    The same holds for a known *set* of ids: `GetPersonsByIDs`, `GetFamiliesByIDs`,
    `GetSourcesByIDs` and `GetCitationsByIDs` resolve the overlay for every id in one statement
    (the id set bound as a single `uuid[]` / JSON-array parameter), so a response that names many
    entities — history, branch compare, merge conflicts — pays one query per entity type (#697).
    Branch compare names the branch's own changes, and merge conflicts their entities, through the
    branch overlay; an id the branch does not resolve (one it deleted) is looked up once more on
    `main`, in one further batched query per entity type, so a branch-scoped response pays at most
    two per type — still independent of the number of entries.
  - **Caching cannot mask overlay cost.** Because the overlay is *live* (§The model), any `main`
    write can change any open branch's read of an untouched entity, so branch views are not
    cache-stable; the SQL path itself must be fast per request. Don't invest in a read-through
    cache as the mitigation.
- **#670** — commands + handlers for branch create/delete emitting `BranchCreated` /
  `BranchDeleted`; branch-scoped writes tag events with the branch id; compare = diff branch
  events vs `main` after `base_position`.
- **#55** — merge = replay branch-only events onto `main` (batched, provenance-preserving,
  idempotent — §Merge) + emit `BranchMerged`; conflict detection per the three classes above;
  reviewable diff from the same event comparison. **Conflict detection must scope its scan to the
  aggregates the branch actually touched**, not the whole global tail: derive the branch's set of
  `stream_id`s first (bounded by branch size), then read `main` events for just those streams
  after `base_position`. This needs an index on `(stream_id, position)`; a naive `ReadAll`-style
  full-tail scan grows with *all* `main` activity and is re-paid on every compare/merge call.

## Implementation Note — SQLite event-store migration (#670, delivered)

Making optimistic versioning per-`(stream_id, branch_id)` (§The model) required replacing the
`events` table's `UNIQUE(stream_id, version)` with `UNIQUE(stream_id, branch_id, version)`. SQLite
cannot alter a constraint in place, so this shipped as the **12-step table rebuild** SQLite
documents for exactly this case: detect the legacy constraint in `sqlite_master`, then in one
transaction create the new table from the shared DDL, copy every row with explicit column lists,
verify the row count, drop, rename, and recreate the indexes. It runs once, automatically, on the
first open of a pre-#670 database and logs a single line. PostgreSQL needs no table rebuild, but the
swap is not atomic either: it **drops** the old `UNIQUE(stream_id, version)` constraint and the old
`idx_events_stream_version` index, then **creates** the composite
`idx_events_stream_branch_version`. Operators should expect a brief window with neither uniqueness
rule in force, not an in-place replacement.

This is a **deliberate divergence from how #669 handled the analogous read-model change**, which
detects the stale schema and refuses to start. The read model is derived data and can be dropped
and re-projected, so refusing is recoverable; the event log is the source of truth and cannot be
regenerated, so a detect-and-refuse guard there would permanently lock every existing SQLite
install out of branches with no path forward. The rebuild is the only option that preserves
ES-002 while letting existing installs adopt branches.

Both halves of that contrast were inputs to **#680**, which settled the general strategy in
[ADR-006](./006-schema-evolution.md): a read-model schema version with a fail-fast `myfamily
rebuild`, and event upcasting on decode. This ADR records one concrete case where the event store
needed real migration discipline and got a hand-written one.

## Implementation Note — merge (#55, delivered)

Merge shipped as `Handler.MergeBranch` (`internal/command/branch_merge_commands.go`) over a plan
built by `BranchService.PlanMerge` (`internal/query/merge_conflicts.go`), exposed as
`POST /branches/{id}/merge`. The invariant it upholds is BR-004, whose canonical text and
verification live in [ARCHITECTURAL-INVARIANTS.md](../ARCHITECTURAL-INVARIANTS.md). Four things
departed from §Merge as written and are recorded here. An interrupted replay is finished by
`Handler.ResumeMerge` / `POST /branches/{id}/merge/resume` (#685, delivered — see "Resuming an
interrupted merge" below).

**The atomic guard is the branch's own version constraint, not a status CAS.** §Merge asks for an
atomic compare-and-set on `active → merged`. The implementation gets that for free from a
mechanism this ADR already introduced: `BranchMerged` is appended to the **branch's own stream**,
at the version the request observed, before anything is written to `main`. Per-`(stream_id,
branch_id)` optimistic versioning (BR-005, `UNIQUE(stream_id, branch_id, version)`) makes that
append the CAS — two concurrent merges observe the same branch version, both attempt the append,
and exactly one succeeds; the loser gets `repository.ErrConcurrencyConflict`, surfaced as
`command.ErrMergeAlreadyClaimed` (HTTP `409 merge_already_claimed`), having written nothing to
`main`. The registry row is written by the projection (`MarkMerged`), never by a direct store
call, so a projection rebuild reconstructs the merge record — the same rule branch create and
delete follow. A sequential retry against an already-`merged` branch is refused earlier still, by
the status guard, as `409 branch_not_active`.

**The claim and the replay are NOT one transaction — bounded, and since #685 recoverable.** §Merge asks for the
CAS, the replay, the reprojection, and the `BranchMerged` emission to run *in a single
transaction*. They do not, because the codebase has no cross-store transaction facility:
ADR-003's synchronous projections commit per-append, and the event store and read-model store are
separate interfaces with no shared transaction handle. The failure mode is therefore real and
observable: if a replay append or projection fails partway, the branch is already `merged` while
`main` carries only some of the branch's entities. The merge itself does not retry or roll back;
the state is finished by resuming (below). Three things bound the damage:

- Replay issues **one `Append` per stream**, not per event, and the SQL backends wrap an `Append`
  in a transaction — so the failure granularity is a whole entity, never a half-applied one.
- The returned error names the stream that failed, and how many events *and* how many streams had
  already reached `main` — each against its own total — so the resulting state is diagnosable
  rather than silent.
- It is a distinct sentinel (`command.ErrMergePartiallyApplied`, surfaced as
  `500 merge_partially_applied`) rather than a generic failure, because it is the one merge outcome
  a client must not retry: the branch is terminal, so a retry returns `409 branch_not_active`,
  which is not evidence the merge completed. `GET /branches/{id}/compare` still works on a merged
  branch and is the way to see what actually landed; `POST /branches/{id}/merge/resume` is the way
  to finish it. Since #830 the branch itself says so: `GET /branches/{id}` (and the list and the
  comparison) carries `merge_state: complete | incomplete` and, when incomplete, the entities a
  resume would still act on, named, with the reason each is pending. It is computed by the resume's
  own read halves, so it **writes nothing**: the replay plan (`inspectResume`) for the entities
  still to replay, and the read-model repair's check (`planReadModelRepair`, plus the citation-count
  check `citationCountsOff`) for entities already in `main`'s log whose read model is behind it —
  an append that landed and whose synchronous projection then failed, which `MergeBranch` also
  reports as `merge_partially_applied`. Those are pending as `needs_repair`, so a merge that
  stopped at a projection failure never reads as complete. A finished merge runs no replay plan and
  is remembered against the event log's head, so re-reading it (the branch list does, for every
  merged branch) costs one head read until something is appended. The memo is keyed on the global
  head, not the branch's own streams, because other writes (a citation of a cited source, a person
  merge) change the verdict too; a recompute after an append scans `main`'s log once for the whole
  replay set and reads the cited sources and their citation counts in one batched statement each
  (`CountCitationsBySource`), so its cost does not grow with the number of cited sources. A branch
  whose state cannot be read (a replay set the resume itself refuses) reports
  `merge_state: unknown` rather than failing the list or the branch page; its resume names the
  problem.

**Resuming an interrupted merge (#685, delivered).** `Handler.ResumeMerge`, exposed as
`POST /branches/{id}/merge/resume`, completes the replay append-only (ES-002): it appends only the
branch events not yet on `main` — plus, when the caller had to decide something, one decision record
on the branch's own stream — and never rewrites or removes anything. It needs no transaction, because
both halves of what it must know are durable in the log:

- **What landed is derived from `main`.** The replay re-appends each branch event *decoded*, so the
  domain event's own payload id (`BaseEvent.ID`) travels with it onto `main`. Resume reads `main`'s
  events on the replay set's streams after the claim's `MergedAtPosition` — one set-based, paged
  `ReadStreamsForBranch` scan, not a read per stream — and a stream whose branch events' ids are
  all present is already replayed. One `Append` per stream is atomic on every backend, so a stream
  is wholly there or not at all; a half-present stream cannot come from an interrupted merge and
  is refused rather than guessed at.
- **What remains is recorded on the claim, and on any resume that decided something.** `BranchMerged` now carries `ReplayStreamVersions`:
  every stream the merge will replay, mapped to its #698 pin (`main`'s version when the verdict was
  computed). A stream the branch touched but absent from the map was resolved to `main`. So the
  per-stream resolutions and the staleness pins survive the request that chose them, in the log.
  The field is deliberately not `omitempty`: an empty plan is stored as `{}` and decodes non-nil,
  while a claim written before #685 has no key and decodes nil — "replay nothing" and "plan not
  recorded" are different facts. A resume that decides streams appends `BranchMergeResumed` to the
  branch's own stream **before replaying anything**, carrying the whole updated plan (a stream
  resolved to `main` dropped, a stream resolved to `branch` re-pinned to the version the caller
  reviewed) plus the resolutions themselves for audit; the latest such record replaces the claim's
  plan. It is a lifecycle marker like `BranchMerged` — excluded from replay and diffs, handled in
  `DecodeEvent` (ES-007) and, as a no-op, in the projector (PR-004) — and its append asserts the
  branch stream's version, so two resumes cannot both record decisions
  (`409 merge_resume_concurrent`). The same 409 is returned, with a message naming the real cause,
  when the rival write was an outcome edit — the one other write a merged branch accepts (#835).

A remaining stream is replayed automatically only when `main` still sits at its pinned version —
the same guarantee the original attempt ran under, re-asserted at append time by the shared
`replayStream`. Otherwise (a mainline write landed on it after the claim, which is exactly the
residual staleness window below; `main` deleted the entity or merged it away since the claim; a
pre-#685 claim with no plan; or a replay that would now leave `main` referencing a person it no
longer has, or break an evidence, media-owner or GPS rule — see below and *GPS on resume* in the
#760 note) resume refuses with
`ErrMergeResumeNeedsResolution` (`409 merge_resume_needs_resolution`), **writing nothing**, and
lists the streams. The caller reviews them with `compare` and resumes again with a resolution per
listed stream: `branch` replays over `main` as it now stands (asserting *that* version, so a
further write still trips the guard), `main` leaves the entity as `main` has it — the deliberate
roll-forward. `branch` is a `400` for an entity `main` has removed since the claim — its stream
ends in a delete, `main` merged the person into another (`PersonMerged` writes only to the
survivor's stream, so the merged person's stream still sits at its pin), an association lost a
person to the delete cascade, or a citation, media item or GPS artifact lost its source, owner or
subject the same way — for the reason `MergeBranch` offers only `main` on a main-side
delete: replaying edits onto an absent row appends them after its removal and restores nothing. A
resolution for any stream the claim or an earlier resume already decided is a
`400` (unless `main` has since moved that stream again; see below): a second request must not
quietly re-decide what the first one reviewed. That rule needs the
decision itself in the log, not just its effect: a `main` decision's effect is the *absence* of
replayed events, which a later resume cannot tell apart from "not yet replayed", so without
`BranchMergeResumed` the next resume would find the stream stale again, ask again, and accept
`branch`. Because the record lands before the replay, a resume interrupted after deciding leaves the
decision in force and the next resume carries it out without asking.

The third case exists because `main` can remove a person after the claim without touching any
stream the plan pinned: a branch that links `main`'s person P into `main`'s family F leaves P
unlinked on `main` until F replays, so `main` may delete P (or merge P away) in the interruption
window. F is not stale — `main` never wrote to it — so the plan would replay it automatically,
and the dangling-reference check (below) would refuse that replay on every attempt, with no
resolution accepted for F because it was "already decided". Resume therefore runs the
dangling-reference check over the streams the plan would replay *before* deciding which need the
caller and lists any stream that fails it as pending. A person counts as present if `main`'s read
model has them, or if a stream already on `main` or still to be replayed (not resolved to `main` by
this very request) *creates* them and `main` has not removed them since. Merely replaying a
person's stream does not count: when the branch both edited and linked P, P's stream of edits
replays onto a person `main` merged away without bringing them back, so without this rule the
resume would report success over a phantom child. Such a P is itself pending (removed on `main`),
and so is F. A
`main` resolution rolls the merge forward without it, recorded like any other decision; `branch`
is refused as a dangling reference. The check then runs once more over the final decision, and
also over the streams *already* on `main`: a `main` resolution may not exclude a person the branch
created whom a landed stream references and `main` lacks (reachable only from a pre-#685 claim, where the branch created
both the family and the child and only the family landed). Only this request's own resolutions are
checked against landed streams; a person `main` itself removed later is `main`'s change, not the
resume's to refuse. Every refusal — pending, dangling, concurrent — comes before the first write,
including the read-model repair below, so a `409` has written nothing at all.

**Evidence on resume (#758).** A resume applies the same two evidence rules `MergeBranch` checks
before its claim (`collectEvidenceBlockers`), on the same terms as the person references above.
Its replay set is put in the merge's evidence order (`orderEvidenceForReplay`: sources that survive
the replay first, sources it deletes last), so a resumed merge continues the original order — the
remaining citations find their sources on `main`, and a doomed source's delete lands only after
every citation has left it. A stream the plan would replay automatically is listed as pending when
it is a citation whose *final* source `main` will not have (deleted on `main` after the claim, or
excluded by this request's `main` resolution) or a source delete that would cascade onto a citation
`main` still has (typically one `main` added after the claim). A source counts as one `main` will
have if a stream already on `main` or still to be replayed carries it and does not delete it —
unless `main` removed it since the claim — or otherwise if `main`'s read model has it. `main` rolls
such a stream forward without it; `branch` is refused as a dangling reference. The final decision is
checked again, and a `main` resolution may not exclude a source the replay creates while a citation
already on `main` cites it (reachable only from a pre-#685 claim).

**Media on resume (#759).** The merge's media-owner rule is part of the same shared check
(`checkEvidence`), so a resume applies it on the same terms: a media upload the plan would replay
automatically is pending when its owner (person, family or source) will not exist on `main` when it
lands — `main` deleted it after the claim, this request resolves the stream that creates it to
`main`, or a stream already on `main` deleted it (an owner-deleting stream counts as deleting
*after* the upload only while it is itself still to be replayed). `main` rolls such a stream
forward without it; `branch` is refused as a dangling reference, and a `main` resolution may not
skip the stream of an owner `main` does not have while an upload already on `main` is attached to
it — a stream that creates the owner, and equally one that creates *and* deletes it, whose delete
the replay order (upload first) counts on to cascade the item away. The owner checked is the one
`main`'s row names (a person merge on `main` moves the item to the survivor); an item `main` has
since deleted, or cascaded away with an owner it had, leaves nothing to orphan, so deleting the
item on `main` is the other way out. The reverse
rule holds too: an auto-planned owner delete is pending while `main` has an item of that owner it
wrote to after the branch's delete — typically one uploaded during the interruption — and `main`
rolls it forward without the delete, keeping both. Landed
detection is the usual payload-id scan, and a media stream's `main` row is read with `GetMedia`,
never the bytes. The read-model repair follows the version rule — every media projection writes the
row, version included, in one save — and cannot copy or lose file bytes: it projects `main`'s own
events onto `main` only, the only events carrying bytes are `MediaCreated` and the mainline-only
`MediaContentAttached` and `MediaThumbnailRegenerated` (whose bytes are `main`'s own, in `main`'s log), `MediaUpdated` re-saves metadata with nil bytes (which keep what is stored),
and no branch row is written beyond the byte release every mainline save of a merged upload makes
(the branch's origin row drops its now-duplicate copy) and the content-fact copy onto branch rows
while `main` holds the bytes (see the media note below). A missing media row counts as removed for a reason the log
explains when its owner's `main` stream ends in a delete (the owner→media cascade writes nothing to
the media stream), following a person owner through any person merges `main` recorded since; a
pending edit of such an item resolves only to `main`, and a landed upload is not resurrected. One
case needs a step beyond re-projection: a landed upload whose projection failed and whose owner
person `main` then merged into a person it still has. `PersonMerged` would have moved the item to
the survivor, and that transfer is not in the media stream, so re-projecting the stream alone would
attach it to the merged-away person. The transfer is fully determined by `main`'s log, though, so
the repair re-projects the item and then re-links its row to the final survivor (following any
later merges) — the same save `PersonMerged` makes, version and bytes untouched — and the landed-owner
check treats the item as that survivor's. The scan for merges is repeated after the re-link, so a
merge of the survivor recorded meanwhile is followed too. No rebuild (#680) is needed.

A claim written before #685 has no plan, so its first resume must decide every stream not yet on
`main` — including, for a merge that in fact finished with claim-time `main` resolutions, streams
the original request already declined. The log cannot distinguish those from unreplayed ones, so
the operator should check `compare` before answering; once answered, the answer is final like any
other.

"Final" is exact for a `main` decision: the stream leaves the plan and no later resume offers it
again. A `branch` decision instead re-pins the stream at the version `main` had when it was made,
and the plan vouches for the replay only while `main` is still at that version. If `main` writes to
the entity again (or removes a person its replay references) before the replay lands — the
decision's replay was interrupted, or lost the staleness race — that write was never reviewed, so
the #698 guard's reasoning applies afresh: the stream is pending again and a new request may decide
it either way. Keeping the old `branch` decision would silently override the unreviewed write.

Resume is idempotent: after completion it appends nothing and reports `replayed_event_count: 0`.
Concurrent resumes cannot both append a stream, because `replayStream` now passes the version it
read to `Append` unchanged — including `0` for a stream `main` has never seen, which asserts "no
prior events" — instead of translating `0` to the `-1` sentinel that switches the optimistic check
off. A resume that itself fails is reported as `500 merge_partially_applied` again, and resuming
again is the remedy. A claim whose registry projection never landed (branch still reads `active`)
is repaired by resume exactly as by `claimMerge`, then resumed — unless the branch was written to
in that window (an event after the claim's `MergedAtPosition`), which the recorded plan never
considered, so resume refuses rather than replay or drop it. An archived branch is refused
(`409 merge_not_claimed`), as is a branch never claimed.

**The read model is completed too.** If an earlier attempt's `Append` landed but its synchronous
projection then failed, the stream counts as replayed — appending its events again to re-drive the
projection would duplicate them — and `main`'s read model is behind the log for that entity. The
repo has no read-model rebuild command yet (#680), so resume repairs it itself: for every
already-replayed stream it compares `main`'s read-model version with `main`'s stream version. Every
projection handler for the branch-aware event set a branch can carry (BR-006: person, family and —
since #757 — association streams, since #758 source, citation and note streams, and since #759
media streams) writes the
aggregate's version as its last step, so a row behind the log is re-projected from the first event
past its version; re-running an event whose projection stopped midway is safe because its writes are
upserts and deletes, and the counter it bumps is part of the final write that did not happen. A
missing row is re-projected from the start unless the log explains its absence (the stream ends in a
delete; `main` merged the person away with `PersonMerged`, which writes nothing to the merged
person's stream; an association's person is gone from `main`, whose delete cascade removes the
row without writing to the association's stream; a citation's source was deleted on `main`, whose
cascade removes the citation the same way; or a media item's owner was, likewise — see *Media on
resume*). Repaired streams are reported in
`reprojected_stream_ids`; a resume after that finds nothing behind.

The one evidence write outside that version rule is a source's `citation_count`, which the citation
projections *step* in a save separate from the citation row: `CitationCreated` saves the citation
(version included) and then bumps the count, so a failure between the two leaves a citation level with
the log over a count one short; a re-point or delete steps counts before its own save, so re-running
one that failed at the save would step them twice. Neither is repairable by re-running events, so once
the replay is done the resume recounts, from `main`'s citations, the count of every source a citation
stream of the replay set on `main` has ever cited (and of every such source stream), and sets it
absolutely — correct whatever order the log's events landed in. A citation whose source needed it is
reported in `reprojected_stream_ids` too. The recount re-checks after writing, like the repair: a
racing citation projection shows up as a count that disagrees again, and a racing `SourceUpdated` its
save overwrote as a row behind the log, which is re-projected forward.

The repair takes no lock and appends nothing, so it can run alongside another resume's repair or a
mainline write to the same entity. Most projections set the row's version outright, so re-running
an *old* event after a newer one was projected would roll the row back — version and fields. The
repair therefore never applies an event the row already reflects: it re-reads the row before each
event and skips any at or below the row's version. That leaves only the instant between that read
and the projection's own save, so before reporting a stream repaired it reads the row and `main`'s
stream version once more and, if a racing write slipped into that instant and was rolled back,
re-projects the missing tail from the log (a bounded number of times, then `500
merge_partially_applied`: resume again). A row that disappears during the repair is not re-created;
the next resume classifies it. The dangling-reference check also counts a person created by an
already-replayed stream as present, since the creation is on `main` in the log, unless the log
shows `main` removed them since. The fault-injection
coverage is `internal/command/branch_merge_resume_test.go` and
`internal/command/branch_merge_resume_refs_test.go` (memory: dangling references, racing repairs,
associations), `internal/command/branch_merge_resume_evidence_test.go` (memory: evidence order,
evidence rules, citation-count recount, cascaded citations) and
`internal/integration/branch_merge_resume_test.go` plus `branch_merge_resume_evidence_test.go`,
which drive an interrupted
merge and its resume over HTTP against memory, SQLite and PostgreSQL — including a resume-time
`main` decision that a later resume must neither re-ask nor reverse, a family whose child `main`
deleted after the interruption, a replay whose projection failed after its append committed, a
merge carrying sources and citations (a re-pointed citation and a source delete included) interrupted
mid-replay, a cited source `main` deleted after the interruption, and (#759,
`branch_merge_resume_media_test.go` in both packages) a merge carrying media uploads and edits
interrupted mid-replay, a media owner `main` deleted after the interruption, and a failed media
projection repaired with the shared bytes intact on `main` and the branch.

**The conflict verdict is pinned to the versions it was computed against (#698, delivered).**
`PlanMerge` runs once, and a mainline write landing before the replay was never compared with the
branch's events — so replaying over it would silently override it, the exact outcome §Conflict
definition exists to prevent. Three pieces close that:

- **Plan-time capture, taken *before* `main` is read.** `PlanMerge` records `main`'s current
  version for every stream in the replay set (`MergePlan.MainStreamVersions`), alongside the
  conflict list. The versions and the verdict travel together because the verdict only means
  anything relative to them.

  **The order of `PlanMerge`'s reads is load-bearing**, which is why it composes the two halves of
  the diff itself rather than calling `loadBranchDiff` the way `CompareBranch` does: branch side
  first (it names the streams to pin), then the pin, then `main`'s side. Pinning *after* reading
  `main`'s tail would make the pin strictly **newer** than the verdict — a write landing in that
  window would be baked into the pin while never appearing in the tail the classifier compared, so
  `current == planned` would pass and the branch would replay over an event nothing ever compared
  it against. That is #698 itself, in the one direction the guard cannot observe. Pinning first
  makes the same write read as `current > planned`, a refusal, and keeps the compared tail a
  superset of the pinned state. `TestMergeBranch_StalePlanRefusesWriteInsideThePlanningWindow`
  (`internal/command`) pins the ordering.

  The capture reads one row per stream the *branch* touched. A stream that is then **replayed onto
  `main`** costs two further reads — the pre-claim check, and the one `replayStream` already made —
  for three in total. A stream resolved to `main` costs only the capture: both the pre-claim check
  and `replayStream` skip it, since branch events that are never replayed cannot override a
  mainline write. The passes that do happen are inherent, not waste: the pre-claim check exists
  precisely to observe a version *fresher* than the capture, so it cannot reuse it. Batching each
  pass into one set-based read needs a batched stream-version read on the event store; #697 batched
  only the read-model name lookups, so that remains separate work, not this guard's. The capture is deliberately not exposed on `CompareBranch`'s response, and
  `CompareBranch` does not pay for it: it is merge-plan internals with no meaning in a read-only
  diff.

  Every replayed stream **must** carry a pin. A missing entry is refused
  (`command.ErrMergePlanIncomplete`), never defaulted to `0` — a stream `main` has never seen is
  legitimately pinned at `0`, so treating absence as zero would silently wave through exactly the
  create-vs-create shape the guard exists for. `PlanMerge` satisfies this by construction; the
  refusal guards any future plan constructor; #685's resume applies the same never-default rule to
  the plan recorded on the claim, where an absent stream means "resolved to `main`". The
  create-vs-create class itself is *not* pinned: a colliding create on `main` lives on a different
  stream by definition, so it has no version in the replay set. That class is inert in v0.12 (its
  gate never opens without branch-scoped GEDCOM import, an explicit non-goal of epic #54), so the
  gap is recorded rather than built for.
- **A pre-claim refusal.** `MergeBranch` re-reads those versions and refuses with
  `command.ErrMergePlanStale` (`409 merge_plan_stale`) if any moved. It runs *before* the claim, so
  a stale plan is an ordinary refusal — nothing written, branch still `active`, re-plan via
  `GET /branches/{id}/compare` and retry. Checking after the claim would instead strand the branch
  `merged` with nothing replayed, and the retry would get `409 branch_not_active`.
- **A replay-time assertion.** `replayStream` compares the same planned version against the
  `GetStreamVersion` read it already performs, so it costs nothing extra. It is what catches the
  residual window.

The guard is an **explicit version comparison, not delegated to `Append`'s optimistic
concurrency**. All three backends — PostgreSQL (the primary, per ADR-002), SQLite and the
in-memory test double — gate that check on `expectedVersion >= 0`, so the `-1` a
branch-created stream was appended with turned it off entirely rather than asserting "no prior
events" — leaning on `Append` would have left precisely the case where `main` *gains* a stream the
branch also created completely unguarded. (Since #685 the replay passes `0` rather than `-1`, so
`Append` now does assert an empty stream; the explicit comparison stays, because `Append` only
compares against the version the replay itself just read, never against the plan's pin.) It is also deliberately **broader than a conflict**: any
mainline write to a replayed stream trips it, including one the classifier would have cleared. Rerunning
full conflict detection per stream was considered and rejected (it doubles the scan cost and still
leaves a window), so the guard fails safe on movement. A false positive costs one re-plan, after
which detection has run against the new `main` and the retry succeeds.

**Residual window, and what it costs recoverability.** The pre-claim check is not a lock, so a
write can still land between it and a given stream's append. The replay-time assertion catches it,
but by then the branch is claimed, so it surfaces as the partially-applied state above
(`500 merge_partially_applied`, message naming the stale plan) rather than as a clean refusal. A
resume then reports that stream as needing a resolution rather than replaying it over the write.
Shrinking that last window needs the cross-store transaction the codebase does not have; a
merge-wide lock is not an option, as it contradicts the per-`(stream, branch)` design this ADR
rests on.

This does **widen** what reaches the claimed-but-not-replayed state. Before the guard only a store
or projection failure got there; now any mainline write to a replayed stream in that window does,
including one the classifier would have cleared. For a single-stream branch the outcome is: branch
`merged`, `main` untouched, and a `500` telling the caller not to retry. That is a real regression
in recoverability, accepted because the alternative is the silent override, and bounded rather than
fixed: the replay's error states **explicitly whether `main` was modified at all**, so an operator
can tell "claimed, nothing replayed, `main` untouched" from a genuine half-application without
inferring it from counts. Either state is finished by resuming (#685, above).

**Conflict detection, and why the create-vs-create scan is gated.** All three classes from
§Conflict definition are detected, as a pure function (`classifyConflicts`) over the two event
slices, keyed on each side's *final* asserted value per field so a branch that edits and reverts
does not conflict. Structural link/unlink is compared as a synthetic field
(`children[<person-id>]`), which lands it in the edit-vs-edit class rather than a fourth one.
Edit-vs-edit and delete-vs-edit are scoped to the streams the branch touched, as the
Implementation Notes above require. Create-vs-create **cannot** be: a colliding create on `main`
is on a different stream by definition, so the only place to find it is `main`'s tail — exactly
the full-tail scan those notes call out as the anti-pattern. The compromise is a **gate**: the
tail read is issued only when the branch created at least one entity carrying a GEDCOM xref, since
an xref is the only identity two independent creates can share. In v0.12 that gate never opens —
xrefs are assigned only by GEDCOM import, and branch-scoped import is a stated non-goal of
epic #54 — so the cost is not paid today, and the class is already implemented for the day it
can be.
A truncated scan (either side hitting the comparison cap) is not merged at all: the command
refuses with `ErrBranchTooLargeToMerge` (`409 branch_too_large`) rather than promote half a branch
against an incomplete conflict list.

**Merge purges the branch's read-model overlay — at claim time, before the replay.**
`projectBranchMerged` calls `PurgeBranch` immediately after `MarkMerged`, and the claim runs
*before* any event reaches `main` (§the atomic guard, above). So the ordering is: claim → purge →
replay, not "purge once the promotion is done". Spelled out because it changes what the
partial-failure state looks like: if the replay then fails, the branch's work is absent from the
branch overlay *and* from `main`'s read model, present only in the event log.

That is survivable, and deliberately so. The log is the source of truth (ES-002), it is what
`PlanMerge` reads, and it is therefore what a resumed merge (#685) replays from — recovery never
needed the overlay. Nor does the purge widen what a client can observe: a merged branch's
`?branch=` reads already 404 the instant `Status` flips, so the rows it deletes were unreachable
from the moment the claim landed.

The rationale for purging at all is that the branch's state now lives on `main`, making the
overlay a stale duplicate; the purge makes the API's existing "its isolated view no longer exists"
answer true rather than merely enforced at the edge. Keeping it inside the projection (rather than
as a step the merge command runs after a successful replay) is what keeps a projection *rebuild*
hygienic: a rebuild reconstructs every branch's overlay from the log, and it is `BranchMerged`'s
own projection that tears the merged ones back down. `GET /branches/{id}/compare` still works on a
merged branch because it reads the event log, not the overlay. This extends BR-003's existing
purge-on-`BranchDeleted` behavior to the other terminal status.

**Per-entity resolutions do not compose with cross-entity references.** Resolutions are keyed by
aggregate, but the branch's events reference each other *across* aggregates: `ChildLinkedToFamily`
lives on the family's stream and names a person on another, as do the partners a `FamilyCreated`
names or a `FamilyUpdated` sets, and so (since #757 made associations branch-writable) does
`AssociationCreated`, which names two. Excluding a person — which a
`main`-deleted conflict *forces*, since `main` is then the only offered resolution — therefore does
not exclude the family event that links them, and the projection writes that row unconditionally
(the branch-scoping work dropped the FK cascade that would once have caught it). Left alone, this
returns a successful merge while `main` gains a family child (or partner) pointing at a person it
does not have.
The merge refuses instead (`ErrMergeDanglingReference`, `409 merge_dangling_reference`), checked
before the claim: a replayed link or association must name a person `main` already has or that the
replay itself will create — a stream that only edits the person does not count, since `main` can
merge a person away without writing to their stream, which leaves the branch's edits conflict-free
but the person gone. Dropping the link silently was rejected as the same class of defect per-conflict
review exists to prevent. Unlink events, and a `FamilyUpdated` that clears a partner, are not checked — removing a person
`main` lacks is a no-op.

#758 put sources and citations on the allowlist, which opened two more shapes of the same class,
now refused by the same check (`collectEvidenceBlockers`). A citation lives on its own stream
and names a source on another. (1) A replayed citation whose *final* source — the last one a
`CitationCreated` or a `source_id` change in `CitationUpdated` set, unless the stream ends deleted
— must exist on `main` or be created and not deleted by the replay; otherwise `main` would gain a
citation of a source it does not have, with a blank title. (2) A replayed `SourceDeleted` is refused
while `main` has a citation of that source that the replay does not itself delete or re-point
elsewhere. The branch's own delete guard (`ErrSourceHasCitations`) only sees the branch's view, so a
citation `main` added after the fork would otherwise be deleted from `main` by the source→citation
cascade, with no `CitationDeleted` event and no conflict shown.

#759 put `MediaCreated` on the allowlist, which opened a third shape: a branch upload names its owner
(a person, family or source) on another stream, and the projection saves the media row without
checking that owner. A replayed upload whose stream does not end deleted is refused unless its owner
exists on `main` or is replayed — and a replayed owner that the replay itself deletes counts only
when its stream replays *after* the upload, so the owner's delete cascades the item on `main` as it
did on the branch. Otherwise `main` would gain a media item attached to nothing. For a person or
family owner the replay guarantees that order itself: `moveMediaBeforeOwnerDelete` moves the upload
ahead of the owner's deleting stream, so a branch that uploads to a person it created (or edited)
and then deletes that person merges — the upload lands and the delete cascades it. (A source
owner's delete already replays after every upload, since the evidence order puts deleted sources
last.) What is refused is an owner deleted by a stream that nonetheless lands first — on resume, a
delete already on `main` — or one deleted on `main` or excluded by a `main` resolution.

The owner→media cascade #759 added to `DeletePerson`, `DeleteFamily` and `DeleteSource` opened the
reverse shape, the media counterpart of (2): a replayed owner delete cascading onto an item `main`
has that the branch never saw (`checkOwnerDeleteOrphansNoMedia`). Media has no delete guard like
`ErrSourceHasCitations` — the branch's delete cascades every item the branch sees, and the overlay
shows it `main`'s items, including ones `main` added after the fork — so what the branch accounted
for is decided by the log: an item `main` last wrote to (uploaded or edited) *before* the branch's
delete event was in the branch's view and was cascaded there too, and replaying the delete
reproduces the branch's result. An item `main` wrote to *after* it — typically an upload made after
the branch deleted its owner — is refused, since the cascade would remove it from `main` with no
`MediaDeleted` event and no conflict shown. Items whose media stream the replay itself carries are
the replay's own business. A person `main` merged into the owner after the delete needs no rule of
its own: `PersonMerged` writes the owner's stream, which the conflict detection already shows. The
check is one owner-media listing and one set-based scan of the listed items' `main` histories per
owner-deleting stream. `ResumeMerge` applies both media rules with its pending semantics (see *Media
on resume* under the merge implementation note).

The items of a media group — the copies an import made of one OBJE record linked from several
owners — share their private mark (#1478): `UpdateMedia` marks them all, one `MediaUpdated` per
item's own stream. Resolutions are per stream, so a merge could replay the mark on one copy and keep
`main`'s on another (resolved to `main`, or lost to a conflict resolved the other way), leaving the
photo visible through the copy left public. The `media_group_splits_private` rule (#1676) refuses
that: for every group whose private mark the replay changes, it works out each item's mark after
the merge — the last mark its replayed stream sets, else `main`'s — over the items the branch and
`main` list, and blocks each replayed change against every item that would keep the other mark.
Items the merge leaves absent from `main`, its own or its owner's delete included (following the
replay's person merges to the owner that finally holds the item), are skipped, and
so is a change whose item will not be there. On a resume a stream already on `main` has `main`'s
current mark, read from `main`'s log, since `main` may have set it again after the stream landed.
The blocker names each copy with its owner, as copies usually share a title. A merge that changes no grouped item's mark
(a title edit) is never refused, even for a group `main` already holds out of step; resending the
mark on `main` repairs that. The fix is to include the other copy (offered when a `main`
resolution excluded it) or leave the changed copy out. `MergeBranch`, the precheck and `ResumeMerge`
apply the rule; a resume counts the streams already on `main` as replayed, so a pending stream the
caller resolves to `main` cannot split a group either.

**Every blocker is reported, and can be checked before merging (#831).** The reference rules above
do not stop at the first breach: `validateNoDanglingReferences` collects every one into a
`MergeBlocker` — the stream at fault, the entity it references (or would cascade onto), both named
as the branch sees them in one batched naming pass (`BranchService.NameEntities`), the rule broken,
and the one-step fix (`leave_out` the stream, or `include_referenced` when a `main` resolution of a
stream that would bring the entity back is what excluded it, and re-running the checks with that
stream included raises no blocker the current resolutions do not already have — so the fixes never
cycle: a branch-created family left out for a deleted partner strands a research log about it, and
the log's fix is to leave it out too, not to include the family and bring the partner blocker
back) — and refuses with all of them
(`MergeBlockedError`, still `ErrMergeDanglingReference`; the message stays the first blocker's). A
resume refuses the same way, suggesting `include_referenced` for a landed stream it can no longer
leave out. `POST /branches/{id}/merge/precheck` runs the same collection for proposed resolutions
and writes nothing, so the review lists the blockers, fixes them, and re-checks before the user
clicks Merge; with the same resolutions against the same `main`, the precheck and the merge agree.
The cascade rules report each offending row by repeating their limit-one `main` scan over the rows
not yet reported — one read per blocker, never one per listed row. Naming asks the read model first and folds only
the entities it cannot name; a media item is named from its read-model metadata, so its history
(whose `MediaCreated` carries the bytes) is read only for an item gone from the read model on both
the branch and `main`.

**The claim is idempotent against its own interrupted attempt.** The claim's append is durable
before the projection that flips the registry status, so a projection failure leaves a branch that
is claimed in the log but still reads `active`. Because the CAS keys on the *stream version*, a
retry trusting only the registry would observe the already-incremented version, append a second
`BranchMerged`, and replay the whole branch onto `main` again. `claimMerge` therefore consults the
log — the only place a half-completed claim is visible — before appending: an existing
`BranchMerged` means the branch is claimed, so the command re-projects it to repair the registry
and then refuses. Refusing rather than silently continuing is deliberate: a second *merge* would
re-plan against a `main` the first attempt may already have written to. Finishing the first
attempt is `ResumeMerge`'s job, which works from the plan its claim recorded.

**Scan truncation is reported per side.** `branch_too_large` and `main_too_far_ahead` are distinct
refusals because they have distinct causes and remedies. A branch bigger than the cap is a
permanent property of that branch. A *mainline* tail bigger than the cap grows with unrelated
activity since the fork and says nothing about branch size — a three-event branch can trip it — so
reporting that as "your branch is too large" sends the user after a fix that does not exist.
The branch side's cap counts only the events a comparison shows and a merge replays: research
metadata on the branch's own stream (its creation, its `BranchUpdated` research edits, #835) is
paged past, so a long research history never makes a branch "too large".

**Not every conflict accepts both resolutions.** §Conflict definition says a conflict "requires
review", which implies a genuine choice; for two of the three classes the "branch wins" side of
that choice cannot be honored, so the implementation refuses it rather than appearing to accept it:

- **`delete_edit` where `main` is the deleter.** Replaying the branch's `*Updated` events onto
  `main` cannot resurrect the entity — the `*Updated` projections skip an absent read-model row,
  and no undelete event exists in the domain. Accepting `branch` would return a success with a
  non-zero replayed-event count while `main` stayed deleted, i.e. exactly the "silently discard"
  outcome this section exists to prevent.
- **`create_create`.** The two sides are different streams by construction, so promoting the
  branch's entity leaves `main`'s beside it — the duplicate the class exists to detect.

Each conflict therefore carries the resolutions it can actually honor
(`MergeConflict.SupportedResolutions`), a resolution outside that set is a `400`, and a review UI
can offer only the meaningful choices. Resurrecting a `main`-deleted entity would need an undelete
event; that is not in scope here.

**Conflict detection compares whatever a branch can write.** The classifier folds each event into
the net effect its side asserted, and the fold is keyed by event *shape*, not entity type:
aggregate deletes by the `*Deleted` suffix, child links by the relationship they assert, person
names per-name (`names[<name-id>]`), and everything else by its `Changes` map. The suffix rule
alone is not sufficient — `NameUpdated` ends in "Updated" but carries its fields flat with no
`Changes` map, so folding it that way read nothing and made two divergent renames look like
agreement. Because a gap here is silent (no conflict reported, branch edit promoted over main's
without review), the coupling is enforced by a test rather than by convention: every event type in
`command.BranchAwareEventTypes` must be comparable, or be listed with a reason why it needs no
comparison.

**A conflict says what each side says (#828).** Naming the contested fields is not enough to
choose a side, so every `edit_edit` and `delete_edit` conflict carries `field_values`: per field,
the value at the fork (`base_value`), the branch's and the mainline's, as display text with
referenced ids resolved to names — people, families, sources, citations, a GPS artifact's subject,
a citation's fact owner, and id lists such as `citation_ids` or `analysis_ids` as joined names —
and structural keys given readable labels (`children[<id>]` → "Child: <name>"). A fork state that
could not be read in full is flagged `base_unknown` rather than reported as unset. The work is
set-based: one read of `main` for every conflicted stream rebuilds the fork state; each side is
that state plus its own events, which the verdict already read; names come from one batched
read-model lookup per type, plus one set-based stream read for entities the read model does not
name (evidence analyses, notes, media, or anything deleted since). Only the review pays for this:
`CompareBranch` values the conflicts, and a merge values them only when it refuses and hands the
conflicts back — planning a merge that goes ahead does no display work. A resolution
may carry an optional `rationale` (the evidence weighed), recorded additively on `BranchMerged`
(`resolution_rationales`) or `BranchMergeResumed` (`rationales`); older records omit it. A branch with
no changes of its own is refused (`409 merge_empty`) rather than recorded as a merge that promoted
nothing.

**Partial merge stays deferred**, consistent with §Merge. The delivered API takes per-aggregate
*resolutions* (`branch` or `main`), which lets a caller settle a conflict or exclude a whole
entity, but there is no way to promote a subset of one aggregate's changes and there is no status
that expresses a partially-merged branch — `merged` is terminal. Cherry-pick is tracked as
follow-up work (#684).

## Implementation Note — browse and map aggregates (#676 sub-issue A, #756, delivered)

**Aggregates are branch-aware without owning a `branch_id`.** The surname index, per-surname person
list, place hierarchy, per-place person list, per-cemetery person list and map locations are all
*derived* views: each is computed over the seven-type read-model slice, which already carries the
`branch_id` overlay of §The model. Scoping them therefore needed no new column, no new tombstone
rule and no second resolution path — the aggregate query resolves the overlay exactly once, in the
same set-based statement the Implementation Notes above demand, and the branch's shadow rows and
tombstones fall out of the count for free. This is the general shape for the rest of #676:
**a view that reads only branch-aware tables inherits branch-awareness; only a table that stores its
own rows needs its own `branch_id`.**

The API surface is six `GET` operations carrying `?branch=` (`browseSurnames`,
`getPersonsBySurname`, `browsePlaces`, `getPersonsByPlace`, `getPersonsByCemetery`,
`getMapLocations`), bringing the total to 22. Omitting the parameter is byte-identical to the
previous mainline behaviour.

Two browse surfaces stayed main-only in this pass, and said so in the UI via
`MainlineNotice.svelte`:

- **The cemetery *index*** (`browseCemeteries`) aggregates the `life_events` table, which had no
  `branch_id` yet. Sub-issue B ([#757](https://github.com/cacack/my-family/issues/757)) has since
  given it one — see the next note.
- **Brick walls** (`getBrickWalls`, `setPersonBrickWall`, `resolvePersonBrickWall`) were not
  event-sourced then, so there was no branch-tagged event for BR-006 to allow and nothing for a
  merge to replay. This pass fixed only the mainline leak. #802 has since made them event-sourced;
  their scoping is pending — see *Entities that stay main-only* above.

**#676 does not eventually cover every entity.** Submitter, Repository, RepositoryExternalID,
LDSOrdinance, the place facts and user-entered historical events are permanently main-only — see *Entities that stay main-only*
above for the set and the reasoning, and its ADR-009 amendment for the place facts.

**A caveat on place accuracy, not on branch scoping.** `GetPlaceHierarchy` parses place strings
differently on SQLite and PostgreSQL — a pre-existing divergence, tracked as
[#763](https://github.com/cacack/my-family/issues/763) and untouched here. Branch overlay resolution
for the place views has cross-backend parity (`TestBranchScenario_AggregateIsolation` runs the same
scenario on all three backends); the *place parsing underneath it* does not yet.

## Implementation Note — person/family facts (#676 sub-issue B, #757, delivered)

**Life events, attributes and associations own their own `branch_id`.** Unlike the aggregates they
store rows, so each of `life_events`, `attributes` and `associations` gained the full §The model
treatment on all three backends: a `branch_id` column, a composite `(id, branch_id)` primary key, a
`branch_id`-leading index, a `deleted` tombstone, one set-based overlay query per read with a
main-scope fast path, and a place in `PurgeBranch`. Their `ReadModelStore` methods take the scope the
slice's do (an explicit `domain.BranchID`, or `ListOptions.BranchID` for the paged lists), the nine
projection handlers write only branch-keyed rows, and the nine event types are on the BR-006
allowlist. Each `*Created` is conflict-blind for the same reason `PersonCreated` is — a fact is its
own aggregate, so its create opens a stream main cannot have touched — while `*Updated` and
`*Deleted` fold into the merge conflict scan like any other entity.

**Per-id overlay, including for the per-owner lists.** `ListEventsForPerson`, `ListEventsForFamily`,
`ListAttributesForPerson` and `ListAssociationsForPerson` resolve every id the owner has on either
side through the same per-id overlay as the single-row reads, rather than copying the owner's whole
bucket forward the way external identifiers do. The facts have stable ids of their own, so a branch
that edits one fact still sees main's later additions to the same person, exactly as it sees main's
later persons. The owner filter is applied twice: once to pick the candidate ids and once to the
*winning* row, so a branch row that re-owned a fact (the shape `PersonMerged` writes) lists under
its new owner only.

**The manual cascade grew.** `DeletePerson` removes (on main) or tombstones (on a branch) the
person's life events and attributes and every association naming the person on either side;
`DeleteFamily` does the same for the family's life events. On main this closes a pre-existing gap:
a deleted person's life events used to survive as orphans, so the cemetery index kept counting
them. Cross-backend parity is pinned by `TestReadModelStore_*Cascade*` and
`TestBranchScenario_FactOverlay`.

**The cemetery pair is now fully scoped.** `browseCemeteries` carries `?branch=` and
`GetPersonsByCemetery` joins the `life_events` overlay to the `persons` overlay, so the index and
its click-through list agree on every scope and the UI dropped the cemetery `MainlineNotice`. The
association endpoints (`listAssociations`, `createAssociation`, `getAssociation`,
`updateAssociation`, `deleteAssociation`, `listAssociationsForPerson`) carry `?branch=` too,
bringing the total to 29. Life events and attributes have no endpoints of their own beyond the
mainline bulk exports, which stay mainline.

**Upgrading an existing database.** PostgreSQL migrates the three tables in place (the same
per-table primary-key swap #669 used). SQLite cannot alter a primary key, so a database created
before #757 keeps lone-id keys on these tables; `detectBranchCapable` now requires the composite key
on `life_events`, `attributes` and `associations` as well as `persons`, and such a database refuses
*every* branch write with `ErrBranchesUnsupported` until the read model is rebuilt (#680). Refusing
only fact writes would be worse: a branch `DeletePerson` has to tombstone the person's facts, so a
half-capable schema would accept branches it could not delete cleanly. The one exception is
`PurgeBranch`: a database built between #669 and #757 may already hold branches in its slice tables,
so purging is never refused — deleting or merging such a branch still drops its overlay rows.

## Implementation Note — evidence (#676 sub-issue C, #758, delivered)

**Sources, source external IDs, citations and notes own their own `branch_id`.** `sources`,
`citations` and `notes` get the same treatment as the person/family facts — composite `(id,
branch_id)` key, `branch_id`-leading index, `deleted` tombstone, one set-based overlay read with a
main-scope fast path, a place in `PurgeBranch` — and `source_external_ids` follows the
`person_external_ids` precedent: a per-source bucket keyed `(source_id, sequence, branch_id)`, where
a present branch bucket wins wholesale and an empty-marker row is its tombstone. The nine
`Source*`, `Citation*` and `Note*` event types are on the BR-006 allowlist; each `*Created` is
conflict-blind like the facts' creates, because every source, citation and note is its own
aggregate.

**Source before citation.** A citation row carries a denormalized source title, and its source row
carries a citation count. Both are derived in the projector, so both must resolve through the
branch the event is projected on: `projectCitationCreated`, `projectCitationUpdated` (when a
citation is re-pointed at another source) and `projectCitationDeleted` read the source with the
branch-scoped `GetSource` and write the count back on the same branch. A citation created on a
branch that retitled its source therefore carries the branch's title, not main's, and bumping the
count forks the source onto the branch rather than touching main's row. On merge these are simply
re-derived: the replayed `CitationCreated` bumps main's count and denormalizes main's title at that
point in the log.

*Merge replays sources around citations, not in first-touch order.* The replay is one append per
stream, so re-deriving only works if each citation stream lands while the sources it names are in
the right state on main. `orderEvidenceForReplay` puts every surviving source stream first (a
citation re-pointed at a source the branch created later still finds it, with its title and count)
and every source stream that ends in `SourceDeleted` last (the store's source→citation cascade then
runs only after every replayed citation has moved off or been deleted). All other streams keep
their first-touch order. Sources reference no other replayed aggregate, so the move is safe.

*Known consequence — a stale source view on the branch.* That fork is a side effect of creating,
re-pointing or deleting a *citation*, not of editing the source, yet it writes a full copy-on-write
row of the source (title, author, repository, …) on the branch, and a branch row always wins the
overlay. From then on the branch no longer sees main's later edits to that source: cite main's
"1880 Census" on a branch, retitle it on main, and the branch still shows the old title. No
`SourceUpdated` exists on the branch, so neither compare nor merge reports a divergence, and a merge
is unaffected (it replays events, and the replayed citation re-derives main's count and title). Persons and families fork only on an explicit edit;
sources can fork implicitly. The fix is to stop materialising `citation_count` and derive it at read
time from the resolved citations overlay, so a citation write never touches the source row — tracked as
[#815](https://github.com/cacack/my-family/issues/815) because it changes the source read path on all three backends.

**`SearchSources` resolves before it matches.** The title/author match runs over the resolved view
of every source (the overlay subquery), never over raw rows filtered afterwards, so a source whose
branch shadow and main row both match is returned once, a branch retitle is found only under its new
title, and a branch-deleted source never matches.

**The cascade replaces two foreign keys.** `citations.source_id` and `source_external_ids.source_id`
referenced `sources(id)`, which stops being unique once sources join the overlay, so both foreign
keys are dropped (on PostgreSQL by the migration, before the primary-key swap). `DeleteSource` now
deletes (main) or tombstones (branch) the source's external-ID bucket and every citation of it that
the branch sees, on that branch only — a sibling branch's own citation of the same source is never
touched, and neither is main's row when a branch deletes. The command layer still refuses to delete
a source that has citations, judged by the branch's view, so the cascade is the store's own
integrity guarantee rather than a user-visible behaviour change. Parity is pinned by
`TestReadModelStore_DeleteSourceCascade` and `TestBranchScenario_EvidenceOverlay`.

**API and UI.** Eighteen operations gained `?branch=` — the source, citation and note CRUD, source
search, the per-source and per-person citation lists and `formatCitation` — bringing the total to
47; the sources pages dropped their `MainlineNotice`. Source and citation history, restore points
and rollback stay mainline, as rollback does for every entity, and so do the GEDCOM exporter and
the bulk `/export/sources` and `/export/citations` endpoints.

**Upgrading an existing database.** PostgreSQL migrates the four tables in place. SQLite cannot
alter a primary key, so `detectBranchCapable` now also requires `branch_id` in the primary key of
`sources`, `source_external_ids`, `citations` and `notes`; a database created before #758 refuses
every branch write with `ErrBranchesUnsupported` until the read model is rebuilt (#680), exactly as
a pre-#757 one does. The check now looks for `branch_id` in the key rather than for a multi-column
key, because `source_external_ids` was already keyed by the composite `(source_id, sequence)`.

## Implementation Note — media metadata (#676 sub-issue D, #759, delivered)

**Only the metadata forks; the file bytes are shared, never copied per branch.** A branch stores
deltas whose cost scales with what it changes, so retitling a photo on a branch must not become a
multi-megabyte write. `media` therefore gets the usual overlay — composite `(id, branch_id)` key,
`branch_id`-leading index, `deleted` tombstone, one set-based overlay read with a main-scope fast
path, a place in `PurgeBranch`, and the six `Media*` store methods threaded with the branch scope —
but the two byte columns, `file_data` and `thumbnail_data`, follow their own rule.

**The decision: blobs stay on the media row, NULL on a shadow, read through a fallback.** Two
designs were on the table: keep the byte columns on `media` and leave them NULL on a branch shadow
row, or split them into a separate, deliberately branch-less `media_blobs` table keyed by media id.
The first was chosen because it keeps the invariant both simpler and directly testable:

- The bytes are written exactly once, by `MediaCreated`, onto the row that created the item — its
  *origin row*: main for a mainline upload, the branch's own row for an item uploaded on a branch
  (a new id, which owns its bytes). `MediaUpdated` edits metadata only, and `projectMediaUpdated`
  reads the item with `GetMedia`, never `GetMediaWithData`. Two later events carry
  bytes: `MediaContentAttached` (#1504), which fills an item created with none (a GEDCOM reference),
  and `MediaThumbnailRegenerated` (#2029), which replaces the thumbnail alone and is research
  metadata for merge and drift, as `ImportedValuesBackfilled` is (but it moves the stream's version,
  so a resumed merge that has yet to replay the item asks about it). Both are mainline-only, so they
  too write main's row. The content facts that describe
  the bytes (`mime_type`, `filename`, `file_size`) follow them: while main's row holds the bytes, a
  mainline `SaveMedia` copies those three columns onto every branch row of the id, so a shadow
  taken before the attach does not keep saying "no content" while serving main's file.
- A branch shadow row of an item that has a main row is **metadata only** — its byte columns are
  NULL. `SaveMedia` enforces this in the statement itself: on a non-main branch, an id with a main
  row gets NULL bytes whatever the caller passes; and no save ever clears bytes already stored
  (nil means "keep").
- A merge turns an origin row into such a shadow: replaying a branch upload's `MediaCreated` onto
  main gives main's row the bytes, so a mainline `SaveMedia` clears, on every branch row of that id,
  each byte column main's row now holds. The bytes stay stored once — on main — and the merged
  branch reads them through the fallback below; a later mainline delete keeps main's row as a
  tombstone while that branch still shows the item (the rule under "Deletes never lose shared
  bytes").
- `GetMedia` and `ListMediaForEntity` never read the byte columns (their overlay projects an
  explicit metadata column list, so even the SQLite `ROW_NUMBER` window never carries a blob).
  `GetMediaWithData` and `GetMediaThumbnail` resolve the winning row by `(id, branch_id)` alone,
  then take the bytes from the winning row, else from main's row. A tombstone therefore hides the
  bytes too.

The rule is one sentence — *a shadow row's byte columns are NULL* — so the proof is one assertion
on the stored row, made in `TestBranchScenario_MediaOverlay` on all three backends after a branch
metadata edit (and after a branch `SaveMedia` handed the full record, bytes included), alongside
`GetMediaWithData` / `GetMediaThumbnail` returning main's bytes on that branch. A `media_blobs`
split would have needed a second table, a larger migration (a data move on PostgreSQL and a table
rebuild on SQLite), its own garbage collection, and a pre-#759 SQLite database could no longer serve
mainline media at all until rebuilt.

**Deletes never lose shared bytes.** A branch delete (and a branch cascade) writes a metadata-only
tombstone on the branch and never touches main's row. The one case that needed a rule of its own is
a *mainline* delete of an item that some branch still shows through a live shadow: hard-deleting
main's row would leave that shadow with metadata and no file. Instead main's row is kept as a
tombstone — hidden from main and from every branch without a row of its own, since a winning
tombstone hides the id — and is dropped once no live shadow needs it: when the last such branch
deletes the item, or when `PurgeBranch` purges it. A main delete with no live shadow is a plain
removal. `TestReadModelStore_DeleteCascadesMedia` and the scenario pin this on all three backends.

**The cascade is new, not a replacement.** Media never had a foreign key to its owner (the owner is
polymorphic: person, family or source), so deleting a person used to leave its media rows behind.
`DeletePerson`, `DeleteFamily` and `DeleteSource` now delete (main) or tombstone (branch) the
owner's media on the same branch, under the rule above. `ListMediaForEntity` decides the owner on
each item's *winning* row, like the life-event lists, so a branch that re-links an item
(`PersonMerged` moves a merged person's media to the survivor) lists it under its new owner only.

**BR-006 and merge.** `MediaCreated`, `MediaUpdated` and `MediaDeleted` join the allowlist;
`MediaCreated` is conflict-blind like the other per-entity creates. The replay moves a media
upload whose person or family owner is deleted by its own replayed stream to just before that
stream (`moveMediaBeforeOwnerDelete`), so a branch that creates or edits a person, photographs them
and then deletes them merges the way it happened — the upload lands, and the owner's delete
cascades it — instead of tripping the media-owner rule because the owner was touched first. A
media stream references nothing but its owner, so the move is safe. A merge interrupted mid-replay
resumes media streams like any other (#685): the media-owner rule applies with resume's pending
semantics, and the read-model repair never copies or drops shared bytes — see *Media on resume*.
`PersonMerged` stays off the allowlist: its media transfer is now branch-scoped, but it still
rewrites evidence-analysis and research rows that are main-only until #760. (Since #760 every
write it makes is branch-keyed; it stays off for a merge-replay reason instead — see the GPS note
below.)

A life event delete (#1945) writes `LifeEventDeleted` on the event's stream and a
`MediaUpdated` `unplace_fact_id` on each item placed under it, and per-stream resolutions can split
the two (#2067). The merge keeps them in step instead of refusing. The projection applies an
unplace only once the event is gone from the scope, so a merge that keeps `main`'s edit of the
event (its stream resolved to `main`) keeps its items under it. Once every stream the merge replays
is on `main`, the merge itself appends an `unplace_fact_id` `MediaUpdated`, stamped with the merge's
provenance, for every item `main` still holds under a life event the replay deleted: one whose stream
resolved to `main`, one `main` placed there after the fork, or one whose replay preceded the event's
delete, when its own unplace found the event still there. It reads every media item on `main` (no
owner lookup, so a person merge since the fork cannot hide one) and appends the moves in one
transaction at each item's read version, so a concurrent edit is refused, not overwritten. These are
events on the items' own streams, so history shows them and a rebuild reproduces them; `PersonMerged`'s
media transfer, by contrast, is a projection-side move with no event on the media stream. The moves
are not atomic with the replay (no merge is; see *KNOWN LIMITATION* on `MergeBranch`): if they fail,
the merge reports `ErrMergePartiallyApplied`, and a resume, which runs the same step after its
replay, works out what is still under a deleted event from `main` and appends only that. For this,
the resume's read-model check covers life event streams: a missing row is gone for a logged reason
when its stream ends in a delete or its owner is gone from `main`.

**API and UI.** Seven operations gained `?branch=` — `getMedia`, `updateMedia`, `deleteMedia`,
`listPersonMedia`, `uploadPersonMedia`, `downloadMedia` and `getMediaThumbnail` — bringing the total
to 54. The content and thumbnail reads take the scope although the bytes are shared, because a
branch-deleted item must be not-found there too; the client's URL builders for `<img src>` and the
multipart upload, which bypass the request helper, append the scope themselves. Media history and
rollback stay mainline, as rollback does for every entity.

**Upgrading an existing database.** PostgreSQL migrates `media` in place and drops `NOT NULL` from
`file_data`. SQLite cannot alter either, so `detectBranchCapable` also requires `branch_id` in the
primary key of `media`; a database created before #759 refuses every branch write with
`ErrBranchesUnsupported` until the read model is rebuilt (#680). Its mainline media keeps working —
a metadata-only save supplies the row's own stored bytes, so the legacy `NOT NULL` never trips.

## Implementation Note — GPS artifacts (#676 sub-issue E, #760, delivered)

**Evidence analyses, evidence conflicts, research logs and proof summaries own their own
`branch_id`.** `evidence_analyses`, `evidence_conflicts`, `research_logs` and `proof_summaries` get
the life-event treatment on all three backends: a composite `(id, branch_id)` key, a
`branch_id`-leading index, a `deleted` tombstone, one set-based overlay read with a main-scope fast
path, and a place in `PurgeBranch`. This is the group that most wants branch scoping — a research
hypothesis is exactly where a competing analysis, a log of negative searches or a draft proof
argument should live in isolation until merged.

**Resolve first, then filter.** Every filtered read — `GetAnalysesForFact`, `GetAnalysesBySubject`,
`GetConflictsForSubject`, `GetResearchLogsForSubject`, `GetProofSummariesForFact`,
`GetProofSummariesBySubject` and `ListUnresolvedConflicts` — resolves each id through the per-id
overlay and applies its predicate to the *winning* row (the same twice-applied filter the life-event
lists use). Filtering raw rows first would be wrong in the way that matters most here: a branch that
resolves an evidence conflict writes a `resolved` shadow row, and a `status = 'open'` filter on raw
rows would still find main's open row for the same id and list the conflict as unresolved on the
branch. Likewise a branch that re-points a proof summary at another subject lists it under the new
subject only. The per-subject and per-fact lists now return a deterministic order (`created_at`,
then id) on every backend; they had none.

**Evidence conflicts are not merge conflicts.** An `EvidenceConflictReadModel` is a genealogical
finding — two analyses disagree about a fact — recorded by `CreateEvidenceAnalysis` and
`UpdateEvidenceAnalysis`. It is unrelated to §Conflict definition, and branch-scoping it feeds
nothing into merge conflict detection, which is computed from the event log alone. The detection
itself now runs on the handler's branch: it compares the analyses the branch sees, reuses an open
conflict the branch sees, and records a new one on the branch. Its failure is logged rather than
swallowed, but still does not fail the analysis write that triggered it (the write is already
committed).

**BR-006 and merge.** The eleven GPS event types join the allowlist. The four creates
(`EvidenceAnalysisCreated`, `EvidenceConflictDetected`, `ResearchLogCreated`,
`ProofSummaryCreated`) are conflict-blind like the other per-entity creates. The merge conflict scan
needed one addition: `EvidenceConflictResolved` carries its resolution and status flat, with no
`Changes` map, so it is folded as those two fields — otherwise a branch and main resolving the same
evidence conflict differently would merge with no review (the `NameUpdated` trap again). A GPS
artifact also names its subject (a person or family) on another stream, the shape #759 met for
media, so the pre-claim dangling-reference check refuses a replayed artifact whose *final* subject —
the last `subject_id` a create or an update set, unless the stream ends deleted — will not exist on
main when it lands, by the media rule (a subject the replay deletes counts only when its stream
replays after the artifact's). The write path requires only a non-nil subject id, so a subject id
no person or family ever had in the log is accepted on merge as it is on `main`; only a subject
that was a person or family and is gone is dangling.

`main`'s `DeletePerson` / `DeleteFamily` cascade removes a subject's artifacts with no event on
their streams, so per-stream conflict detection sees neither of two loss paths, and the pre-claim
check refuses both (`checkGPSSubjectSurvives`, `checkSubjectDeleteOrphansNoGPS`):

- A replayed *edit* of an artifact `main` no longer has (removed with its subject after the fork)
  would land on a missing row as a silent no-op. A stream whose merge conflict is still undecided
  is left to the conflict machinery, so a main-side `*Deleted` of the artifact is still reported as
  a conflict first. Once decided the rule applies: an `edit_edit` conflict resolved `branch` does
  not show that `main` later deleted the subject, so replaying it onto the cascaded artifact is
  refused (only `main` goes through).
- A replayed `PersonDeleted` / `FamilyDeleted` while `main` has an artifact about that subject that
  it added or changed after the fork (one set-based read of the event log over those streams), or
  that the branch re-points away only after the delete replays, would cascade research off `main`
  the branch never saw — the GPS counterpart of the source-delete rule (#758).

One consequence is accepted and recorded rather than refused:

- Two independent `EvidenceConflictDetected` for the same fact (one on the branch, one on main
  after the fork) both survive a merge as open conflicts; they are different aggregates. The
  analysis-id lists inside conflicts and proofs are soft references, as citation ids inside an
  analysis always were.

`PersonMerged` still stays off the allowlist. #760 removed the reason the #759 note gave — every
read-model write its projection makes (steps 9–12 now pass the branch through) is branch-keyed —
but a branch merge could not replay it safely: it rewrites rows of the merged person's aggregates
and deletes that person without an event on any of their streams, so a concurrent main edit to them
is invisible to the conflict scan and to the dangling-reference checks. Admitting it needs that
merge design first. (#834 delivered that design and admitted it — see "Implementation Note —
person merge on a branch".)

**The cascade is new on main too.** `DeletePerson` and `DeleteFamily` now delete (main) or tombstone
(branch) every GPS artifact whose subject is the deleted entity, on that branch only (there was never
a foreign key, so a deleted person's research used to survive as orphans on main).
`TestReadModelStore_DeleteCascadesGPS` and the scenario pin it on all three backends.

**GPS on resume (#685).** The three GPS rules are part of the shared `checkEvidence`, so a resume
applies them on the terms the media rule has: an auto-planned artifact stream whose final subject
`main` will not have when it lands (deleted after the claim, excluded by this request's `main`
resolution, or deleted by a stream already on `main`), an auto-planned edit of an artifact `main`
no longer has, and an auto-planned subject delete that would cascade onto research `main` added
or changed after the fork are pending; `main` rolls such a stream forward without it, and `branch`
is refused as a dangling reference. A resume has no undecided conflicts (every conflict was
resolved at claim time, and a main-side delete only ever accepts `main`), so the edit rule applies
to every stream it would replay, exactly as it applied at claim time to decided conflicts. A `main` resolution may not skip the stream of a
subject `main` does not have while an artifact already on `main` is about it — a stream that creates
the subject, and equally one that creates *and* deletes it, whose delete would have cascaded the
artifact away as it did on the branch (reachable only from a pre-#685 claim). As for media, the
subject checked is the one `main`'s row names, or with no row the one the repair would re-point it
to; an artifact `main` has since deleted, or cascaded away with a subject it had, leaves nothing to
orphan, so deleting the artifact on `main` is the other way out. A
landed artifact that the replay re-pointed away from a subject but that `main`'s read model still
lists under it is judged from `main`'s log, not the row, since its projection may have failed and
the repair runs after the checks: if the log leaves it about another subject (or deleted), the
delete is sound; if `main` re-pointed it back after the landing, it counts as `main`'s own research
for the subject-delete rule. Any other landed artifact `main` still lists under the subject is not
the "branch saw it" case a fresh merge relies on: nothing conflict-checks `main`'s writes to a landed
stream after it landed. So if `main`'s log has an event on its stream after the landed replay's own
events (matched by payload id), the subject delete is pending too. The media owner-delete rule
applies the same check to a landed media item of the owner. Landed detection is
the usual payload-id scan; the read-model repair follows the version rule (every GPS projection
writes the row, version included, in one save). A missing GPS row counts as removed for a reason
the log explains when its subject's `main` stream ends in a delete, following a person subject
through any person merges `main` recorded since, so a pending edit of it resolves only to `main`
and a landed artifact is not resurrected. As for media, a landed artifact whose projection failed
before `main` merged its subject into a person it still has is repaired rather than refused:
`PersonMerged` would have re-pointed it, and that transfer is not in the artifact's stream, but it
is fully determined by `main`'s log. So the repair re-projects the artifact and then re-points its
row's subject to the final merge survivor — the one field `PersonMerged` changes on a GPS row,
version untouched — repeating the merge scan after the save so a racing merge of the survivor is
followed too. A row `main` re-pointed elsewhere in the meantime is left as it is.

**API and UI.** Twenty-two operations gained `?branch=` — the CRUD, list and per-fact/per-subject
reads of all four artifacts, and `resolveEvidenceConflict` — bringing the total to 76. The
`/evidence` page dropped its `MainlineNotice`, and the person evidence panel follows the branch. The
quality and analytics aggregates, which read these tables in bulk, stay mainline and keep their
notice. The status-filtered conflict list now matches the status on the resolved rows before it
paginates, so `total` counts every matching conflict.

**Upgrading an existing database.** PostgreSQL migrates the four tables in place. SQLite cannot alter
a primary key, so `detectBranchCapable` also requires `branch_id` in their primary keys; a database
created before #760 refuses every branch write with `ErrBranchesUnsupported` until the read model is
rebuilt (#680), while its mainline GPS artifacts keep working.

## Implementation Note — person merge on a branch (#834, delivered)

`PersonMerged` is on the BR-006 allowlist, so `MergePersons` — and `POST /persons/merge` and
`/persons/merge/batch` with `?branch=` — works on a branch. "These two records are the same person"
is a classic hypothesis, exactly what a branch is for. It was the last genealogy-data command a
branch refused that is not main-only by decision (rollback, GEDCOM import and the main-only
entities stay refused). The two operations declare `branchScope`: with #829's six reads and #839's
six snapshot operations that is 100 operations carrying `?branch=` in all.

**The projection.** Every step already wrote through the overlay after #757–#760; the audit for
this issue found two gaps and one ordering hazard, all fixed on every backend:

- The children of a family whose partner is re-linked kept the merged person as father or mother
  in their pedigree edges. The projection now re-points those edges to the survivor
  (`relinkChildEdges`), on main as on a branch.
- A branch `DeletePerson` tombstoned the merged person's names by main's owner column, so on SQLite
  and PostgreSQL it tombstoned over the branch row that had just re-owned the name to the survivor,
  and `GetPersonNames` filtered by owner before resolving the overlay. Both now resolve each name
  id first and filter on the winning row — the rule the fact tables already followed — and the
  memory store takes a re-owned name out of its old owner's bucket.
- The survivor's row, version included, is now saved LAST. A replayed merge whose projection fails
  midway then reads as behind the log, so a resume (#685) re-runs the whole merge; every step is an
  upsert, a re-link or a delete, so re-running it is safe. Saving the version first would have made
  a half-projected merge look finished.

Associations of the merged person move to the survivor on either side, on main as on a branch, except
one between the two people, which goes with the merged person (#2282). LDS ordinances are main-only
(see *Entities that stay main-only*), so a merge on a branch leaves them with the merged person until
the branch merge replays it on main.

**Replay order.** A merge is one event on the survivor's stream, but on main it re-links whatever
main's rows name the merged person *when it lands*. So everything the branch wrote that mentions
the merged person — their own stream (their creation or edits), a family linking them, a media
upload or a GPS artifact about them — must land first. And when the branch CREATED the survivor,
the survivor's stream carries that creation too, so everything that names the survivor (a family
partner slot, a child link under their family, an association) must still land after it: the
projections derive a child's parents from the person rows, and a reference landing before the
person exists leaves a parentless pedigree edge on main that the branch never had (names are no
longer stored, see the #1207 note). `orderPersonMergesForReplay` solves both constraints together as a
stable topological order (Kahn's algorithm, always taking the ready stream the branch touched
first): every stream mentioning a merged person goes before the merge's stream, every stream
mentioning an entity the branch created goes after the stream that creates it, and nothing else
moves. "Mentions" is the entity's own stream or any event payload carrying its id: generic on
purpose, so a reference shape a future event adds cannot be missed silently, and a false positive
only adds a constraint. When the two constraints contradict — one stream both names a
branch-created survivor and mentions the person merged into them — no stream order reproduces the
branch, and the merge is refused as `ErrMergeDanglingReference` rather than replayed into a main
that differs from it. In a chain (A into B, then B into C) the merge into B lands before the merge
that ends B, because B's own stream mentions B. A resume recomputes the same order from the same
replay set. A stream whose own events straddle the merge on the branch still lands whole on one
side of it — the one-`Append`-per-stream granularity every ordering rule here shares.

**Conflicts.** The classifier folds a `PersonMerged` as the fields it resolved onto the survivor
(compared like an `*Updated` event's `Changes`) plus the person it merged away. A branch merge
ends the merged person without writing to their stream, so `PlanMerge` and `CompareBranch` read
main's tail for the merged persons' streams too (`comparedStreamIDs`). Main having changed a merged
person after the fork is a `delete_edit` with the branch as deleter, keyed on the SURVIVOR's
stream, because that is the stream whose resolution decides the outcome: `branch` replays the merge
over main's change (its names, facts and evidence move to the survivor with the rest; its changed
fields go with the deleted record), `main` skips the survivor's stream and keeps both persons as
main has them. When the survivor's stream already conflicts, the merged-person edit is added to
that conflict's detail rather than reported twice. Main deleting the merged person is agreement,
not a conflict; main deleting the survivor is the ordinary `delete_edit` with main as deleter, so
only `main` is offered. The merged person's main version is pinned with the replayed streams
(`MainStreamVersions`), and `validatePlanNotStale` refuses a merge whose merged person main wrote
to after the verdict (`ErrMergePlanStale`, nothing written). The claim's recorded plan lists
replayed streams only, so a resume does not re-check that pin — the same residual window a
replayed stream has between the pre-claim check and its append.

**Dangling references.** The survivor is a person a replayed `PersonMerged` makes main point at,
so a survivor main has removed since the fork — deleted, or merged into someone else (which writes
nothing to the survivor's stream, so no conflict shows it) — is refused as
`ErrMergeDanglingReference`, as a family link to such a person would be; resolving the survivor's
stream to `main` is the way out. In the other direction the checks follow the branch's own merge
chains: a family link, media upload or GPS artifact naming a person the replay merges away counts as
present when the final survivor will exist, because the merge — ordered after it — re-links it, as
it did on the branch. So a branch that linked a duplicate and then merged them merges even if main
has since deleted the duplicate. A resume follows only the merges still to replay: one already on
main has re-linked what it found then and vouches for nothing landing now.

**Main's cross-stream changes to the two persons.** The merge command checked its guards against the
branch's state; what main did to the two persons since the fork can live on streams the branch never
wrote, so no per-stream comparison sees it. Before the claim, `collectPersonMergeBlockers` reports,
as a `person_merge_conflicts_main` merge blocker on the survivor's stream (#831; the refusal is
`ErrMergeDanglingReference`, and the precheck lists it), a replayed merge that would land on:

- a merged person main has merged into someone else (a `PersonMerged` on that other person's
  stream). The two merges are contradictory identity hypotheses; replaying the branch's would move
  main's copy of the merged person's resolved fields onto the survivor while their families, names
  and evidence stay with main's survivor. A merged person main *deleted* is still accepted, as
  above: their stream ends in the delete, which is how the check tells the two apart.
- a survivor and merged person who are children of different families when the merge lands (main
  linked one of them after the fork). A person has one child family, so the projection would drop
  the merged person's parentage — the case `MergePersons` refuses as `ErrChildFamilyConflict`, which
  the refusal also wraps. The child families are followed through the replay (main's read model,
  then every replayed link, unlink, family delete and earlier merge before this one), so a branch
  that unlinked one of them before merging is judged on the state the merge will actually meet.

Resolving the survivor's stream to `main` skips the merge, as for any dangling reference, and is
the blocker's suggested `leave_out` fix. The
projection itself no longer leaves a family's child count counting a child the merge removed: when
the survivor already has a child family it recounts the merged person's family, and logs a warning
if that dropped a link (a log written before these guards). A resume does not repeat these checks:
as for the other reference rules, a change main makes after the claim is main's own.

Verified by `TestBranchScenario_PersonMerge` (identical copies per backend: every row re-linked on
the branch, main unchanged), `TestBranchPersonMerge_*` in `internal/integration` (over HTTP on
memory, SQLite and PostgreSQL: merge on a branch, main untouched, merge the branch; main edited the
merged person; main deleted the survivor; main merged the survivor away; main merged the merged
person into someone else; main linked the merged person as a child; a survivor the branch created;
the branch's merge chain vouching for a link after main deleted the duplicate), `internal/command/branch_person_merge_test.go`
(replay order, merge chains, staleness pin, media and GPS vouching, resume of a half-projected
merge), the classifier cases in `internal/query/merge_conflicts_person_merge_test.go`, and the
Playwright spec `web/e2e/branch-person-merge.spec.ts`, which merges two persons on a branch through
the merge page.

## Implementation Note — entity history and rollback on a branch (#823, #824, delivered)

Two defects shared one cause: the person and family detail pages rendered the history panel, its
Restore tab and the rollback dialog on a branch, while every one of those endpoints answered from
(and rollback wrote to) the mainline. A person or family created on a branch could not even be
opened — the page loaded the history count in the same `try` as the entity, and the mainline
history lookup 404'd — and Restore on a branch silently rewrote the mainline.

**Entity history follows the branch.** `getPersonHistory` and `getFamilyHistory` take `?branch=`
(source history, which no page shows, stays mainline). A branch's history of an entity is defined
by the copy-on-write overlay of §The model, so it explains exactly the state the branch shows
(`HistoryService.GetEntityHistoryOn`):

- the branch's own events on the stream (`origin: branch`), plus
- the mainline events its view inherits (`origin: main`): because the overlay is *live*, that is
  every mainline event **before the branch's first event on the stream** — all of them while the
  branch has not touched the entity. The branch's first write seeds its shadow row from the row it
  was reading (the mainline's current one), so a mainline edit made after the fork but before that
  write is in the branch's data and belongs in its history. Mainline events after it are not: the
  branch's own row no longer reflects them; they surface in the branch compare and at merge.

Cutting inherited history at `base_position` instead was rejected: for an entity the branch has not
touched the page shows the mainline's current row, and a history stopped at the fork would omit
edits that are on screen. Other branches' events never appear. The stream is read once
(`ReadStream`, which spans branches) and filtered, ordered by global position and paginated in the
service, so `total` and `has_more` describe the branch's view; names resolve in one batched lookup
through the overlay. The existence check resolves through the overlay too, so a branch-only entity
has a history on its branch and a branch-deleted one is not found there.

**Rollback stays mainline-only — decided, not deferred.** A branch-scoped rollback would have to
compute the target state from the branch's view (inherited plus own events), compare it against the
branch's own version line, and append compensating events on the branch; none of the current
`RollbackService` reads are branch-aware, and restoring a *mainline* version onto a branch is a
different operation from undoing a branch edit. Research on a branch is already disposable (archive
the branch, or fork a new one), so the cost is not justified yet. The decision is enforced twice:

- **UI.** On a branch the person and family pages withdraw the Restore tab and do not mount
  `RollbackConfirmDialog`, and explain why in their place; the change log stays. The only other page
  that renders `RestorePointBrowser` or `RollbackConfirmDialog` is the global change log, whose media
  entries offer them on the mainline only (#2081).
- **API backstop.** The restore-point and rollback operations (person, family, source, citation, and
  since #2081 media) declare `branchScope` so the scope reaches the handler instead of being dropped. A
  rollback resolves the scope as a write and hands it to the branch-scoped command handler, whose
  `ErrRollbackNotBranchScoped` — previously unreachable over HTTP — now fires before anything is
  read or written; a restore-point read refuses outright. Both answer 409 `rollback_mainline_only`
  (unknown branch 404; a rollback naming a terminal branch 409 at scope resolution, a restore-point
  read of one 404, as for every scoped operation). The client forwards the scope on these operations
  like any other, so a call that slipped past the UI fails instead of writing to the mainline.

With the two history reads that is ten more operations carrying `?branch=`, 86 in all.

Verified by `TestGetEntityHistoryOn_AllBackends` (`internal/query`, memory/SQLite/PostgreSQL),
`TestPersonHistory_*`, `TestFamilyHistory_*`, `TestRollback_RefusedOnBranch` (`internal/api`), the
person and family page tests, and `e2e/branch-entity-pages.spec.ts`.

## Implementation note — search and kinship reads on a branch (#829, delivered)

Six reads still answered from the mainline while a branch was active, most with no notice:
`searchPersons`, `listFamilies`, `getFamilyGroupSheet`, `getAhnentafel`, `getDescendancy` and
`getRelationship`. Each now declares `branchScope` and resolves it as a read, 92 operations in all.

- **Search and the families list** already had branch-aware services and stores; only the handlers
  dropped the scope. The place filter of the advanced search was already scoped, so that page no
  longer mixes scopes.
- **Ahnentafel** reuses the branch-aware pedigree walk.
- **Descendancy and the relationship calculator** walk the tree one generation at a time through
  three set-based overlay reads added to `ReadModelStore` — `GetFamiliesForPersons`,
  `GetFamilyChildrenByFamilyIDs` and `GetPedigreeEdgesByPersonIDs` — plus `GetPersonsByIDs` (#697).
  Each resolves the overlay in one statement per call, so a generation costs a fixed number of
  statements whatever its width. Breadth-first order also records each ancestor at its shortest
  distance and each descendant at the shallowest generation that reaches it.

Verified by `TestKinshipLookup_Parity` (memory/SQLite/PostgreSQL), `TestKinshipReads_FollowTheBranch`
and `TestKinshipReads_SQLStatementCountDoesNotScale` (`internal/query`),
`TestBranchReads_KinshipAndSearch` (`internal/integration`, all three backends),
`TestKinshipReads_BranchScope` (`internal/api`), and `e2e/branch-kinship-reads.spec.ts`.

## Implementation Note — branch-scoped snapshots and compare to now (#839, delivered)

A snapshot is now the pair `(branch_id, position)` this ADR described, and any snapshot can be
compared with the current state.

**Registry.** The `snapshots` table carries `branch_id` on PostgreSQL and SQLite (and the memory
store keeps it on the row). Existing databases are migrated in place: PostgreSQL adds the column
with `ADD COLUMN IF NOT EXISTS … DEFAULT <main>`, SQLite checks `pragma_table_info` and adds it with
the same default, so every row that predates the column becomes a mainline snapshot — which is what
it always was. A `(branch_id, created_at)` index serves the per-branch list. `SnapshotStore.List`
takes the branch; `Get` stays by id and returns the row's branch, so the caller decides what "not
in this scope" means.

**Commands and events.** `CreateSnapshot` no longer refuses on a branch-scoped handler
(`ErrSnapshotNotBranchScoped` is removed): it reads the log head, exactly as on the mainline, and
records it with the handler's branch. `SnapshotCreated` and `SnapshotDeleted` carry `branch_id` in
their **payload**; an event written before #839 has no such field and decodes to `uuid.Nil`, the
mainline, so old logs replay unchanged (ES-007). The **envelope stays on the mainline** for a branch
snapshot too. The registry is not an overlay entity — a snapshot id is unique and has no shadow row
— and a branch-tagged envelope would put a lifecycle marker into the branch's own event set, which
merge replay, conflict detection and the branch compare read. This is deliberately unlike the
branch lifecycle events (`BranchCreated`, `BranchDeleted`, `BranchMerged`), which are appended on the
branch's own envelope; a snapshot marker is kept off it so that merge replay, the conflict classifiers
and `ReadBranch(branch)` never carry it. `DeleteSnapshot` deletes only a
snapshot of the handler's branch; one from another scope is "not found", as the scoped list and get
say.

**What a comparison reads.** A comparison reads the requesting scope's view of the log in the
position range `(older, newer]`:

- **On the mainline**, the mainline's own events (unchanged). Research branches' deltas share the
  log but are not the mainline's history.
- **On a branch**, the branch's view as defined for entity history (#824, above): the branch's own
  events in the range (`origin: branch`), plus the mainline events in the range the branch's view
  inherits (`origin: main`) — an event on an entity the branch had **not yet written** when the event
  happened. The overlay is live, so until the branch's first write to an entity a branch read shows
  the mainline's current row; a mainline edit after that write is not in the branch's data and is
  left out (it surfaces in the branch compare and at merge instead). Other branches' events never
  appear. Whether the branch had written an entity before the range starts is answered by one
  set-based read (`ReadStreamsForBranch`, paged) over the streams the mainline touched — never a
  query per entity.

A branch snapshot is taken after its branch forked, so both ends of a branch range lie at or after
`base_position`: nothing before the fork is ever in range, and "the branch's view" of the range needs
no pre-fork history. Each source read is capped (`maxComparisonEvents`); the window ends where the
first capped read ran out, and `has_more` says so.

**Scopes do not mix.** Both snapshots of a comparison must belong to the requesting scope. A
snapshot from another branch — or two snapshots from different branches — is refused with 409
`snapshot_branch_mismatch`: the range between positions in two different views is not a history
anyone saw, so the server answers from neither view rather than silently picking one. List, get
and delete simply do not see another scope's snapshots (404).

**Compare to now.** `GET /snapshots/{id}/compare-current` compares a snapshot with the **current log
head** — the position a snapshot taken now would mark — in the requesting scope's view, on the
mainline or a branch. It is a separate operation rather than a reserved `{id2}` value such as
`current`, so the two-snapshot path keeps a strict UUID contract and "now" has its own response
shape (`snapshot`, `head_position`, `changes`, `total_count`, `has_more`). The merge safety net
(#833) uses it, bounded by `until`, for the merge's exact range (see its note below).

**API and UI.** `listSnapshots`, `createSnapshot`, `getSnapshot`, `deleteSnapshot`,
`compareSnapshots` and `compareSnapshotToCurrent` declare `branchScope` (six more operations, 98 in
all), with the standard scope errors (unknown branch 404; a create or delete naming a terminal branch
409, a read of one 404). A branch snapshot's API form carries `branch_id`; a mainline one omits it.
The web client's allowlist forwards the scope on all six, so `/snapshots` and `/snapshots/compare`
follow the active branch: the page lists the branch's snapshots, takes new ones on the branch,
labels each change of a branch comparison as the branch's own or inherited, and no longer shows the
mainline notice. Every snapshot has a "Compare to now" action, and the compare form offers
"Now (current state)" as its "To".

Snapshots of a merged or archived branch stay in the registry — a marker is never deleted by a
lifecycle change — but are unreachable over the API, since reads of a terminal branch 404.

Verified by `TestSnapshotComparison_Branch_AllBackends` (`internal/query`, memory/SQLite/PostgreSQL),
`TestSnapshotStore_BranchScoped` / `TestSQLiteSnapshotStore_BranchScoped` and the two
`…MigratesBranchID` tests, `TestSnapshotCommands_OnBranch`,
`TestSnapshotEvents_PreBranchPayloadDecodesAsMainline`, `TestSnapshots_OnBranch` and
`TestSnapshots_BranchScopeErrors` (`internal/api`), the snapshot page tests, and
`e2e/snapshots.spec.ts`.

## Implementation Note — branch version seeding follows the live overlay (#844, delivered)

**Problem.** §The model first seeded a branch's version line for an aggregate from `main`'s
version *as of `base_position`*, while the read side (§The model's copy-on-write overlay) serves an
untouched aggregate from `main`'s *current* row. The two disagreed for any aggregate `main` edited
after the fork: the branch displayed version N+k, the UI sent N+k, and the append expected N, so
the edit failed with 409 — and a retry got the same 409. Every entity `main` corrected after the
fork was uneditable from the branch.

**Decision: option (a) — seed from `main`'s current version.** For a stream the branch has not
written yet, `EventStore.Append` on a branch scope now takes `main`'s current version of that
stream (`MAX(version)` over its `main` events, no position filter) as the branch's current version.
The expected version a branch append accepts is therefore the version a branch read shows,
matching the live overlay and the entity history of #823/#824 (which already treats `main`'s
post-fork, pre-first-write events as inherited). Once the branch has written the stream its own
version line takes over, as before. The rule lives in the one append path shared by every entity
type — the three backends (memory, SQLite, PostgreSQL) implement it identically — so persons,
families, sources, citations, notes, media, evidence and GPS artifacts all follow it without
per-entity code. `AppendScope` lost its `BasePosition` field: nothing in the append depends on the
fork point any more, and keeping an ignored field would invite callers to believe otherwise.

**Cross-stream shadow rows seed from their own version.** An untouched stream is not always read
from `main`'s current row. A projection can write a branch's own copy of an aggregate from an event
on a *different* stream: `CitationCreated`, a `CitationUpdated` that moves the citation, and
`CitationDeleted` save a branch copy of the source row to change its citation count. That copy keeps
the version the source had when it was copied, and — being a branch row — it keeps shadowing
`main` after `main` edits the source again. The branch then displays version V while `main` is at
V+k, and seeding from `main`'s current version would refuse the displayed V (and the command's own
read-model check would refuse `main`'s V+k), leaving the source uneditable on the branch. So the
rule is: **seed from whatever the branch's read serves** — the branch's shadow row version when a
cross-stream shadow exists, else `main`'s current version. Only the read model knows a shadow
exists, so the command handler reports it: on a branch append that checks a version, `execute`
reads the aggregate's row on `main` and on the branch (`branchOverlayStreams`, one resolver per
branch-scoped aggregate type, not only sources, so a future cross-stream projection is covered too)
and, when the branch serves a row whose version differs from `main`'s, passes that version as
`AppendScope.OverlayVersion`. `repository.BranchSeedVersion` is the single seeding rule the three
event stores apply: `OverlayVersion` when set (refused with `ErrInvalidOverlayVersion` if it is
ahead of `main`'s version, which no copy of a `main` row can be), else `main`'s current version. It
is consulted only for the branch's first append to the stream; after that the branch's own line
governs. Since #834, `PersonMerged` is branch-aware and also writes cross-stream shadow rows on a branch
(family partner re-links, citation and media re-owning, GPS subject re-pointing, each keeping the
row's version); those are ordinary cross-stream shadows and seed the same way. The shadow also keeps the copy's *data*: a source a branch cited
shows the branch the source as it was when cited, not `main`'s later correction — ordinary
copy-on-write, now with a version that agrees with it.

Option (b) — have branch reads report the as-of-fork version — was rejected: it contradicts the
live overlay, which shows `main`'s current data for an untouched entity, and would pair post-fork
field values with a pre-fork version.

**Concurrency is unchanged in kind.** A `main` write landing between the branch's read and its
write advances `main`'s version, so the branch's displayed version is stale and the append (or the
command's own read-model check) refuses it with 409 — the same guarantee a `main` edit gets. A
`main` write committing *after* the branch's first append has read `main`'s version is not a
write-time conflict, by BR-005's design: branch and `main` never contend on the version counter
(`UNIQUE(stream_id, branch_id, version)`), and that divergence is surfaced at merge time.

**Merge classification is unchanged.** The conflict detector reads `main`'s own events with
`position > base_position`, so `main`'s post-fork edits remain `main` changes even though the
branch's first write now starts after them. When the branch then changes the same field, the merge
reports an `edit_edit` conflict on it; when it changes a different field, both edits merge. Note
that the branch's shadow row already contains `main`'s post-fork values (it was seeded from the row
the branch was reading), so the conflict is conservative: a reviewer confirms a branch edit made
with `main`'s correction on screen, rather than the merge silently overwriting it.

Verified by `runBranchVersioningScenario` (identical copies for memory, SQLite and PostgreSQL:
the as-of-fork version is refused and `main`'s current version accepted),
`TestBranchEditAfterMainCorrection` (identical scenario bodies in `internal/repository/{memory,
sqlite,postgres}`: the issue's reproduction through a real command handler for a person, a family
and a source, the stale as-of-fork version and a racing `main` write both refused, a source shadowed
by a branch citation and then corrected on `main` editable at the shadow's version and refused at
`main`'s, and the merge reporting `edit_edit` on exactly the fields both sides changed),
`runBranchVersioningScenario`'s `OverlayVersion` cases (seed from the shadow, refuse an overlay
version ahead of `main`, ignore it once the branch has its own line), `TestBranchOverlayStreams_*`
and `TestBranchOverlayVersion` (`internal/command`, every resolver and the error path), and
`TestBranchUpdate_EntityMainEditedAfterFork` (`internal/api`, the reproduction over HTTP).

## Implementation Note — merge safety net: snapshot before merging (#833, delivered)

A merge can take a mainline snapshot, **"Before merging <branch>"**, just before it claims the
branch, and the merged branch links to exactly what the merge changed.

**Request and record.** `POST /branches/{id}/merge` takes `snapshot_before` (off unless set; the web
merge dialog sends it by default, as its "Snapshot before merging" option is on by default).
`MergeBranch` then creates the snapshot through the ordinary event-sourced snapshot command
(`SnapshotCreated` on the mainline, the registry written by its projection), and the claim records
it additively as `BranchMerged.pre_merge_snapshot_id` (absent on older claims and on merges that
took none). The merge response returns the snapshot, and the merged branch's `merge_record` carries
`pre_merge_snapshot_id` and `replayed_through_position`: the log position of the last replayed
event stamped with this merge's provenance (#832), found in the main-side events the branch compare
already reads — no extra query. It is omitted when that scan was capped, since the last copy may lie
past the cut. The snapshot name is capped at the snapshot limit (100 bytes) by shortening the branch
name on a rune boundary; the description carries it whole.

**Where the snapshot is taken, and races.** After every read the merge makes up front (plan,
validation, claim and merge record) and before the staleness check and claim — any later would put
a write between the check and the claim, which the merge forbids; any earlier would only widen the
window below. Without a transaction across snapshot, claim and replay the snapshot is "exactly before
the merge" only for writes the merge itself guards:

- a concurrent mainline write to a stream the merge replays is caught by the staleness check (the
  merge is refused and the snapshot is **discarded** with `SnapshotDeleted`, so a refused merge
  leaves no "Before merging" snapshot and a retry does not stack a second one) or by the replay's
  per-stream assertion (the partially-applied state — the snapshot is kept: it still marks the
  mainline before the merge);
- a concurrent write to an unrelated entity can land between the snapshot and the replay (or between
  a claim and a later resume). It then appears in the merge's range **without** merge provenance,
  and the comparison shows every replayed change's `via merge of …` chip, so the two are told apart.

The snapshot's own marker and the claim also sit in that range, but neither is a mainline change:
snapshot markers are left out of every change log and the claim is on the branch's envelope. If
the snapshot cannot be taken, the merge is refused before its claim with nothing replayed.

**The exact range.** `GET /snapshots/{id}/compare-current` takes an optional `until` position (a
later one runs to the head; one before the snapshot is a 400) and reports `to_position`. The merged
branch's page links to `/snapshots/compare?from=<snapshot>&to=current&until=<replayed_through_position>`
— the merge's effect, however far the mainline has moved since. Without a replayed-through position
it links to the snapshot compared with now and labels it "everything changed since before the
merge". The snapshot is a mainline one, so while a research branch is active the page says to return
to the mainline first rather than lead to a scope refusal.

A true revert-merge (compensating events for everything a merge replayed) is
`POST /branches/{id}/merge/revert` (#842), described in [ADR-019](./019-merge-revert.md).

Verified by `TestMergeBranch_SnapshotBefore` and the refusal/discard tests (`internal/command`),
`TestCompareSnapshotToPosition_AllBackends` and `TestCompareBranch_MergedBranchShowsItsRecord`
(`internal/query`), `TestMergeBranch_SnapshotBefore` (`internal/api`),
`TestBranchMergeSnapshot_EndToEnd` (`internal/integration`, memory/SQLite/PostgreSQL), the dialog,
branch page and compare page tests, and `e2e/merge-review.spec.ts`.

## Implementation Note — closing a branch (#836, delivered)

A disproved hypothesis is GPS evidence: a reasonably exhaustive search includes the searches that
found nothing. Before #836 abandoning a branch threw that away — `BranchDeleted` recorded no
reason, the purge removed the overlay and with it every research log written on the branch, and
the UI called the action "Delete branch".

**Closing records why — on the existing event.** `BranchDeleted` gained two omitempty fields,
`Outcome` and `Reason`, rather than a new `BranchClosed` event. The event already *is* the close
(its status is `archived`, not deleted); a second event type for the same transition would have
needed its own decode case (ES-007), projection case (PR-004), metadata-exclusion entry and merge
exclusion, and two events that both end a branch invite one of them being missed. A pre-#836
event decodes with both fields empty. The outcome is one of the *close outcomes* —
`disproved | inconclusive | superseded | abandoned` — reusing #835's `BranchOutcome`, extended with
`abandoned` (research stopped without a verdict). `open` is no verdict and a `proved` branch is
merged, not closed. The reason is free text, at most 2000 characters.

- **Command/API.** `Handler.CloseBranch(id, outcome, reason)` and `POST /branches/{id}/close`
  (409 `branch_not_active` / `branch_changed`, 400 `validation_error`). `DELETE /branches/{id}`
  and `DeleteBranch` remain for existing clients as a close with no outcome and no reason — the
  pre-#836 shape — so a verdict the branch already holds survives it and an open branch reads as
  `abandoned` (see Registry below).
- **Registry.** The projection calls `BranchStore.MarkClosed(id, closedAt, outcome, reason)`,
  which sets `archived`, `closed_at` (the event's `OccurredAt`) and `close_reason` in one write
  and overwrites `outcome` when the event carries one. Replaying a pre-#836 event (no outcome)
  keeps a verdict the branch had already recorded (#835) and turns `open` into `abandoned`, so no
  closed branch reads as open. Memory, SQLite and PostgreSQL add the two columns with additive
  migrations; the SQL migrations also backfill `abandoned` on archived rows still reading `open`.
  Existing archived rows otherwise read with no close record (`closed_at`, reason) until a rebuild.

**Keeping the research — both options, (b) always and (a) on request.**

- **(b) A read-only archive rebuilt from events.** `GET /branches/{id}/research`
  (`BranchService.BranchResearchArchive`) returns the research logs — including their
  `not_found` outcomes — evidence analyses and proof summaries the branch left, each as the branch
  last saw it. The overlay is gone, so they are rebuilt: the branch's own GPS events are replayed
  through the real `Projector` into a throwaway in-memory read model, on the branch's scope. For an
  artifact the branch edited rather than created, the mainline events *before the branch's first
  event on that stream* are projected on main first — the same copy-on-write base the entity
  history note (#823) uses, because the overlay seeds a shadow from main's row as it stands at the
  branch's first write. Using the real projector means the archive cannot drift from what the
  overlay showed. The reads are two set-based queries (the branch's events; main's events for the
  edited streams), each capped at the comparison cap, with `truncated` reported past it. Only the
  artifacts' own streams are replayed, so a person merge on the branch (#834) — which re-points an
  artifact's subject on the overlay without writing to the artifact's stream — is deliberately not
  reflected: the archive keeps the subject each artifact was recorded about. A closed branch's
  merge is part of the hypothesis it did not establish and main never merged those persons, so
  the recorded subject is the one that holds on main and the one promotion must use (a log about a
  branch-only person merged away is skipped as `subject_not_on_main`, never attached to the
  survivor). Subjects
  are named through the mainline, or, for a person the branch created, from its `PersonCreated`.
  Artifacts the branch deleted are counted, not listed. The archive works for any status — for an
  active branch it matches the overlay (apart from subjects re-pointed by a branch person merge,
  above), for a merged one it shows what the branch contributed.
  The hypothesis record itself needs no reconstruction: the registry keeps it.
- **(a) Promoting research logs to main.** `POST /branches/{id}/research-logs/promote`
  (`Handler.PromoteBranchResearchLogs`) copies a closed branch's research logs to the mainline as
  ordinary `ResearchLogCreated` events, keeping each log's id and appending a note naming the
  branch, its hypothesis, the outcome it was closed with and the reason. Keeping the id makes it
  idempotent: the `ResearchLogCreated` is appended on main with expected version 0 ("main holds
  no events for this stream"), so the event store refuses any second write of the same log —
  a concurrent promotion that passed the read-model check, or a later one after the promoted log
  was deleted on main (the read model no longer shows it; the stream still does) — and it is
  reported as `already_promoted`. A log deleted on main is therefore never resurrected. A log is skipped, never half-written, when its subject does not exist on
  main (`subject_not_on_main` — promotion must not create the dangling reference the merge guard
  refuses), or when it is a mainline log the branch only edited (`not_created_on_branch`). Only
  research logs are promoted: evidence analyses and proof summaries cite citations and analyses
  that may exist only on the branch, so promoting them safely would need the merge's full
  reference closure; they remain readable in the archive. Promotion is a separate call after the
  close rather than a flag on it, so the close stays one atomic event and a failed promotion can
  be retried from the archive view.

**UI.** "Delete branch" is gone: the action is "Close branch" (on the branch list and the branch
page), with an outcome picker, an optional reason, and a checked-by-default "Copy this branch's
research logs to the mainline" option that runs the promotion after the close succeeds. A closed
branch's page shows its outcome, reason and close date and links to its research archive
(`/branches/{id}/research`), which lists the artifacts read-only and offers the promotion again.
The branch list groups closed branches under "Closed", shows each one's outcome, reason and close
date, and filters by status (all / active / merged / closed) and by outcome.

Verified by `TestBranchClose_ResearchRetained` (`internal/integration`, memory/SQLite/PostgreSQL):
close as disproved, overlay purged, archive rebuilt (negative search, branch-only subject, edit of
a mainline log, a deleted log), promotion and re-promotion;
`TestBranchResearchArchive_KeepsSubjectAcrossBranchPersonMerge` (`internal/query`: the recorded
subject survives a branch person merge, in the archive and in promotion); the store close contract
(`runBranchCloseContract`, one copy per backend) and pre-#836 migrations; command, query and API
unit tests; and `e2e/branch-close.spec.ts` (close a branch as disproved, then read its research
log).

## References

- [ADR-001: Event Sourcing with CQRS-lite](./001-event-sourcing-cqrs.md)
- [ADR-003: Synchronous Projections for MVP](./003-synchronous-projections.md)
- [ARCHITECTURAL-INVARIANTS.md](../ARCHITECTURAL-INVARIANTS.md)
- [ETHOS.md - Git-Inspired Workflow](../ETHOS.md)
- Epic #54 (git-inspired research workflow); depends: #669, #670, #55; coordinates: #624, #680

## Implementation Note — merge record and provenance (#832, delivered)

**The claim is the merge record.** `BranchMerged` gained optional, additive fields: `resolutions`
(each conflict decision with the conflict's kind, fields and deleting side, the chosen side, the
rationale, and the entity's type and name as the branch saw it), `exclusions` (entities changed
without conflict but left behind, named the same way), `replayed_event_count` and
`skipped_stream_ids`. They are written before the claim, while the branch overlay can still name an
entity that exists only on the branch — after the merge the overlay is purged. A claim written
before #832 omits them all and decodes unchanged (`HasRecord` tells the two apart);
`resolution_rationales` stays the complete rationale map. `GET /branches/{id}/compare` on a merged
branch returns `merge_record`, read from the claim and any `BranchMergeResumed` records (a resume's
decisions supersede the claim's for the same entity); a pre-#832 claim's record is derived from its
replay plan and named from the log.

**Replayed copies are not mainline changes.** A merged branch's compare drops main's replay of the
branch's own events from the main side (recognised by provenance, or by payload id for a pre-#832
merge — the same test resume uses) and reports how many as `replayed_change_count`, so the diff and
the recomputed conflicts describe only the mainline's independent changes.

**Provenance travels in the envelope.** Every replayed event is appended as a `domain.StampedEvent`:
its metadata carries `merged_from_branch` (branch id and name, claim id, merged-at position and
time, note), and the store records it at the claim's time. All three event stores persist the
metadata column on append (it existed but was never written) and `DecodeEvent` ignores it, so
events without metadata — every event written before #832 — read exactly as before. The provenance
is built from the branch and the claim alone, so a resume stamps what the merge would have.

**Lifecycle in the mainline's history.** `BranchCreated`, `BranchMerged`, `BranchMergeReverted` and `BranchDeleted` are
mapped to `branch` entries in the history catalog (`BranchMergeResumed` stays excluded, as part of
the merge it finishes). They live on each branch's own scope, so the global history keeps them from
every branch (`GlobalHistoryQuery.AnyBranchEventTypes`); SQLite answers that page with an ordered
walk of `idx_events_julian_position_branch`. See docs/HISTORY-EVENT-TYPES.md.

## Implementation Note — merge review checks (#838, delivered)

Two soft, non-blocking checks join the merge review. Neither gates a merge; both are warnings a
reviewer reads next to the diff.

**Evidence coverage** (`GET /branches/{id}/evidence-coverage`). The branch's own events are
classified by the history event-type table into the facts and relationships they change — a
person's name, gender, birth or death; a life event or attribute (its fact type, on its person or
family); a family's marriage; a family's partners or children — and each is checked for an evidence
analysis or proof summary *written or revised on the branch* for the same fact type and subject. An
artifact inherited from the mainline documents the conclusion the branch is changing, so it does not
count. A relationship has no fact type, so any analysis or proof summary the branch wrote about the
family documents it. Deleting a person or family the mainline has is a change too (`kind:
deletion`) — a branch concluding two people were never married is exactly the kind of claim that
needs evidence — documented by any analysis or proof summary the branch wrote about that subject, and
named as the mainline has it; the branch's other edits to that record fold into the deletion. A fact
created and deleted again on the branch, or a person or family the branch both created and deleted, is
not listed. The fact type and owner of an updated or deleted life event come
from its stream folded as the branch sees it (one set-based read per side), so the check never reads
the read model per change. It is computed from the append-only log, so a terminal branch answers
too.

**Branch health** (`GET /branches/{id}/health`). `ValidationService` and `QualityService` take a
branch scope (`…On(ctx, branchID, …)`; the existing mainline methods delegate with
`MainBranchID`), reading persons, families, sources and the GPS artifacts with paged overlay lists
and every child link with the new set-based `ReadModelStore.ListAllFamilyChildren` (all three
backends; orphan detection no longer reads children once per family). The health check runs the
validation, per-person quality and duplicate checks over the branch's view and the mainline's, keys
every finding by record ids (a validation issue by code, record, related record and occurrence; a
quality issue by person and text; a duplicate by the two person ids), and returns the branch's
findings the mainline lacks, plus a count of the mainline's the branch resolves. Only an active
branch has a view, so an unknown or terminal branch is `404`, as for a `?branch=` read. The
`/quality` endpoints and page stay mainline and keep their `MainlineNotice`; a branch's own checks
are read in its merge review.

## Implementation Note — family member names resolve at read time (#1207, delivered)

Families used to store their partners' and children's names (`families.partner*_given_name` /
`partner*_surname`, `family_children.person_given_name` / `person_surname`,
`pedigree_edges.father_name` / `mother_name`), and a rename rewrote them only on the rows stored
under its own scope (#1129). So a branch rename never reached a family the branch had not edited,
and a main rename never reached a branch's shadow of a family. Writing branch rows to carry the name
would hide main's later edits to those families (the live overlay above), so the names are no longer
stored at all: every family, child-link and pedigree-edge read resolves them from the person overlay
of the scope it reads (`repository.ResolveFamilyNames`, `ResolveFamilyChildNames`,
`ResolvePedigreeEdgeNames`), with one batched `GetPersonsByIDs` per call on every backend. A member
the scope cannot see reads with an empty name. `GetFamilyChildrenByFamilyIDs` orders child links by
the resolved names (`repository.CompareFamilyChildren`). `RenameFamilyMember` is gone, and the name
columns stay in both SQL schemas unread and unwritten (no table rebuild).

Verified by `TestFamilyMemberNames_Parity` (memory/SQLite/PostgreSQL),
`TestProjector_FamilyMemberNamesFollowThePerson` and `TestFamilyMemberNames_FollowTheBranch`
(`internal/integration`, all three backends).
