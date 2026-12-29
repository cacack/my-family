# Architectural Invariants

Rules that must hold true in the my-family codebase. Violations break architectural contracts.

---

## How to Use This Document

- **During Development**: Check your changes don't violate any invariants
- **During PR Review**: Verify invariants remain intact
- **In CI**: Automated tests verify testable invariants
- **When Adding Features**: Ensure new code establishes invariants for new patterns

---

## Invariant Categories

### Event Sourcing Invariants (ES) - Source: [ADR-001](./adr/001-event-sourcing-cqrs.md)

| ID | Rule | Verification |
|----|------|--------------|
| **ES-001** | All state changes emit domain events | Code review: no direct ReadModelStore writes in command handlers |
| **ES-002** | Events are append-only, never modified or deleted. Three steps are the only exceptions, and none goes through `EventStore`. Two are whole-log: a restore writes a backup's log into an empty database ([ADR-010](./adr/010-backup-archive-format.md) §4), and the owner's Empty tree removes the whole log with the read model, branches and snapshots in one transaction, keeping the carried tables (accounts, settings, auth audit, API tokens) (#1869). The third changes events in place: `myfamily move-media` replaces the file bytes in media events with the hash of the same bytes, stored in the media directory and verified first; it changes nothing else ([ADR-020](./adr/020-media-files-on-disk.md) §4, #2248). No other step changes an event, and no step removes some events and keeps others | EventStore interface has no Update/Delete methods; `TestEmptyTree_ThenImportMatchesANewInstance` (`internal/integration`) for the Empty tree; `TestMoveMedia*` (`internal/storage`, both databases) for `move-media` |
| **ES-003** | Every domain entity has a `Version` field | Schema inspection; compile-time check |
| **ES-004** | Projections can be rebuilt from events | Projection rebuild test exists |
| **ES-005** | Events implement `Event` interface (`EventType()`, `AggregateID()`, `OccurredAt()`) | Compile-time interface satisfaction |
| **ES-006** | Event factories use `NewBaseEvent()` for consistent timestamps | Code review; factory tests |
| **ES-007** | `DecodeEvent()` handles all event types | Integration test with all event types |
| **ES-008** | Every event type is classified in the history catalog — mapped to a `ChangeEntry` type and action, or explicitly excluded — and the global history filters exclusions in the store, before pagination ([HISTORY-EVENT-TYPES.md](./HISTORY-EVENT-TYPES.md)) | `TestHistoryCatalog_CoversEveryEventType`, `TestGetGlobalHistory_PaginatesOverShownEntries` (`internal/query`, all backends) |
| **ES-009** | Every command append goes through the handler's attributing event store, which records the context's actor (`domain.ContextWithActor`) as `EventMetadata.UserID`; an explicitly stamped event's metadata is never overwritten, so a merge's replayed change keeps its original author (#1407). The sign-in middleware sets the actor from the session or API token (AC-002); in open mode none is set and events are written authorless | `TestHandlerConstructors_AttributeAppends`, `TestAttribution_EveryCommandRecordsTheActor`, `TestAttribution_MergeKeepsTheOriginalAuthor`, `TestAttributingEventStore_NeverOverwritesAStamp` (`internal/command`) |
| **ES-010** | A command's events are appended in one transaction, even across streams: a command that writes several streams passes them all to one `executeStreams` call, which makes one `EventStore.AppendStreams` call, so a failure on any stream stores none of them. An entry without events only checks its stream, for a command that relies on a stream it does not write (#2047); the exceptions are listed on `executeStreams` and in [ADR-014](./adr/014-multi-stream-append.md) | `TestEventStore_AppendStreams` and `TestEventStore_CheckOnlyRace` (`internal/repository/{memory,sqlite,postgres}`); `TestMediaGroup_RemovalsRace` and `TestLinkMedia_Races*` (`internal/command`); `TestUpdateMedia_FailedGroupMarkWritesNothing`, `TestRollbackMedia_FailedGroupMarkWritesNothing`, `TestCreateEvidenceAnalysis_FailedConflictWritesNothing`, `TestUpdateEvidenceAnalysis_FailedConflictWritesNothing`, and for every command the failure-injection suite `TestFailureInjection_FailedCommandLeavesNothingBehind` with `TestFailureInjection_CoversEveryCommand` (`internal/command`, #1957) |

### Database Invariants (DB) - Source: [ADR-002](./adr/002-dual-database-strategy.md)

| ID | Rule | Verification |
|----|------|--------------|
| **DB-001** | Both PostgreSQL and SQLite pass identical interface tests | Shared test suite runs against both |
| **DB-002** | `EventStore.Append` fails on version mismatch (optimistic locking), scoped per `(stream_id, branch_id)` — see BR-005 | Concurrency test |
| **DB-003** | `ReadModelStore` returns `nil` (not error) for missing entities | Interface contract test |
| **DB-004** | No PostgreSQL-specific features without SQLite fallback or graceful degradation | Feature parity checklist |
| **DB-005** | For the same plain or fuzzy query, name search finds the same set of people on both databases, except the known differences in ADR-002 "Name Search" (PostgreSQL's tsvector arm also matches reordered, stemmed or punctuation-wrapped words; case folding and fuzzy word splitting under a non-UTF-8 PostgreSQL ctype; Soundex; which matches fill `limit` on plain search). PostgreSQL: tsvector + `ILIKE` substring, pg_trgm. SQLite: the `ILIKE` substring rules in Go (`ilike_contains`), pg_trgm similarity ported to Go — no FTS5 | `internal/integration/search_parity_test.go` (every backend), `internal/repository/like_test.go` (Go `ILIKE` vs PostgreSQL), `internal/repository/trigram_test.go` (Go similarity vs pg_trgm) |
| **DB-006** | Event store and read model table names are disjoint — both stores may share one database | Integration harness builds both stores on a single database per backend |
| **DB-007** | On a database predating the `life_events` rename, the read model store must be constructed before the event, account and settings stores (each runs the store migrations); the store schema's baseline migration ([ADR-011](./adr/011-store-schema-migrations.md)) refuses (`ErrReadModelEventsTable`) rather than mutating a read-model table | Per-backend legacy-migration tests in `internal/repository/{sqlite,postgres}/` |
| **DB-008** | `serve` runs on the backend its config selects — `DEMO_MODE` → memory, `DATABASE_URL` → PostgreSQL, otherwise SQLite at `SQLITE_PATH` — and refuses to start if that backend cannot be opened; it never silently falls back to memory | `internal/storage/storage_test.go` (selection per config, restart-persistence on SQLite and PostgreSQL, unreachable-database refusals); `make check-release-sqlite` (a cgo-less, release-style binary serves from SQLite) |
| **DB-009** | `serve` refuses a read model whose stamped schema version is not `repository.ReadModelSchemaVersion` and names `myfamily rebuild`; it never rebuilds on its own. The rebuild re-creates the read-model tables and stamps the version ([ADR-006](./adr/006-schema-evolution.md)) | `TestReadModelSchema_*` in `internal/integration/` (all backends), `TestSQLite_ServeRefusesReadModelOfAnotherSchema` (`internal/storage`) |
| **DB-010** | A change to the shape of a migrated table (the event log, account, settings and geocoder cache tables listed in ADR-011 §1) is a new numbered migration at the end of both backends' lists, under the same name, with a test that runs it against the previous shape; a released migration is never edited. Every command that opens the store applies pending migrations, each in its own transaction, logged before it runs; a failure rolls back and stops start-up, and a database stamped newer than the binary is refused ([ADR-011](./adr/011-store-schema-migrations.md)) | Code review of every diff that touches these tables' DDL; `TestStoreMigrations_*` in `internal/repository/{sqlite,postgres}/`, `TestStoreMigrations_SameOnBothBackends` (the two lists match) and `Test*_RefusesNewerStoreSchema` in `internal/storage/`, `TestCommands_RefuseNewerStoreSchema` (`cmd/myfamily`) |

### Projection Invariants (PR) - Source: [ADR-003](./adr/003-synchronous-projections.md)

| ID | Rule | Verification |
|----|------|--------------|
| **PR-001** | Projections update in same transaction as event append | Code review; transaction test |
| **PR-002** | Read model version matches event stream version | Version consistency test |
| **PR-003** | Deleted entities removed from read model | Deletion projection test |
| **PR-004** | New event types have corresponding projection handlers | Projection coverage check |
| **PR-005** | A live (synchronous) projection sees the same event a replay decodes: `Handler.execute` canonicalizes every `*Updated` changes map to its JSON shape (`repository.CanonicalizeChanges`) before append and projection, so projections read change values only in their decoded form (strings, `float64`, `[]any`, `map[string]any`, nil to clear) (#848) | `TestUpdatedCommands_LiveProjectionMatchesReplay` in `internal/integration/` (every `*Updated` command, all backends) |

### Deployment Invariants (DP) - Source: [ADR-004](./adr/004-single-binary-deployment.md)

| ID | Rule | Verification |
|----|------|--------------|
| **DP-001** | Single binary contains embedded frontend | Build verification |
| **DP-002** | Development mode supports frontend hot reload | Manual verification |
| **DP-003** | API and frontend served from same origin (no CORS needed) | Configuration check |

### Branch Invariants (BR) - Source: [ADR-005](./adr/005-research-branch-data-model.md)

| ID | Rule | Verification |
|----|------|--------------|
| **BR-001** | Every branch event carries a `branch_id`; `main` is the reserved branch id (`uuid.Nil` / `domain.MainBranchID`) | `TestHandler_Unscoped_WritesMain` (`internal/command`): an unscoped handler tags every stored event `MainBranchID`; `branch_scenario_test.go` in all three backends asserts branch events carry the branch id |
| **BR-002** | Branch events append to the shared global log, never a separate store (upholds ES-002) | Code review: one `EventStore.Append` path taking a `repository.AppendScope`; `ReadBranch` filters the shared log by `branch_id` — no per-branch store type exists |
| **BR-003** | Read-model rows carry `branch_id`; queries default to `main`, branch rows shadow `main` (copy-on-write overlay), deletes write tombstone rows. A branch's overlay is purged when the branch reaches a terminal status — `merged` or `archived` — so no terminal branch retains an isolated view; its events stay in the log, so its research remains reconstructible from them (`GET /branches/{id}/research`, #836) | `internal/repository/{memory,sqlite,postgres}/branch_scenario_test.go` (overlay, tombstone, `PurgeBranch` on `BranchDeleted`); `TestProjector_BranchMergedPurgesOverlay` (`internal/repository`) for the merge purge; `TestBranchIsolation*` in `internal/command` and `internal/api`; `TestBranchLifecycle_EndToEnd` (`internal/integration`) asserts branch isolation on every backend, and that a merged branch is no longer readable — note it does **not** prove the purge itself, since the API refuses a terminal branch by status before reaching the read model. `TestBranchConflict_EditEdit` (`internal/integration`) proves the merge purge on every backend: after a main-wins merge, a store-level read on the merged branch falls back to main's value rather than the branch's discarded overlay. `TestBranchClose_ResearchRetained` (`internal/integration`) proves on every backend that a closed branch's overlay reads 404 and its research logs, analyses and proof summaries are rebuilt from its events |
| **BR-004** | A merge re-appends only a branch's entity/domain mutation events onto `main` (excluding branch-lifecycle events and the `BranchMerged` marker) and records a single `BranchMerged` event; history is never rewritten. Undoing a merge appends events too (#842) | `TestRevertMerge_AppendOnly` and `TestMergeBranch_AppendOnly` (`internal/command`): the branch's own stored events are byte-identical after the merge and `main` gains only new events at new positions. `TestBranchService_PlanMerge_ReplaySetExcludesLifecycleEvents` (`internal/query`) pins the replay set to mutation events only; `TestMergeBranch_PreservesProvenance` (`internal/command`) pins the replayed payload and `OccurredAt` to the originals; `TestMergeBranch_SecondMergeIsRefused` and `TestMergeBranch_ConcurrentClaimLoses` pin the single `BranchMerged`. `TestBranchLifecycle_EndToEnd` and `TestBranchConflict_*` (`internal/integration`) re-verify the replay and both conflict-resolution directions against memory, SQLite and PostgreSQL |
| **BR-005** | Optimistic versioning is per-`(stream_id, branch_id)`. A branch's first write to an aggregate that exists on `main` seeds its version from the version the branch's read shows (#844) — that aggregate's **current** `main` version through the live overlay, or the version of the branch's own cross-stream shadow row (e.g. a source whose citation count a branch citation changed), reported by the command handler as `AppendScope.OverlayVersion` — then increments within the branch; concurrent branches never contend at write time | `runBranchVersioningScenario` — identical copies in `internal/repository/eventstore_test.go` (memory), `sqlite/eventstore_test.go`, `postgres/eventstore_test.go` (DB-001 parity); `TestBranchEditAfterMainCorrection` (`internal/repository/{memory,sqlite,postgres}`) for an aggregate `main` edited after the fork, including one the branch shadows cross-stream; `TestBranchOverlayStreams_*`/`TestBranchOverlayVersion` (`internal/command`) for the overlay-version resolvers; exercised end-to-end by `TestBranchLifecycle_EndToEnd` (`internal/integration`), whose branch edits seed from `main` versions on every backend |
| **BR-006** | A branch-scoped write is legal only for event types whose projection handler writes exclusively branch-keyed rows; any other event type is rejected before the append (`command.ErrEventTypeNotBranchAware`) | `TestExecute_RejectsNonBranchAwareEvent` (`internal/command`); the allowed set in `internal/command/handler.go` is derived from `internal/repository/projection.go`, and `TestBranchAwareEventTypes_LeaveMainUntouched` projects one probe per allowlisted type on a branch and asserts main is unchanged |

> **Implementation status (#669):** BR-003 and the branch-lifecycle side of PR-004 are
> realized for the first read-model slice — Person, PersonName, PersonExternalID, Family,
> FamilyExternalID, FamilyChild, PedigreeEdge — with copy-on-write overlay, tombstones, and
> `PurgeBranch` on `BranchDeleted` across the memory, sqlite, and postgres backends. Identical
> end-to-end scenario tests (`internal/repository/{memory,sqlite,postgres}/branch_scenario_test.go`)
> verify DB-001 parity.
>
> **Implementation status (#676 sub-issue A, [#756](https://github.com/cacack/my-family/issues/756)):**
> the browse and map aggregates — surname index, per-surname person list, place hierarchy,
> per-place person list, per-cemetery person list and map locations — are **delivered** as
> branch-aware reads. They own no `branch_id` of their own: each is computed over the BR-003
> overlay of the seven-type slice, so branch rows shadow `main` and tombstones drop out of the
> aggregate for free. Verified by `TestBranchScenario_AggregateIsolation`
> (`internal/repository/{memory,sqlite,postgres}/branch_scenario_test.go`, one identical copy per
> backend for DB-001 parity),
> `TestBrowseService_BranchScopeReachesStore` and `TestBrowseService_MainOnlyPathsUnscoped`
> (`internal/query/browse_service_test.go`), and the `?branch=` handler tests in
> `internal/api/browse_handlers_test.go`. The frontend allowlist
> (`web/src/lib/api/client.ts`) is pinned to the spec by a drift test in
> `web/src/lib/api/client.test.ts`. Still main-only: brick walls. They are event-sourced since
> [#802](https://github.com/cacack/my-family/issues/802) (`BrickWallSet` / `BrickWallResolved` on the
> person's stream), but not yet on the BR-006 allowlist; branch-scoping them is follow-up under
> [#676](https://github.com/cacack/my-family/issues/676).
>
> **Implementation status (#676 sub-issue B, [#757](https://github.com/cacack/my-family/issues/757)):**
> BR-003 now also covers the person/family facts — LifeEvent, Attribute and Association — on all
> three backends, with the manual `DeletePerson`/`DeleteFamily` cascade extended to them and the
> cemetery index (which reads `life_events`) joining the branch-aware aggregates. Their nine event
> types are on the BR-006 allowlist. Verified by `TestBranchScenario_FactOverlay` and
> `TestReadModelStore_BranchDeleteCascadesFacts` (identical copies per backend), the extended
> `TestReadModelStore_Delete*Cascade` tests, `TestBranchAssociationLifecycle` and
> `TestBranchAwareEventTypes_LeaveMainUntouched` (`internal/command`), and the `?branch=` handler
> tests in `internal/api/fact_branch_handlers_test.go`.
>
> **Implementation status (#676 sub-issue C, [#758](https://github.com/cacack/my-family/issues/758)):**
> BR-003 now also covers the evidence — Source, SourceExternalID, Citation and Note — on all three
> backends. `DeleteSource` cascades to the source's external identifiers and citations on the same
> branch only (replacing the dropped `sources(id)` foreign keys), a citation's denormalized source
> title and its source's citation count resolve through the same branch, and `SearchSources`
> resolves the overlay before it matches. Their nine event types are on the BR-006 allowlist.
> Verified by `TestBranchScenario_EvidenceOverlay` and `TestReadModelStore_DeleteSourceCascade`
> (identical copies per backend), `TestReadModelStore_MigratesEvidenceTablesToBranchKeys`
> (PostgreSQL) and `TestPreEvidence*` (SQLite), `TestBranchEvidenceLifecycle` and
> `TestBranchAwareEventTypes_LeaveMainUntouched` (`internal/command`), and the `?branch=` handler
> tests in `internal/api/evidence_branch_handlers_test.go`.
>
> **Implementation status (#676 sub-issue D, [#759](https://github.com/cacack/my-family/issues/759)):**
> BR-003 now also covers media **metadata** on all three backends. The file bytes are shared, never
> copied per branch: they live on the item's origin row, a branch shadow row stores NULL bytes, and
> `GetMediaWithData` / `GetMediaThumbnail` read them from the winning row else main's; a mainline
> delete keeps main's row as a tombstone while a branch still shows the item through a live shadow
> (ADR-005, "Implementation Note — media metadata"). `DeletePerson`, `DeleteFamily` and
> `DeleteSource` cascade to the owner's media on the same branch only, and the three `Media*`
> event types are on the BR-006 allowlist. Verified by `TestBranchScenario_MediaOverlay` and
> `TestReadModelStore_DeleteCascadesMedia` (identical copies per backend),
> `TestReadModelStore_MigratesMediaToBranchKeys` (PostgreSQL) and
> `TestPreMediaBranchSchemaRefusesBranchWrites` (SQLite), `TestBranchMediaLifecycle` and
> `TestBranchAwareEventTypes_LeaveMainUntouched` (`internal/command`), and the `?branch=` handler
> tests in `internal/api/media_branch_handlers_test.go`.
>
> A row whose file is in the media directory holds its hash in place of the bytes, and the same rule
> covers it ([ADR-020](./adr/020-media-files-on-disk.md) §2): `TestBranchScenario_MediaOverlayHashes`
> runs the same scenario with hashes, on each backend.
>
> **Implementation status (#676 sub-issue E, [#760](https://github.com/cacack/my-family/issues/760)):**
> BR-003 now also covers the GPS artifacts — EvidenceAnalysis, EvidenceConflict, ResearchLog and
> ProofSummary — on all three backends. Every filtered read (per fact, per subject and
> `ListUnresolvedConflicts`) resolves the overlay before it applies its predicate, so a branch that
> resolves an evidence conflict no longer lists it as unresolved while main still does.
> `DeletePerson` and `DeleteFamily` cascade to the GPS artifacts about the deleted subject on the
> same branch only. The eleven GPS event types are on the BR-006 allowlist; a merge refuses a
> replayed artifact whose subject will not exist on main (`ErrMergeDanglingReference`), and the
> merge conflict scan compares `EvidenceConflictResolved`. (An *evidence* conflict is a genealogical
> finding and has nothing to do with BR-004's *merge* conflicts.) Verified by
> `TestBranchScenario_GPSOverlay` and `TestReadModelStore_DeleteCascadesGPS` (identical copies per
> backend), `TestReadModelStore_MigratesGPSArtifactsToBranchKeys` (PostgreSQL) and
> `TestPreGPSBranchSchemaRefusesBranchWrites` (SQLite), `TestBranchGPS_*`,
> `TestMergeBranch_GPS*` and `TestBranchAwareEventTypes_LeaveMainUntouched` (`internal/command`),
> and the `?branch=` handler tests in `internal/api/gps_branch_handlers_test.go`. With it every
> #676 sub-issue is delivered.
>
> **Implementation status ([#834](https://github.com/cacack/my-family/issues/834)):** `PersonMerged`
> is on the BR-006 allowlist, so person merge works on a branch. Its projection reaches across
> aggregates (names, facts, citations, media, GPS artifacts, families, child links and pedigree
> edges) and every write goes through the overlay; the merged person is tombstoned on the branch
> only. BR-004 carries it: the branch merge replays it after every stream that mentions the merged
> person (and after a branch-created survivor's creation), refuses it over main's cross-stream
> changes to the two persons (merged elsewhere, or a conflicting child family), the conflict scan compares it against main's edits of both persons, and the
> dangling-reference checks follow its survivor and the branch's merge chains. Verified by
> `TestBranchScenario_PersonMerge` (identical copies per backend), `TestBranchPersonMerge_*`
> (`internal/integration`, over HTTP on all three backends), the `PersonMerged` probe of
> `TestBranchAwareEventTypes_LeaveMainUntouched` and `internal/command/branch_person_merge_test.go`.
>
> **Implementation status ([#1036](https://github.com/cacack/my-family/issues/1036)):** duplicate-pair
> dismissals are a branch-scoped entity from the start: `DuplicateDismissed` / `DuplicateRestored`
> live on the pair's own stream, project into the branch-keyed `duplicate_dismissals` table on all
> three backends (a branch restore of a mainline dismissal is a tombstone; `PurgeBranch` drops the
> branch's rows), are on the BR-006 allowlist, replay on merge (BR-004), and are compared by the
> merge conflict scan as one `not_a_duplicate` field. Verified by
> `TestBranchScenario_DuplicateDismissals` (identical copies per backend),
> `TestBranchDuplicateDismissal*` and the two probes of `TestBranchAwareEventTypes_LeaveMainUntouched`
> (`internal/command`), and `TestDismissDuplicate_OnBranch` (`internal/api`).
>
> **BR-003's scope is bounded by decision, not only by progress.** Extending branch-scoping to the
> pending entity types was #676 (complete with #760), but four entities — Submitter, Repository,
> RepositoryExternalID and LDSOrdinance — will never carry a `branch_id`: they are file-/archive-level
> metadata and transcribed sacramental records, not claims a research hypothesis forks. Recorded in
> [ADR-005, "Entities that stay main-only"](./adr/005-research-branch-data-model.md#entities-that-stay-main-only)
> ([#761](https://github.com/cacack/my-family/issues/761)).
>
> **Implementation status (#670):** BR-005 and BR-006 arrived with the branch lifecycle
> (create / isolate / compare / archive) and the `?branch=` HTTP scope. Branch **writes** cover a
> narrower set of entity types than branch **reads** (BR-006 rejects the rest), but for the types
> they do cover the command layer resolves its reads through the branch overlay too, so a branch is
> fully editable rather than write-once — see the branch column of
> [INTEGRATION-MATRIX.md](./INTEGRATION-MATRIX.md#entity-status-matrix). GEDCOM import/export,
> and rollback stay main-only by design. `ReadByStream` is branch-filtered so branch edits never leak
> into an entity's mainline audit trail; person and family history take `?branch=` for the
> branch's own view of the stream (#824, `HistoryService.GetEntityHistoryOn`), and rollback and
> restore points refuse `?branch=` with 409 (`TestRollback_RefusedOnBranch`, `internal/api`).
>
> **Implementation status (#55):** BR-004 is realized and verified. `Handler.MergeBranch`
> (`internal/command/branch_merge_commands.go`) replays a branch's mutation events onto `main`
> from the plan `BranchService.PlanMerge` (`internal/query/merge_conflicts.go`) builds, and
> `POST /branches/{id}/merge` exposes it. The `active → merged` claim is atomic — `BranchMerged`
> is appended to the branch's own stream under BR-005's per-`(stream_id, branch_id)` uniqueness
> before anything is written to `main`, so exactly one of two concurrent merges wins. The claim
> and the replay are **not** one transaction; see the "Implementation Note — merge" section of
> [ADR-005](./adr/005-research-branch-data-model.md) for the failure mode and its bound.
> The plan is pinned to the `main` stream versions it was computed against
> (`MergePlan.MainStreamVersions`), captured **before** `PlanMerge` reads `main`'s side of the
> diff, checked before the claim and re-asserted per stream during the replay, so a mainline write
> landing after the conflict verdict is refused (`command.ErrMergePlanStale`,
> `409 merge_plan_stale`) rather than silently overridden (#698). Capturing the pin after that read
> instead would make it newer than the verdict and re-open the hole silently.
> `TestMergeBranch_StalePlanRefusesWriteInsideThePlanningWindow` (the ordering),
> `TestMergeBranch_StalePlanRefuses` and
> `TestMergeBranch_StalePlanRefusesBranchCreatedStream` (`internal/command`) pin it.
> BR-003's terminal-status purge now also fires on merge.
> Partial merge / cherry-pick remains out of scope, per ADR-005 §Merge.

### Access Invariants (AC) - Source: [ADR-007](./adr/007-access-model.md)

| ID | Rule | Verification |
|----|------|--------------|
| **AC-001** | Accounts (`users`, `tree_memberships`, `sessions`, `api_tokens`, `invites`, `password_resets`, `auth_audit`) live in plain tables on every backend, never in the event log, and `myfamily rebuild` leaves them untouched. Passwords are stored only as argon2id hashes and session, API, invite and reset tokens only as SHA-256 hashes | `TestAccountStore_Contract`, `TestAccountStore_ManagementContract`, `TestAccountStore_APITokenContract`, `TestRebuild_KeepsAccounts` (`internal/storage`, all backends), `TestAuth_SecretsStayOutOfLogs` (`internal/api`), `TestSignIn_StoresTokenHashed` (`internal/auth`) |
| **AC-002** | The acting user (`domain.ContextWithActor`) comes only from a valid session cookie or personal API token (`Authorization: Bearer`), resolved by the `authenticate` middleware; no other request field or header can name it | `TestAuth_ChangesCarryTheSignedInUser`, `TestAuth_SignInAndOut`, `TestAPITokens_AttributedAndAudited` (`internal/api`) |
| **AC-003** | The API fails closed: outside open mode, every `/api/` route whose role is not `public` answers 503 `SETUP_REQUIRED` without an owner and 401 without a session; a `Config` without `AuthMode` requires accounts, and `NewServer` refuses to build one without `WithAuth` | `TestAuth_SetupMode`, `TestAuth_SignInAndOut`, `TestNewServer_RequiresAuthOutsideOpenMode` (`internal/api`), `TestOpenMode_ZeroConfigFailsClosed` (`internal/config`) |
| **AC-004** | Authorization is default-deny: every operation in `openapi.yaml` declares its minimum role as `x-min-role` (`public`, `viewer`, `editor` or `owner`), including the routes registered by hand, which `oapi-codegen.yaml` leaves out of the generated server; the `authenticate` middleware refuses, before any handler runs, a request below the route's role (403 `FORBIDDEN`) and a route that declares no role, for everyone, open mode included | `TestOpenAPI_EveryOperationDeclaresARole`, `TestRouteRoles_CoverEveryRoute`, `TestAuthenticate_RefusesAnUndeclaredRoute`, `TestRoles_EveryRouteForEveryRole` (`internal/api`) |
| **AC-005** | A tree always keeps an active owner: the last owner who is not disabled can be neither demoted nor disabled, which `AccountStore` refuses in the write itself so it holds across processes sharing a database. Accounts are created only by setup, `myfamily user create` or a single-use, expiring invite; there is no self-registration. Disabling a user or resetting their password ends their sessions, a reset also removes their API tokens, and changing their own password ends their others. Disabling or demoting an owner revokes the invite and reset links they issued, and an owner can revoke any pending link, which then fails as an expired one does. Disabling a user, demoting an owner, changing a password and resetting one are all or nothing: `AccountStore` writes the change and removes the sessions, links and (for a reset) API tokens it ends in one transaction, so a failed removal leaves no change and the caller sees the error. An API token is issued only through a session its user still holds, which `AccountStore` checks in the insert, so a reset never leaves behind a token created while it ran. The `auth_audit` log is append-only: `AccountStore` can only add to it, read it and remove entries older than the retention (`AUTH_AUDIT_RETENTION_DAYS`, pruned at sign-in and server start); no entry is ever changed. Entries become visible in ID order (PostgreSQL appends under an advisory lock), so the keyset pager never skips one that commits late. Writing it is best-effort, not atomic with the action: an entry is appended only after its action has succeeded, outside that action's transaction, so the log never records an account change that did not happen, but it can miss one. When the append fails (or the process stops before it), the action stands and its caller still sees success; the lost entry is logged at error level, naming its action. Failed sign-ins and anonymous-access changes are recorded the same way | `TestSetRole_AndLastOwner`, `TestSetDisabled_EndsSessionsAndRefusesSignIn`, `TestPasswordReset`, `TestUpdateAccount`, `TestAuthAudit_RecordsEachAction`, `TestAudit_FailureDoesNotFailTheAction`, `TestAccountActions_FailedCleanupChangesNothing`, `TestResetPassword_FailedTokenRevocationChangesNothing`, `TestAPIToken_RefusedOnceTheSessionEnds`, `TestSignIn_PrunesOldAuditEntries`, `TestPrune_WithoutSignIn`, `TestLinks_RevokedWhenIssuerDisabledOrDemoted`, `TestSetRole_RevokesLinksIssuedAfterAStaleRead`, `TestLinks_ListAndRevokePending` (`internal/auth`), `TestNewAPIServer_PrunesAuthAudit` (`cmd/myfamily`), `TestUsers_NoSelfRegistration`, `TestUsers_InviteAcceptAndManage`, `TestAnonymous_AccessChangeOutlivesAFailedAuditWrite` (`internal/api`), `TestAccountStore_LastOwnerContract`, `TestAccountStore_FailedRevocationChangesNothing`, `TestAccountStore_FailedResetTokenRevocationChangesNothing`, `TestAccountStore_AuditRetentionContract`, `TestAccountStore_AuthAuditVisibleInOrderContract`, `TestLastOwner_TwoServicesRace` (`internal/storage`) |

### Privacy Invariants (PV) - Source: [ADR-008](./adr/008-privacy-model.md)

| ID | Rule | Verification |
|----|------|--------------|
| **PV-001** | Every query service and read handler reads the read model through `query.PrivacyStore`, which applies `repository.Privacy` for the principal on the context; only the command handler and the demo seeder hold the raw store. The decorator does not embed `ReadModelStore`, so a new store method must decide its redaction, and a table names every method that passes through (tests check the redaction of each list; a redacted method that needs an ID, a name or text is only declared there and needs its own test). A context with no principal is anonymous | `TestPrivacy_QueryServicesReadThroughTheDecorator` (`internal/api`), `TestPrivacyStore_EveryMethodIsClassified`, `TestPrivacyStore_RedactedListsHideProtectedRecords` (`internal/query`), `TestPrivacyFrom_MissingPrincipalFailsSafe` (`internal/repository`) |
| **PV-002** | Lists, searches and aggregates exclude protected records in the query (`ListOptions.Privacy`, `SearchOptions.Privacy`, the `privacy` argument of the browse, map and brick-wall aggregates), never by filtering a page or a count, so totals count only what is listed; the Go form (`repository.Privacy`) and each backend's SQL form agree on one table of cases. `ListEvents` and `ListAttributes` take `ListOptions.Privacy` and exclude the rows whose owner (a person, or a family that is private or has a protected partner) is not shown. A list whose rule depends on other records (sources, citations, notes, associations, LDS ordinances, evidence, duplicate dismissals) is instead read whole by `query.PrivacyStore`, filtered, then paged (`listShown`), which keeps the same guarantee | `TestPrivacy_GoAndSQLFormsAgree`, `TestPrivacy_ListsTestTheBranchRow`, `TestPrivacy_FactListsExcludeHiddenOwners`, `TestPrivacy_RecordSurfacesOnEveryBackend` (`internal/integration`, all backends) |
| **PV-003** | Every `operationId` in `openapi.yaml` has a row in ADR-008's read-surface table, except editor- and owner-only writes | `TestPrivacy_EveryOperationHasAReadSurfaceRow` (`internal/api`) |
| **PV-004** | Every query service method that returns event-log output (change entries, merge conflicts and records, restore points, changed facts, archived research) runs it through the event-output redactor (`changeRedactor`, ADR-008 §5b), which applies `repository.Privacy` through `query.PrivacyStore`: it is active for a service that reads through the decorator, so PV-001 wires it. Only the merge and rollback commands' own inputs are exempt | `TestChangeRedactor_EveryEventLogOutputIsProbed`, `TestChangeRedactor_EveryEventLogSurface` (`internal/query`), `TestPrivacy_EventLogSurfacesOnEveryBackend` (`internal/integration`, all backends) |

### Place Invariants (PL) - Source: [ADR-009](./adr/009-place-data-model.md)

| ID | Rule | Verification |
|----|------|--------------|
| **PL-001** | Place text on an event is never rewritten by a place operation: the matching key is stored beside the text, and every read returns the text as recorded | `placetest.RunMatching` (`internal/testutil/placetest`, run by `TestPlaceMatching` in all three backends) checks each person's places and each burial's place come back verbatim |
| **PL-002** | `repository.PlaceKey` is the only place-matching rule and no SQL implements it: each place-bearing row stores its key in a key column (`birth_place_key`, `death_place_key`, `marriage_place_key`, `place_key`) computed in Go on save, and the place browser, the per-place person list, the cemetery index and the per-cemetery list compare those columns | `TestPlaceMatching` (all three backends), `TestNoSQLPlaceMatchingRule` (`internal/repository`: no SQL store transforms a place text or registers a place function), `TestRebuild_FillsPlaceKeys` (`internal/repository/{sqlite,postgres}`) |
| **PL-003** | The matching rule and the place ID do not change without an ADR: the rule's case fold is the pinned `placeFoldTable` (Unicode 15.0, `placefold_gen.go`), not the Go release's tables, and a place's ID is `repository.PlaceID`, `UUIDv5(PlaceNamespace, key)`, with `PlaceNamespace` defined beside `PlaceKey` | `TestPlaceKey` (the ADR-009 §1 vectors), `TestPlaceKeyFoldTable` (a checksum of the fold of every code point), `TestPlaceKeyFoldTable_MatchesRule`, `TestPlaceID` (pins the ID of `boston,ma`) (`internal/repository`) |
| **PL-004** | Every row of `place_aliases` resolves to a place that is not itself absorbed, and no place is beneath itself: the projector applies `PlaceAliased`, `PlaceUnaliased` and a `PlaceUpdated` parent in log order, ignores an alias or a parent that would close a cycle, counted through aliases and default parents (`repository.StatePlaceAlias`, `PlaceAliasClosesParentCycle`, `PlaceParentClosesCycle`), and recomputes every resolved key after each alias event, so a rebuild gives the same rows. Record reads, the map, the list of places, the cemetery pair and the place browser resolve through it; the browser and the people at a place share one `repository.PlaceTree` walked in Go (ADR-009 §4), which breaks a cycle only an unalias can leave at its smallest key | `TestStatePlaceAlias`, `TestPlaceParentClosesCycle`, `TestPlaceAliasClosesParentCycle`, `TestBuildPlaceTree_BreaksCycles` (`internal/repository`), `TestRebuildReadModel_PlaceAliasCycle` (`internal/repository`: two cycle-forming events appended straight to the log, all three backends), `placetest.RunPlaceAliases` and `placetest.RunPlaceTree` (all three backends) |
| **PL-005** | Place events are main-only: `PlaceUpdated`, `PlaceAliased`, `PlaceUnaliased` and `PlaceSuggestionDismissed` are not on the BR-006 allowlist, a place command on a branch fails with `command.ErrEventTypeNotBranchAware`, and no place fact table (`places`, `place_aliases`, `place_forms`, `place_external_ids`, `place_dismissals`) has a `branch_id` column, so every branch reads main's facts, aliases and dismissals | `TestPlaceEvents_MainOnly` (`internal/command`: names every place event type, asserts none is in `BranchAwareEventTypes()` and that each place command on a branch fails and appends nothing), `TestPlaceFactTables_NoBranchID` (`internal/repository/{sqlite,postgres}`), `placetest.RunPlaceFacts` and `placetest.RunPlaceAliases` (a branch's map reads main's facts and aliases, all three backends) |
| **PL-006** | No place read returns a name, a pair, a count, an alias or a history entry derived only from records hidden from the principal: `repository.Places` lists a place with facts and no visible use only for a principal who sees everything, and an explicit parent of a visible place for every principal, by its key when no visible record spells it (ADR-009 §10), the privacy decorator returns the facts of visible places only, and the event-output redactor drops the history of a place that is not visible, and of an alias unless both of its places are; a target lists an absorbed place only when a visible record uses it | `TestPrivacyRedaction_Places`, `TestPrivacyRedaction_PlaceFacts`, `TestPrivacyRedaction_PlaceAliases` (`internal/api`: every principal), `TestPlaces_Facts` (`internal/repository`), `placetest.RunPlaceFacts` (a hidden place's pin and facts are absent, all three backends), `placetest.RunPlaceReadsAgree` and `TestPrivacyRedaction_PlaceBrowserOpens` (an explicit parent only hidden records name: shown by the browser and the list alike, every browsed place opens) |

### Domain Model Invariants (DM) - Source: [ETHOS.md](./ETHOS.md) + Code Patterns

| ID | Rule | Verification |
|----|------|--------------|
| **DM-001** | Every domain entity has UUID `ID` field set by constructor | `NewX()` factory tests |
| **DM-002** | Domain entities have `Validate()` method | Interface check |
| **DM-003** | GEDCOM-representable entities have `GedcomXref` field | Schema inspection |
| **DM-004** | Validation errors use `ValidationError` type with `Field` + `Message` | Error type check |
| **DM-005** | `GenDate` used for all genealogical dates (supports qualifiers) | Type usage audit |
| **DM-006** | Enum types have `IsValid()` method | Enum pattern check |

### Data Integrity Invariants (DI) - Source: [ETHOS.md](./ETHOS.md) - "Respect the Data"

| ID | Rule | Verification |
|----|------|--------------|
| **DI-001** | Required fields enforced by `Validate()` | Validation tests |
| **DI-002** | Date ordering enforced (death >= birth) where applicable | Validation tests |
| **DI-003** | GEDCOM import/export is lossless for supported entities | Round-trip test |
| **DI-004** | No data loss on standard operations | Event sourcing ensures (ES-001, ES-002) |
| **DI-005** | A family has at least one partner, except one GEDCOM import keeps with only children (#1848): `CreateFamily` refuses a partnerless family, and `UpdateFamily` (including a `partnerN_id: null` clear) refuses to clear a family's last partner, both with `ErrInvalidFamilyInput` (400); a children-only family stays editable | `TestUpdateFamily_CannotClearLastPartner`, `TestCreateFamily_ValidationErrorsWrapSentinel`, `TestUpdateFamily_ChildrenOnlyFamily` |
| **DI-006** | With `MEDIA_DIR` set, a file is stored before the event that names it is appended, and only Empty tree deletes one, under the media lock ([ADR-020](./adr/020-media-files-on-disk.md) §1, §6) | `TestUploadMedia_StoresFilesBeforeTheEvent` (`internal/command`), `TestMediaDir_FailedWriteAppendsNothing`, `TestEmptyTree_MediaBusy` (`internal/storage`) |

### API Invariants (API) - Source: [CONVENTIONS.md](./CONVENTIONS.md)

| ID | Rule | Verification |
|----|------|--------------|
| **API-001** | All endpoints return standard error format | API error tests |
| **API-002** | List endpoints support pagination via `ListOptions` | Pagination tests |
| **API-003** | HTTP 404 for not found, 400 for validation, 409 for conflict | Status code tests |
| **API-004** | Plural nouns for collections (`/persons`, `/families`) | OpenAPI spec review |
| **API-005** | API changes reflected in OpenAPI spec | oapi-codegen generation check |

### Quality Invariants (QA) - Source: [ETHOS.md](./ETHOS.md) - GPS Compliance

| ID | Rule | Verification |
|----|------|--------------|
| **QA-001** | Quality scores are 0-100 | Score bounds test |
| **QA-002** | Missing required fields generate quality issues | Issue detection test |
| **QA-003** | Orphan persons (no family connections) are flagged | Orphan detection test |

### Test Invariants (TS) - Source: [CONTRIBUTING.md](../CONTRIBUTING.md)

| ID | Rule | Verification |
|----|------|--------------|
| **TS-001** | 85% per-package test coverage | `make check-coverage` |
| **TS-002** | Tests are deterministic (no flaky tests) | CI stability |
| **TS-003** | Table-driven tests preferred for multiple cases | Code review |

---

## Invariant Summary by Source

| Source Document | Invariant IDs | Count |
|-----------------|---------------|-------|
| ADR-001 (Event Sourcing) | ES-001 through ES-007 | 7 |
| ADR-002 (Dual Database) | DB-001 through DB-010 | 10 |
| ADR-003 (Sync Projections) | PR-001 through PR-005 | 5 |
| ADR-004 (Single Binary) | DP-001 through DP-003 | 3 |
| ADR-005 (Research Branches) | BR-001 through BR-006 | 6 |
| ADR-007 (Access Model) | AC-001 through AC-005 | 5 |
| ADR-008 (Privacy Model) | PV-001 through PV-003 | 3 |
| ADR-009 (Place Data Model) | PL-001 through PL-006 | 6 |
| ETHOS.md | DM-001 through DM-006, DI-001 through DI-006, QA-001 through QA-003 | 15 |
| CONVENTIONS.md | API-001 through API-005 | 5 |
| CONTRIBUTING.md | TS-001 through TS-003 | 3 |
| **Total** | | **68** |

---

## Adding New Invariants

When establishing new architectural patterns:

1. Document the invariant in this file with unique ID (category prefix + number)
2. Reference the source (ADR, ETHOS.md, or new decision)
3. Define verification method
4. Add automated test if possible
5. Update [INTEGRATION-MATRIX.md](./INTEGRATION-MATRIX.md) if it affects feature checklists
6. Update [TESTING-STRATEGY.md](./TESTING-STRATEGY.md) with test mapping

---

## Invariant Violation Process

If you need to violate an invariant:

1. **Stop** - Invariants exist for good reasons
2. **Ask** - Is there a way to achieve the goal without violation?
3. **Document** - If violation is necessary, create ADR explaining why
4. **Update** - Modify invariant or mark as superseded with rationale
5. **Notify** - Ensure downstream documentation is updated

---

## See Also

- [INTEGRATION-MATRIX.md](./INTEGRATION-MATRIX.md) - Feature integration checklists
- [TESTING-STRATEGY.md](./TESTING-STRATEGY.md) - Tests that verify invariants
- [adr/](./adr/) - Architectural decisions these invariants derive from
- [ETHOS.md](./ETHOS.md) - Guiding principles

---

## Related

- [CONVENTIONS.md](./CONVENTIONS.md) - Code patterns and standards
- [../CONTRIBUTING.md](../CONTRIBUTING.md) - Development workflow
