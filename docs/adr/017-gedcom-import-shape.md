# ADR-017: GEDCOM Import Shape — Two Passes Over the Spooled File

**Status:** Proposed. Written by an autonomous overnight run for #2117; it awaits the owner's
acceptance.
**Date:** 2026-12-21
**Decision Makers:** Project maintainer
**Related Features:** [#2117](https://github.com/cacack/my-family/issues/2117) (this spike),
[#2190](https://github.com/cacack/my-family/issues/2190) (the restructure),
[#1651](https://github.com/cacack/my-family/issues/1651) (batching import writes),
[#1942](https://github.com/cacack/my-family/issues/1942) (bounding the not-kept pass),
[#2116](https://github.com/cacack/my-family/issues/2116) (import size cap),
[#2120](https://github.com/cacack/my-family/issues/2120) (import as a job),
[#2123](https://github.com/cacack/my-family/issues/2123) (import progress),
milestone Import Robustness

## Context

A GEDCOM import (`command.Handler.ImportGedcom`) works on the whole file at once:

1. `gedcom.Importer.ImportWithOptions` decodes the whole document with
   `decoder.DecodeWithDiagnostics`, runs `validator.ValidateAll` on it, and converts it into slices of
   every person, family, source, citation, event and so on (`parsedGedcom`). The converters look up
   other records in the document (`doc.GetIndividual`, `doc.GetFamily`, `doc.GetMediaObject`), and a
   few steps walk every record (`renameCollidingNotes`, `mediaLinks`, `placeFacts`, the
   `warnDropped*` checks).
2. `storeGedcom` stores the slices by type (repositories, sources, persons, families, citations,
   events, attributes, place facts, notes, submitters, associations, LDS ordinances, media), one
   record at a time. A record that fails is reported and the next is tried. A stopped import keeps
   what it stored and is not recorded (#2119, #2120).
3. For a file of at most `NotKeptMaxRecords` (10,000) records, `notKeptStructures` stores the
   slices a second time into an in-memory scratch store, exports it, and counts the lines the export
   lacks (#1861, #1942).

gedcom-go measures `Decode` at about 18× the file in peak heap for typical records (cacack/gedcom-go#1143),
and the converted slices and the not-kept copy come on top. The import cap (#2116, default 50 MB,
at most 2048 MB) limits the file, not the memory per megabyte. gedcom-go can also read a file one
record at a time (`parser.Records`, `decoder.DecodeRecord`, `validator.StreamingValidator`), and
since #2120 and #2169 an upload is spooled to a temporary file before it is imported, so reading
the file twice costs a second read of a local file, not a second upload.

This spike asks whether the import should read the file in two passes, and what that changes in
validation, failure and the not-kept report.

## Measurements

`BenchmarkImportShape` (`internal/command/gedcom_import_shape_bench_test.go`) imports each file
into a new SQLite database on disk, one run per shape, and reports wall time and peak heap:

```bash
go test ./internal/command -run '^$' -bench ImportShape -benchtime 1x
```

Peak heap is sampled every 5 ms from `/memory/classes/heap/objects:bytes`, as
`BenchmarkImportGedcomNotKept` samples it (#1942), less the heap in use as the import starts after
a GC, so the file's bytes and the open database are not counted. The figure includes garbage not yet
collected, which under the default `GOGC=100` is up to about as much again as the live heap: it is
what the process needs, not the live data alone. Run on an Apple M2 laptop, Go 1.27.4, at commit
043b9c14, 2026-12-21. royal92 was run three times (the table gives the range), the synthetic file
once. PostgreSQL was not measured: the shapes differ in the importer's heap, not in the database
writes, which are the same for both.

The files are `testdata/gedcom-5.5/royal92.ged` (0.45 MB, ANSEL; 3,010 people, 1,422 families,
4,435 records) and `syntheticGedcom(50000)` from the not-kept benchmark (10.0 MB; 50,000 people,
each with a name, sex, a birth with a date, a place and a source citation, and a note of its own;
16,666 families; 116,667 records).

| Shape | royal92 wall | royal92 peak heap | 50,000 people wall | 50,000 people peak heap |
|---|---|---|---|---|
| Whole document (today, as shipped) | 7.6–7.7 s | 40–42 MB | 196 s | 573 MB |
| Whole document, without the not-kept pass | 7.2–7.3 s | 33–34 MB | 196 s | 534 MB |
| — of which decode and convert alone (no writes) | 0.09 s | 25–30 MB | 0.97 s | 513 MB |
| **Two passes (prototype)** | **7.7–7.8 s** | **3.0–3.2 MB** | **205 s** | **46 MB** |
| — of which pass 1 alone | 0.05–0.06 s | 2.5–2.7 MB | 0.20 s | 36 MB |

For 50,000 people the not-kept pass does not run (116,667 records is over the limit), so the first
two rows differ only by noise.

What the numbers say:

- Today's peak heap is the decoded document and the converted slices (the decode-and-convert row),
  plus the not-kept copy when it runs. It grows with the file: about 57× the file at
  50,000 people.
- The two-pass prototype's peak is its index and one record: about 12× smaller at 50,000
  people. Most of it is pass 1's index (36 MB at 116,667 records, garbage included), which grows
  with the number of records, not with their content. It is a lower bound for the decided pass 1,
  which also keeps what its validator and child links need (below).
- Wall time is the database's: SQLite commits each record on its own (#1651), and decoding and
  converting all 50,000 people takes under a second. The prototype is within 5% of today (205 s
  against 196 s), and its extra time is overstated: it writes each record back out
  as text and runs the whole-document importer on that text, a cost a real implementation does not
  have. Pass 1 takes 0.2 s at 50,000 people.

### The prototype

`protoImportTwoPass`, in the benchmark's file, is test code and not the importer. Pass 1 reads the file
with `parser.Records` and keeps, per xref, its record type and the ID it will be imported with,
plus the file's tag path counts. Pass 2 reads the file again and, for each record, writes a small
GEDCOM file of the header, the record and a stub record for each xref it points to, runs today's
`ImportWithOptions` on it, swaps the IDs it made for pass 1's, and stores the result with today's
`import*` methods before reading the next record. `TestImportTwoPass_StoresWhatTheImporterStores`
checks, for royal92 and a synthetic file, that no record fails, that it stores the same number of
events of each type as the importer, and that an export of both stores has the same lines (their
order of `CHIL` and `FAMS` lines differs, following the random IDs). It links every child as
biological: a child's `PEDI`, phrase and notes for a family are in the child's `INDI` record, which
the family's mini import has only as a stub, and neither file has any. It also leaves out place facts, media, the not-kept count and the import record, which do not
change the shape's memory, and it stores in file order, which these two files allow (people come
before families).

The prototype's pass 1 reads raw records only: it neither decodes nor validates them, as the
decided pass 1 does. gedcom-go's performance guide puts `DecodeRecord` at about twice the CPU of
`parser.Records` alone, and `StreamingValidator` at 53–64 MB of heap for 1.5 million records,
which is about 5 MB at this file's 116,667, for its per-record checks only. The cross-record
checks pass 1 needs (cacack/gedcom-go#1149: date logic across records, duplicate detection) keep
state per person, which the guide does not measure. Reading the file once per record type in pass 2, as
decided, rather than once, adds about 0.2 s a read, so (record types + 1) parse times in all;
that is small next to today's writes, but worth revisiting once #1651 batches them. The
implementation's target in #2190 leaves room for these, and #2190 measures its peak heap with
them in.

## Decision Drivers

- A large first import on modest hardware (a NAS) should need memory in proportion to its record
  count and its largest record, not to the whole decoded file: my-family is self-hosted ([ETHOS](../ETHOS.md)), on whatever
  hardware its owner has.
- What a failed import leaves behind must be stated and predictable; #1651, #629 and #1582 depend on
  it.
- The import report must not get less honest: today's warnings, errors and not-kept list stay.
- Parsing stays in gedcom-go: my-family does not reimplement a decoder or validator check.

## Considered Options

### Option 1: Whole document (today)

**Description:** Decode the whole file, convert it to slices, store them by type.

**Pros:**
- Exists and is tested; every cross-record lookup is a map lookup in the document.
- `ValidateAll` runs every check gedcom-go has, cross-record ones included.

**Cons:**
- Peak heap of 573 MB for a 10 MB file, 57× its size; at the 50 MB default cap that is gigabytes,
  and the 2048 MB maximum cap is far beyond a NAS's memory.
- The not-kept pass doubles the stored data in memory, which is why #1942 had to cap it.

### Option 2: One pass, streaming

**Description:** Read, convert and store each record as it is read.

**Pros:**
- Lowest memory: one record plus an xref map.
- No second read of the file.

**Cons:**
- GEDCOM does not order records, so a family can come before its people. Its pointers need IDs
  before those records are seen; without holding records back, that is not possible.
- A syntax error, a dangling pointer or an empty file is found mid-write, after the records before
  it are stored.
- No record counts before storing, so progress can only report bytes.

### Option 3: Two passes over the spooled file

**Description:** Pass 1 reads the whole file one record at a time, checks it, and keeps an index;
nothing is written. Pass 2 reads it again, one record at a time, and converts and stores each record
before reading the next.

**Pros:**
- Peak heap of the index plus one record (the prototype: 46 MB at 50,000 people against
  573 MB).
- Every file-level problem is known before the first write.
- Pass 1 assigns every xref its ID, so pass 2 resolves pointers in any order.
- Pass 1's counts give pass 2's progress its totals, and could back a preview before importing.

**Cons:**
- The streaming parts of gedcom-go are stricter and check less than the batch ones today: see
  Dependencies.
- The cross-record steps of today's importer have to be rewritten around the index.
- The file is read twice or more (pass 2 reads it once per record type, below). The upload is
  already spooled, and a read costs about 0.2 s at 50,000 people.

A variant of Option 3 was considered and rejected: pass 2 seeking to each record through a byte
offset index (`parser.LazyParser`, about 170 bytes a record) instead of reading the file once per
record type. Its offsets are positions in the file only for UTF-8 files, so an ANSEL or ANSI file
would first have to be rewritten, and a few sequential reads of a local file cost less than that.

## Decision

We chose **Option 3, two passes over the spooled file**, because it cuts the measured peak heap by
12× at 50,000 people (the prototype's pass 1; a lower bound for the decided one) at about 5% in
wall time, which the prototype overstates, and it moves every file-level
check before the first write. The restructure is [#2190](https://github.com/cacack/my-family/issues/2190). It waits on two gedcom-go issues (see
Dependencies).

### 1. What pass 1 checks before anything is written

Pass 1 reads every record (`parser.Records`), decodes it (`decoder.DecodeRecord`) and validates it
(`validator.StreamingValidator`, `Finalize` at the end). Before the first write the import knows:

- that the file was read to its end within the cap (#2116);
- every syntax problem, as today's diagnostics give it (a malformed line, a level jump, an unknown
  record type), with its line;
- the header: the version, the encoding, the SCHMA tag mappings, the place form;
- the file structure: HEAD first, TRLR last, nothing after it;
- duplicate xrefs, and every pointer to a record the file lacks (`Finalize`'s `ORPHANED_*`);
- the record-level and cross-record validator findings `ValidateAll` reports today;
- whether there is anything to import: at least one person or family (`ValidateImportData`);
- the counts the rest needs: records by type, tag path counts (for the not-kept list), the number
  of records against `NotKeptMaxRecords`.

Pass 1 keeps an index for pass 2, and nothing else in proportion to the content: per xref its
record type and the UUID it will be imported with; the NOTE xrefs that collide with the tree's and
their new xrefs (`renameCollidingNotes`, #1228); each family's `CHIL` list as pairs of xrefs, for
`keptChildLinks`; each child's `FAMC` pedigree (`PEDI`, phrase and notes) per family, which a
family's child links read from the child's record (`childFamilyLink`), so that an adopted child is
not stored as biological; what the cross-record validator checks keep per person (#1149); and the
header values above. The `FAMC` pedigree phrase and notes include inline note text, so that part
of the index grows with the text of those notes, not only with the record count. Pass 1's memory
therefore grows with the record count and that text: #2190 measures it with
the validator in, and puts duplicate detection after the import (as the read model's validation
already runs it) if keeping it in pass 1 would cost more than the index.

A file problem that today is a warning stays a warning, reported as today. Pass 1 stops the import,
with nothing written, when the file cannot be read to its end or is over the cap, when nothing in
it can be decoded, when it holds no person or family, or when the import is cancelled. One case
changes: when the decoder gives up partway (a line over its length limit, say), today's import
stores the records before that point and reports an error. Under this decision nothing is stored,
for the reason #2116 gave for a read failure: importing part of a file leaves a tree the owner did
not ask for.

### 2. How pass 2 stores

Pass 2 reads the spooled file once per record type, in today's order: REPO, SOUR, INDI, FAM,
NOTE and SNOTE, SUBM, then OBJE. Each record is decoded, converted and stored before the next is
read, with the data that sits inside it (a person's events, attributes, names' citations and
citations of its facts are stored with the person). Pointers resolve through pass 1's index.

So that nothing stored points at a record not yet stored, as today's order guarantees:

- associations, which can point at a later person of the same type, are held as small values while
  the INDI group is read and stored when it ends;
- LDS ordinances are held as small values until the FAM group has been stored, because an
  individual's `SLGC` can name a family (`ParentFamilyID`), as today's importer waits for persons
  and families to exist;
- the links to OBJE records that pass 2 meets in people, families and sources are held per OBJE
  xref (`mediaLinks`), and the OBJE records are read last and stored once per owner, as today.

What pass 2 holds is in proportion to links (an association, a media link, a child pair), not to
the file's text.

### 3. What a failed import leaves behind

- **Pass 1 fails or is stopped:** nothing is written.
- **A record fails to convert or store in pass 2:** it is reported and the import goes on, and the
  records that point at it are handled as today (its media items are not created, with a warning).
- **Pass 2 is stopped** (the request or job is cancelled, the server shuts down) **or the server
  crashes:** nothing is kept. [ADR-018](./018-gedcom-import-write-batching.md) (#1651, #2192)
  runs the store step in one transaction, so a stopped or crashed import is rolled back and the
  tree is as it was. The group order means each stored record points only at stored records,
  apart from records that failed.

Whether pass 2 committed in batches, or as one transaction so that a failed import leaves nothing,
was #1651's decision, which ADR-018 made: one transaction, a savepoint per record. The two-pass
shape suits it: a record is the savepoint's boundary, and since pass 1 writes nothing, the
transaction covers pass 2 only.

### 4. How the not-kept report is produced

Pass 1 counts the file's tag paths as it reads, so the count no longer needs the decoded document.
When pass 1 finds the file is within `NotKeptMaxRecords`, pass 2 stores each record into an
in-memory scratch store as well as the tree. After pass 2, the scratch store is exported and the
export's tag path counts are compared with pass 1's, as `NotKeptStructures` does now. Above the
limit the count is skipped with today's warning (#1942). The scratch store's memory stays bounded
by the 10,000-record limit, as today's not-kept pass is.

A per-record not-kept count, which would lift the limit, was rejected for now: the exporter writes
a store, not a record, and a per-record export is a design of its own.

### 5. Progress

The reading step becomes pass 1, reported in bytes as now. The storing step reports records done
out of pass 1's totals, per record type (repositories, sources, persons, families, notes,
submitters, media). Events, citations, attributes, associations and LDS ordinances are stored with
their record, so they stop being steps of their own: the `RecordType` values the API lists for
#2123 change with the restructure.

### Dependencies

The restructure waits on two gedcom-go gaps, filed as:

- [cacack/gedcom-go#1148](https://github.com/cacack/gedcom-go/issues/1148): `parser.Records` stops
  at the first malformed line and `DecodeRecord` reports no diagnostics, where
  `DecodeWithDiagnostics` reports the line and reads on. Without it, a file with one bad line could
  not be imported at all, where today it imports with a warning.
- [cacack/gedcom-go#1149](https://github.com/cacack/gedcom-go/issues/1149): `StreamingValidator`
  leaves out the checks that need more than one record (date logic across records, unreciprocated
  family links, missing names, empty families, duplicate detection, the header checks). Without it,
  the import report would list fewer problems than today's.

The worst case is not changed by this decision: one record can be the whole file, and gedcom-go's
streaming reads hold one whole record at 11× to 45× its size (its untrusted-input guide). The cap (#2116) and
cacack/gedcom-go#1144 decide that case.

## Consequences

### Positive

- A large import needs memory for its index and one record, which grows with the record count and the
  `FAMC` note text but not with the decoded file: at least 46 MB (the prototype) instead of 573 MB at 50,000 people. A
  larger import cap waits on #2190's measurement with the validator in.
- A file that cannot be imported is refused before anything is written, with every problem in it
  known.
- Progress can say how many records are left, and a preview of a file before it is imported needs
  only pass 1.

### Negative

- The restructure is large: every cross-record step of the importer is rewritten around the index.
  - Mitigation: the prototype's parity test (event counts and an export of the store, on files
    without `PEDI`) and the importer's existing tests are the check; the implementation issue keeps
    today's import report and stored data as its criterion, with a file that has `PEDI`.
- A file the decoder gives up on partway is no longer imported in part.
  - Mitigation: the error names the line, and the owner can fix the file and import it again.
- It waits on two upstream issues.
  - Mitigation: the work is ranked in Import Robustness behind them; nothing breaks while it waits.

### Neutral

- Wall time is within 5% in the prototype (which overstates it): it is the database writes',
  which #1651 addresses.
- The import's API changes only in the names of its progress steps.

## References

- [#2117](https://github.com/cacack/my-family/issues/2117): the spike, with the trade-off table
- [gedcom-go untrusted-input guide, Unbounded Dimensions](https://github.com/cacack/gedcom-go/blob/main/docs/guides/untrusted-input.md#unbounded-dimensions)
- [gedcom-go decode memory record (#1139)](https://github.com/cacack/gedcom-go/blob/main/docs/archive/decode-memory-1139.md)
- cacack/gedcom-go#1144, cacack/gedcom-go#1145: upstream work on the worst case and struct size
- [ADR-001](./001-event-sourcing-cqrs.md), [ADR-003](./003-synchronous-projections.md): what a
  batched pass 2 must respect (#1651)
- #629, #1582: re-import, which depends on what a failed import leaves behind
