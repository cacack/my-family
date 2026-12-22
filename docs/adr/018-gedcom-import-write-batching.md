# ADR-018: GEDCOM Import Writes — One Transaction, a Savepoint per Record

**Status:** Accepted. Implemented by #2192: an import is all or nothing (see
[Implementation](#implementation-2192)).
**Date:** 2026-12-22
**Decision Makers:** Project maintainer
**Related Features:** [#1651](https://github.com/cacack/my-family/issues/1651) (this spike),
[#2192](https://github.com/cacack/my-family/issues/2192) (the implementation),
[#2190](https://github.com/cacack/my-family/issues/2190) (the two-pass importer, ADR-017),
[#14](https://github.com/cacack/my-family/issues/14) (the benchmark suite and the import budget),
[#629](https://github.com/cacack/my-family/issues/629) and
[#1582](https://github.com/cacack/my-family/issues/1582) (re-import),
milestone Import Robustness

## Context

`storeGedcom` stores an import one record at a time. Each record is appended to the event store
with `EventStore.Append`, which is a transaction of its own, and then projected, which writes the
read model in further statements that each commit on their own. Nothing spans the event store and
the read model: ADR-003 projects after the append's commit, and ADR-014 left `ImportGedcom` out of
`executeStreams` because "one transaction for a whole import is a different design (memory, lock
time) and out of scope". So:

- a 50,000-person import commits hundreds of thousands of times on SQLite: 233,334 appends, and
  each read-model write of their projections;
- a record that fails is reported and the import goes on with the next, and a record whose append
  committed but whose projection failed is in the log and not in the read model until a rebuild;
- an import that is stopped (the request or job is cancelled, the server shuts down) or that the
  server crashes during keeps every record stored before that point, and is not recorded (#2119,
  #2120). Nothing in the app removes a partial import: the owner has to delete what was stored by
  hand or restore a backup taken before it.

ADR-017 (#2117) moves every file-level check into a first pass that writes nothing, so the open
question is only what the second pass, the store loop, commits and when. The milestone review of
Contributor-ready CI asked this decision to state whether a failed import may leave partial data.

## Measurements

`BenchmarkImportBatching` (`internal/command/gedcom_import_batch_bench_test.go`) imports
`syntheticGedcom(50000)`, the file ADR-017 measured (10.0 MB; 50,000 people, each with a name,
sex, a birth with a date, a place and a source citation, and a note of its own; 16,666 families;
116,667 records), into a new database per run:

```bash
go test ./internal/command -run '^$' -bench ImportBatching -benchtime 1x -timeout 90m
```

`MYFAMILY_BENCH_PEOPLE` sets a smaller file. Run on an Apple M2 laptop, Go 1.27.4, at commit
aaebf733 (the benchmark, on base cb42ba25), 2026-12-22, one run per row. No record failed in any run, and every run stored 50,000
people and 16,666 families.

| Store, batch | SQLite (as shipped) | SQLite, tuned |
|---|---|---|
| Today: no batch | 196 s | 204 s |
| Batches of 100 records | 177 s | 143 s |
| Batches of 1,000 records | 150 s | 115 s |
| **One transaction for the whole import** | **124 s** | **94 s** |
| In-memory store (the floor) | 1.7 s | |

"Tuned" adds two pragmas to the prototype's connection: `cache_size` of 64 MB instead of SQLite's
default 2 MB, so a batch's pages are not spilled to the WAL before it commits, and
`temp_store=memory`, so the savepoint journals are not temporary files. They change nothing
without a batch (204 s against 196 s is noise) and cut a whole-import transaction by another 24%.

At 5,000 people the same rows are 13.0 s today, then 9.5, 8.2 and 7.8 s (tuned: 7.3, 6.1 and
5.7 s): batching helps proportionally more on a small tree.

**PostgreSQL was not measured.** Docker is installed on the machine but its daemon was not
running and the session could not start it, so `pgtest` skipped the PostgreSQL rows. The benchmark
has them: with Docker running, or `MYFAMILY_TEST_POSTGRES_URL` set to a server, the command above
prints them next to SQLite's. Each PostgreSQL run uses one connection, as SQLite's do.

### The prototype

The batched rows run the importer unchanged. `protoBatchDB` opens the database on one connection
through a wrapper around its driver. While a batch is open, every transaction a store begins (an
`Append`, a read-model write that uses a transaction) becomes a `SAVEPOINT` inside the batch: its
commit releases the savepoint, and its rollback undoes only its own writes. The import's progress
callback, which runs before each record, commits the batch every N records and begins the next.
Three tests in `gedcom_import_batch_proto_test.go` check it on SQLite: it stores the same persons,
families and number of events as today's import; a whole-import batch stopped partway leaves no
person and no event, where today's import keeps what it stored; and a store transaction rolled
back inside a batch undoes its own row and nothing else.

The prototype puts a savepoint on each store transaction, not on each record, and `database/sql`
still begins a transaction object (and its watcher goroutine) for each one. The decided design
below has one savepoint per record and no transaction object per append, so it does less work than
the prototype; the prototype's numbers are an upper bound for it.

### Where the rest of the time goes

Timing each statement of a tuned whole-import run (97.5 s with the timing on) shows that once the
commits are gone, the largest single cost is not a write:

| Statement | Calls | Time |
|---|---|---|
| Family children by family IDs (`familyChildrenByFamilyIDsQuery`), when a child is linked | 33,332 | 39.0 s |
| Persons by ID, when a family is projected | 133,330 | 10.0 s |
| Insert or update a person row | 100,000 | 6.2 s |
| Families by ID | 83,332 | 4.2 s |
| A stream's version, before an append | 233,334 | 3.0 s |
| Everything else | | 19.2 s |

SQLite's plan for `familyChildrenByFamilyIDsQuery` searches `idx_family_children_branch`, so each
call reads every child link on the branch: the cost of a link grows with the links already stored,
and the import grows faster than the tree. It is a read-model query fix, independent of batching,
and is left to a follow-up issue rather than this decision; at 50,000 people it is about 40% of
what remains after batching.

## Decision Drivers

- Genealogy data is irreplaceable: never corrupt it ([ETHOS](../ETHOS.md)). Half an imported tree,
  with no tool to remove it, is a corrupted tree.
- What a failed import leaves behind must be stated and predictable (#629, #1582, ADR-017).
- The per-record error report stays: a record that fails is reported and the others are stored.
- Optimistic concurrency stays per stream (ADR-014); projections stay synchronous (ADR-003).
- Both SQL backends behave the same (ADR-002).
- A large first import on modest hardware finishes in as little time as the database allows.

## Considered Options

### Sub-decision 1 — Commit in batches, or as today?

#### Option 1A: Keep one commit per write (today)

**Pros:**
- Nothing to build; inside the 10 s per 1,000 records of `CONTRIBUTING.md`.

**Cons:**
- 196 s at 50,000 people, over the 120 s budget #14 proposes for import.
- A stopped or crashed import leaves part of the tree, which nothing removes.

#### Option 1B: Commit in transactions that span the event store and the read model

**Pros:**
- Measured 1.6× to 2.1× faster at 50,000 people on SQLite, more on a small tree.
- A record's events and its projection commit together: a record is never in the log without its
  read model, as it can be today.

**Cons:**
- The stores need a transaction they share, which they do not have (sub-decision 3).

#### Option 1C: Append in batches, project after

Batch the appends with `AppendStreams` and project each batch after its commit, as `executeStreams`
does. **Rejected:** the read-model writes are about half the statements and would still commit one
by one, and a failure between the append and the projection leaves the log ahead of the read model,
the case 1B removes. Projecting the whole import afterwards, as a rebuild does, is ADR-003's
asynchronous option and reads every event back.

### Sub-decision 2 — How big is a batch?

#### Option 2A: Batches of N records

**Pros:**
- The database's write lock is released between batches, so other writes interleave.

**Cons:**
- A stopped or crashed import still leaves part of the tree, in whole batches: the atomicity does
  not change, only the speed.
- 115 s against 94 s at 50,000 people (tuned, N = 1,000).

#### Option 2B: One transaction for the whole store step

**Pros:**
- All or nothing: a stopped, crashed or failed import leaves the tree as it was.
- The fastest measured: 94 s against 196 s.

**Cons:**
- The database's write lock is held for the whole store step (sub-decision 4).
- The transaction holds every record's changes until it commits: SQLite's WAL grows by the size of
  the import before it is checkpointed, and PostgreSQL holds one long transaction.

### Sub-decision 3 — How do the stores share a transaction?

#### Option 3A: Stores bound to a transaction, explicitly

A repository interface opens a transaction and hands the caller an event store and a read model
bound to it; nested store transactions become savepoints of it.

**Pros:**
- Visible at the call site: the import says which writes the transaction covers.
- ADR-003 sketched this shape (`WithTransaction`) and both SQL stores already share one `*sql.DB`.

**Cons:**
- Every SQL store method has to run on either the database or a transaction (a small interface
  both satisfy), and their own `BeginTx` calls go through one helper per backend.

#### Option 3B: A transaction carried in the context

**Rejected:** a store that finds a transaction in `ctx` is implicit; a call that forgets to pass
the context, or passes another, silently writes outside it.

#### Option 3C: The prototype's driver wrapper

**Rejected:** it turns a store's transaction into a savepoint behind the store's back and needs
the batch pinned to one connection. Good for measuring; not for the app.

### Sub-decision 4 — What do other requests see during an import?

#### Option 4A: Nothing changes; other writes wait for the lock

On SQLite the server's pool has one connection (`SetMaxOpenConns(1)`), so a transaction held on it
stalls every request, sign-in and the import's own progress included. **Rejected.**

#### Option 4B: The import writes on a connection of its own, and tree writes are refused meanwhile

**Pros:**
- On SQLite (WAL) the server's connection keeps reading the tree as it was before the import, and
  the progress endpoint keeps answering.
- A write to the tree during the import is refused at once with the `import_running` conflict the
  import endpoints already return, instead of waiting for SQLite's 5 s busy timeout and failing.
- On PostgreSQL it also keeps the event log's positions in commit order: a command committed during
  the import would otherwise get a later position than events the import commits after it, and a
  branch created meanwhile would take a base position that the import's events fall below
  (ADR-005).

**Cons:**
- No one edits the tree while an import stores (about 1.5 minutes at 50,000 people on the ADR's
  machine; under a minute once the child-link query is fixed).
- On SQLite, account writes outside the tree wait for the import's write lock and fail after the
  5 s busy timeout. They run on the server's only pooled connection, so each one stalls every other
  request, the progress endpoint included, for those 5 s. The session and API-token touch runs
  synchronously in authentication once a minute per session or token, so without handling it
  stalls the server repeatedly during an import (Decision §3 says how it is handled).

## Decision

We chose **1B, 2B, 3A and 4B**: the import's store step runs in **one database transaction that
spans the event store and the read model, with a savepoint per record**, on a connection of its
own, while the server refuses other writes to the tree.

### 1. The transaction

- The store step (today's `storeGedcom`; pass 2 once #2190 lands) opens one transaction through a
  new repository interface, implemented by the SQLite and PostgreSQL stores, that gives it an event
  store and a read model bound to that transaction. The memory store runs the step on its own
  stores without a rollback: it is for tests and has nothing to keep.
- Each record is stored inside a savepoint: its appends and its projection are released together,
  or rolled back together when any of them fails.
- The transaction commits when `storeGedcom` returns: after the last record and the import's own
  record (`GedcomImported`), so a stop at any point before the commit leaves nothing. The not-kept
  count (#1861, which writes only to an in-memory scratch store) runs after the commit, outside the
  transaction and the write lock, as `notKeptStructures` already assumes: a stop during the count
  skips the count and keeps the import. Reading the file and pass 1 (ADR-017) come before the
  transaction opens; the job's saves of its report come before it and after its commit or
  rollback.
- On SQLite the import's connection sets `cache_size` to 64 MB and `temp_store` to memory, as
  measured. The rest of the app keeps its settings.
- Optimistic concurrency is unchanged: each append still checks its stream's version inside the
  transaction. An import writes new streams, so on its own it never conflicts.
- On PostgreSQL every savepoint that writes takes a subtransaction ID, and one transaction with
  more than 64 of them overflows PostgreSQL's per-backend subtransaction cache until it ends. A
  50,000-person import holds over 116,000. While it runs, other sessions' visibility checks against
  its uncommitted rows go through `pg_subtrans`, whose cache is small, so their reads can slow
  sharply (the "subtransaction overflow" problem). #2192 measures it: a 50,000-person import on
  PostgreSQL with a concurrent read load. If reads degrade, PostgreSQL takes a savepoint per N
  records instead, and on a failure rolls back to it and replays those N records one savepoint
  each, which keeps the per-record report.
- This does not wait for #2190: it wraps today's store loop as well as pass 2.

### 2. What a failed import leaves behind

| What happens | What the tree keeps | What the owner sees |
|---|---|---|
| A record fails to convert, append or project | Every other record; nothing of the failed one, in the log or the read model | The record in the report's errors, as today |
| Pass 1 fails, or the import is stopped before storing (ADR-017) | Nothing | The import reported as failed, as today |
| The import is stopped while storing (request, job or shutdown), or the commit fails | **Nothing**: the transaction is rolled back | The import reported as failed, with the reason |
| The server crashes or loses power while storing | **Nothing**: the database discards the uncommitted transaction on restart | The import shown as stopped with the earlier server (#2120) |
| The server crashes after the commit, before the job saves its report | **The whole import**: it is committed | The job reads as interrupted (#2120) unless it is reconciled, below |

A crash in the window between the commit and the report's save would leave a committed import
reported as interrupted, and "import it again" would then duplicate every person under new IDs.
#2197 closes it: the import's own record (`GedcomImported`, in the same transaction) carries the
job's ID as its `ImportID`, which is also its stream's ID, and a report left running that no
job runs (checked on restart for the latest import, and whenever any such report is read) is
settled by reading that stream: a job whose record exists is reported as completed, with the
counts, warnings and errors the record carries, and one whose record cannot be read is not
reported at all until it can. Two cases stay reported as interrupted: an import whose record
failed to store (the import commits, with that failure in its errors), and a report left running
by a server from before #2197, whose record carries an unrelated ID.

So **a failed import does not leave partial data**. Records skipped one by one are the only
partial outcome, and they are listed in the report as today. Recovery is to fix the file, or the
cause, and import it again: there is nothing to clean up first. This answers the question the
Contributor-ready CI milestone review raised for ADR-014's "known partial write".

Everything that now promises the opposite changes with the implementation, and #2192's acceptance
covers each:

- ADR-014's `ImportGedcom` row and the `executeStreams` comment, which point here;
- `openapi.yaml`'s import descriptions (both import endpoints, `import_incomplete` and the job
  schema), which say the records a stopped import stored stay in the tree and tell the owner to
  restore or empty it;
- `importStoppedMessage` and `importFailure` in `internal/api/import_jobs.go`, `importStopped`
  (which counts records stored before the stop, now rolled back) and `logImportStopped` in
  `internal/command/gedcom_commands.go`;
- the import page's message for an interrupted import (`web/src/lib/components/import/importFailure.ts`),
  which tells the owner to empty the tree before retrying;
- ADR-017's note that this decision is open.

### 3. Other requests during an import

No guard for this exists today: the import and every other write hold the server's `writeGate`
(`internal/api/empty_tree.go`) shared, so they never exclude each other, and `import_running` is
returned only to a second import. The gate also covers every non-GET `/api/v1` route, sign-in and
API tokens included, so taking it exclusively would refuse sign-in too. #2192 adds an
import-exclusive refusal of its own:

- It covers the tree's write routes only, not `/auth/*` or account management. It is taken
  atomically, before the transaction opens, and waits for tree writes already running to finish,
  so no write that passed the check commits during the import.
- A tree write meanwhile is refused with HTTP 409 `import_running` and a message that names the
  running import, as the import endpoints' is. `openapi.yaml` declares the code on every tree-write
  operation's 409, and frontend handlers that branch on the 409 status alone are checked.
- On SQLite, account writes cannot avoid the import's write lock (one database file). They answer
  at once instead of stalling the server's connection (#2196):
  - housekeeping a later request redoes is skipped: session and API-token touches (made on the
    next request, well inside the idle limit), the prune of expired sessions, links and audit
    entries, and the geocode cache's saves (`GET /geocode` answers, uncached);
  - auth audit entries (`AppendAuthAudit`, failed sign-ins included) and sign-outs are kept in
    memory and written once the transaction ends, whether it commits or rolls back. A held
    sign-out's session no longer authenticates meanwhile, nor afterward should its held write
    fail (until the server stops). At most 10,000 are held per import; past that an audit entry
    reaches the server log only and a sign-out is refused;
  - every other account write (sign-in, setup, changing one's name or password, an API token, a
    user's role or disabling them, an invite or a password reset, and revoking any of them) is
    refused with 409 `import_running` and a message that names the import. An invite or setup
    whose account was created before its sign-in was refused is told to sign in, not to retry.
  PostgreSQL does none of this: its account writes do not wait for the import's transaction.

Reads are served and see the tree as it was before the import until it commits. On SQLite the
transaction runs on a second connection to the database file, opened for the import and closed
after it.

### 4. Target

The implementation, #2192, is held to the #14 import benchmark (`BenchmarkImportBatching` until
#14 lands) at 50,000 people on SQLite: at most 100 s on the ADR's machine, against 196 s today, or
at most half of today's time on another machine in the same run. That meets #14's proposed 120 s
budget with little margin on the ADR's machine only; the child-link query fix is what brings it
well under on slower hardware. On PostgreSQL, #2192 also records the 50,000-person time and the
concurrent read test of §1.

## Consequences

### Positive

- A failed or stopped import leaves the tree as it was, so the owner never has to clean up half
  an import, and re-import (#629, #1582) starts from a known state.
- About twice as fast at 50,000 people on SQLite (196 s to 94 s in the prototype), more on smaller
  trees.
- A record is stored whole: its events and its read model together, never one without the other.

### Negative

- The tree cannot be edited while an import stores.
  - Mitigation: a first import is the first thing a user does; the refusal is immediate and says
    why, and the import page already shows the running import.
- On SQLite no account can be changed while an import stores: a new sign-in, disabling a
  compromised user and revoking its tokens are refused until the commit (about 1.5 minutes at 50,000
  people).
  - Mitigation (#2196, §3): the refusal is immediate and names the import; sign-out works; auth
    audit entries are kept and written after the import; the sign-in rate limiter is in memory
    and keeps working. As #2192 first shipped it, each such write waited out the 5 s busy timeout
    on the server's one connection, stalling every other request, then failed with a 500.
  - Held audit entries and sign-outs are lost if the server stops before the import ends; a
    session signed out then stays valid for a copy of its cookie.
- Stores need a transaction-bound form, which touches every SQL store method's database handle.
  - Mitigation: one small interface both `*sql.DB` and `*sql.Tx` satisfy, and one helper per
    backend for a store's own transactions; the shared store test suites run against the bound
    form as well.
- A long import holds SQLite's write lock for its whole store step, and its WAL grows by the size
  of the import until the next checkpoint.
  - Mitigation: reads keep working on WAL, and SQLite checkpoints after the commit.
- PostgreSQL is not measured, and a savepoint per record overflows its subtransaction cache (§1).
  - Mitigation: the benchmark has the rows; the implementation issue measures them with a
    concurrent read load, and falls back to a savepoint per N records if reads degrade.

### Neutral

- The in-memory store does not roll back an import. It backs tests and demo mode, whose data is
  discarded on restart; there a stopped import keeps what it stored, with its sources' citation
  counts unsaved, although the import's messages say nothing is kept.
- ADR-003's description of a shared append-and-project transaction becomes true for the import,
  and only for it; other commands keep projecting after their commit (ADR-014).

## Implementation (#2192)

- `repository.TreeTransactor` opens the transaction and hands the import an event store and a read
  model bound to it (`TreeTx`); `sqlite.TreeTransactor`, `postgres.TreeTransactor` and
  `memory.TreeTransactor` implement it. Every SQL read-model and event-store method runs on a
  `repository.DBTX` (the database or the transaction), and their own transactions begin through
  `repository.BeginStoreTx`, which is a savepoint inside a tree transaction. The shared store suites
  run on the bound stores of both backends (`internal/testutil/treetxtest`).
- `Handler.inTreeTransaction` is the one place an import's transaction begins; it wraps today's
  `storeGedcom`, and #2190's pass 2 belongs inside it. Each record is stored in `TreeTx.Savepoint`.
- On SQLite the transaction runs on a connection of its own with `cache_size` 64 MB,
  `temp_store=memory` and `_txlock=immediate`, so it takes the write lock as it begins rather than
  failing on its first write when another connection wrote since its first read.
- The API takes the write gate's tree lock exclusively around the transaction: a change to the tree
  meanwhile is refused with 409 `import_running`; sign-in and account routes are not.
- On SQLite (#2196), `sqlite.TreeTransactor` guards the account store and the geocode cache
  (`GuardAccounts`, `GuardGeocodeCache`, wired by `storage.OpenSQLite`): each transaction marks
  itself storing and waits for the guarded writes already running, and meanwhile a guarded write
  is refused with `repository.ErrImportStoring`, skipped or held as §3 says. The held writes run
  after the transaction's connection closes, before the next guarded write can start. The API
  answers `ErrImportStoring` with 409 `import_running` naming the import
  (`refuseAccountChangeDuringImport`). This replaced #2192's touch pause in `auth`.
- **Not in #2192**, left to follow-ups: reconciling a job
  whose import committed before its report was saved (`GedcomImported` carrying the job's ID);
  declaring `import_running` on every tree-write operation's 409 in `openapi.yaml`, and on SQLite
  on every account-writing operation's 409 too.
- **Found while implementing:** on PostgreSQL, a source cited by every person (the benchmark's
  file) was saved once per citation, and in one transaction each update leaves a row version the
  transaction cannot prune, so each save walked all the earlier ones: quadratic, and the
  50,000-person import ran for over 15 minutes. The import's projector now tallies citation counts
  and saves each source once, before the import record
  (`Projector.WithDeferredCitationCounts`).
- The prototype (`protoBatchDB` and its tests) is removed; `BenchmarkImportBatching` times the real
  import, with and without the transaction.

`BenchmarkImportBatching` at 50,000 people, Apple M2, Go 1.27.4, one run per row, 2026-12-22;
"before" is the benchmark at 21dea9b6 (the base of #2192), run in the same session, and PostgreSQL
16 runs in Docker Desktop on the same laptop:

| Store | Before (one commit per write) | #2192 (one transaction) |
|---|---|---|
| SQLite | 198 s | **96 s** |
| PostgreSQL | 571 s | 602 s |

SQLite meets §4's target. PostgreSQL is not faster here: through Docker Desktop's network every
statement is a round trip of its own, its commits are cheap, and the transaction adds a savepoint
and its release to each record, about 5% more statements. A native PostgreSQL server is not
measured.

## References

- [#1651](https://github.com/cacack/my-family/issues/1651): the spike
- [ADR-003](./003-synchronous-projections.md), [ADR-014](./014-multi-stream-append.md),
  [ADR-017](./017-gedcom-import-shape.md): projections, the per-command transaction, the import's
  two passes
- [ADR-005](./005-research-branch-data-model.md): branch base positions
- `internal/command/gedcom_import_batch_bench_test.go`: the benchmark (the prototype's tests were
  removed with it by #2192)
- [SQLite: savepoints](https://www.sqlite.org/lang_savepoint.html),
  [PostgreSQL: SAVEPOINT](https://www.postgresql.org/docs/current/sql-savepoint.html)
