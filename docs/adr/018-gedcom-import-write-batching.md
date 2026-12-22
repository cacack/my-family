# ADR-018: GEDCOM Import Writes — One Transaction, a Savepoint per Record

**Status:** Proposed. Written by an autonomous overnight run for #1651; it awaits the owner's
acceptance.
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
cb42ba25, 2026-12-22, one run per row. No record failed in any run, and every run stored 50,000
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
- On SQLite, account writes outside the tree (sign-in, the best-effort session touch) wait for the
  write lock and fail after the busy timeout while an import stores.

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
- The transaction commits when the import is done: after the last record, the import's own record
  (`GedcomImported`) and the not-kept count (which writes only to an in-memory scratch store), so a
  stop at any point before the commit leaves nothing. Reading the file and pass 1 (ADR-017) come
  before the transaction opens; the job's saves of its report come before it and after its commit
  or rollback.
- On SQLite the import's connection sets `cache_size` to 64 MB and `temp_store` to memory, as
  measured. The rest of the app keeps its settings.
- Optimistic concurrency is unchanged: each append still checks its stream's version inside the
  transaction. An import writes new streams, so on its own it never conflicts.
- This does not wait for #2190: it wraps today's store loop as well as pass 2.

### 2. What a failed import leaves behind

| What happens | What the tree keeps | What the owner sees |
|---|---|---|
| A record fails to convert, append or project | Every other record; nothing of the failed one, in the log or the read model | The record in the report's errors, as today |
| Pass 1 fails, or the import is stopped before storing (ADR-017) | Nothing | The import reported as failed, as today |
| The import is stopped while storing (request, job or shutdown), or the commit fails | **Nothing**: the transaction is rolled back | The import reported as failed, with the reason |
| The server crashes or loses power while storing | **Nothing**: the database discards the uncommitted transaction on restart | The import shown as stopped with the earlier server (#2120) |

So **a failed import does not leave partial data**. Records skipped one by one are the only
partial outcome, and they are listed in the report as today. Recovery is to fix the file, or the
cause, and import it again: there is nothing to clean up first. This answers the question the
Contributor-ready CI milestone review raised for ADR-014's "known partial write"; once the
implementation lands, ADR-014's `ImportGedcom` row and the `executeStreams` comment change to point
here.

### 3. Other requests during an import

The import job holds the tree's write guard from the start of the store step to its commit or
rollback. A command that writes the tree is refused meanwhile with HTTP 409 `import_running`, the
code the import endpoints already use for a second import. Reads are served and see the tree as it
was before the import until it commits. On SQLite the transaction runs on a second connection to
the database file, opened for the import and closed after it.

### 4. Target

The implementation, #2192, is held to the #14 import benchmark (`BenchmarkImportBatching` until
#14 lands) at 50,000 people on SQLite: at most 100 s on the ADR's machine, against 196 s today, or
at most half of today's time on another machine in the same run. That is still over #14's proposed
120 s budget on a richer tree than #14 measured; the child-link query fix is what brings it under.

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
- Stores need a transaction-bound form, which touches every SQL store method's database handle.
  - Mitigation: one small interface both `*sql.DB` and `*sql.Tx` satisfy, and one helper per
    backend for a store's own transactions; the shared store test suites run against the bound
    form as well.
- A long import holds SQLite's write lock for its whole store step, and its WAL grows by the size
  of the import until the next checkpoint.
  - Mitigation: reads keep working on WAL, and SQLite checkpoints after the commit.
- PostgreSQL is not measured.
  - Mitigation: the benchmark has the rows; the implementation issue measures them.

### Neutral

- The in-memory store does not roll back an import; it backs tests only.
- ADR-003's description of a shared append-and-project transaction becomes true for the import,
  and only for it; other commands keep projecting after their commit (ADR-014).

## References

- [#1651](https://github.com/cacack/my-family/issues/1651): the spike
- [ADR-003](./003-synchronous-projections.md), [ADR-014](./014-multi-stream-append.md),
  [ADR-017](./017-gedcom-import-shape.md): projections, the per-command transaction, the import's
  two passes
- [ADR-005](./005-research-branch-data-model.md): branch base positions
- `internal/command/gedcom_import_batch_bench_test.go` and `gedcom_import_batch_proto_test.go`:
  the benchmark and the prototype's tests
- [SQLite: savepoints](https://www.sqlite.org/lang_savepoint.html),
  [PostgreSQL: SAVEPOINT](https://www.postgresql.org/docs/current/sql-savepoint.html)
