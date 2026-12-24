# Architecture Decision Records

Project-wide architectural decisions for my-family.

## What Are ADRs?

Architecture Decision Records document significant technical decisions:
- Why a particular approach was chosen
- What alternatives were considered
- The context and consequences of the decision

## Using the Template

```bash
# Create a new ADR
cp docs/adr/TEMPLATE.md docs/adr/NNN-title.md
```

Number ADRs sequentially (001, 002, etc.).

## Template

See [TEMPLATE.md](./TEMPLATE.md) for the ADR structure.

## Decisions

- [001-event-sourcing-cqrs.md](./001-event-sourcing-cqrs.md) - Event sourcing with CQRS-lite as the foundation for audit trails and future git-style workflows
- [002-dual-database-strategy.md](./002-dual-database-strategy.md) - PostgreSQL primary with SQLite fallback for flexible deployment
- [003-synchronous-projections.md](./003-synchronous-projections.md) - Synchronous projections for MVP simplicity (with migration path)
- [004-single-binary-deployment.md](./004-single-binary-deployment.md) - Embedded frontend via go:embed for simple self-hosting
- [005-research-branch-data-model.md](./005-research-branch-data-model.md) - Research branches as a shared-log/`branch_id`-overlay model, with merge and conflict semantics
- [006-schema-evolution.md](./006-schema-evolution.md) - Read-model schema version with fail-fast `myfamily rebuild`, and event upcasting on decode
- [007-access-model.md](./007-access-model.md) - Mandatory sign-in with anonymous as a configurable principal, owner/editor/viewer roles as tree memberships, and accounts outside the event log
- [008-privacy-model.md](./008-privacy-model.md) - Living-person rule, private flag (GEDCOM `RESN`), "Living" placeholder, and redaction at two choke points
- [009-place-data-model.md](./009-place-data-model.md) - Place records resolved from each event's own text by one matching key, with aliases, a parent hierarchy, and coordinates on the place that an event may override
- [010-backup-archive-format.md](./010-backup-archive-format.md) - Backups as a zip of the event log plus the tables held nowhere else, verified by a SHA-256 manifest, restored into an empty database on either backend by replay
- [011-store-schema-migrations.md](./011-store-schema-migrations.md) - Numbered migrations with a version stamp for the tables outside the rebuild (event log, accounts, settings), applied at start-up, refusing a newer database, never ignoring a failure
- [012-historical-events.md](./012-historical-events.md) - Historical events on timelines from a bundled CC0 Wikidata set, matched by lifetime and the country at the top of each place, read-only until user-entered events follow
- [013-gedcom-extension-structures.md](./013-gedcom-extension-structures.md) - GEDCOM extension structures the app does not model kept as written on the row they sit under and written back in place on export
- [014-multi-stream-append.md](./014-multi-stream-append.md) - A command's events appended in one transaction even across streams, through a multi-stream append with the same per-stream optimistic-concurrency check
- [015-photo-person-tags.md](./015-photo-person-tags.md) - People in a photo as tag records (photo, optional person, box in pixels of the original) on their own streams, written to GEDCOM 7 as `CROP` links from each tagged person and read back from them
- [016-historical-place-lookup.md](./016-historical-place-lookup.md) - Wikidata as an opt-in second geocoder provider for historical place names, chosen on a measured 56-name test set; fallback matching and date-aware ranking measured and dropped
- [017-gedcom-import-shape.md](./017-gedcom-import-shape.md) - GEDCOM import in two passes over the spooled upload: the first checks and indexes the file with nothing written, the second converts and stores one record at a time; its prototype measured at 46 MB peak heap against 573 MB for 50,000 people
- [018-gedcom-import-write-batching.md](./018-gedcom-import-write-batching.md) - Accepted, implemented by #2192: GEDCOM import's store step in one transaction across the event store and the read model, a savepoint per record, so a failed or stopped import leaves nothing; tree writes refused while it stores; 96 s against 198 s for 50,000 people on SQLite
- [019-merge-revert.md](./019-merge-revert.md) - Accepted, implemented (#1613, #842, #1614): how each event a merge replays is undone, restored records as `*Restored` events, later edits decided per record, the whole revert in one `AppendStreams` call; a merge that combined two people is refused
- [020-media-files-on-disk.md](./020-media-files-on-disk.md) - Uploads as immutable files named by SHA-256 in an optional media directory, media events carrying the hash, the one-time log rewrite, backup format 2, and a user's own read-only media folder

## Related

- [../ETHOS.md](../ETHOS.md) - Guiding principles that inform decisions
- [../../CONTRIBUTING.md](../../CONTRIBUTING.md) - Development workflow
