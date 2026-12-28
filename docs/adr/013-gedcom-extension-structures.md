# ADR-013: GEDCOM Extension Structures Kept as Written, on the Row They Sit Under

**Status:** Accepted
**Date:** 2026-12-01
**Decision Makers:** Project maintainer
**Related Features:** [#1858](https://github.com/cacack/my-family/issues/1858) (this decision),
[#499](https://github.com/cacack/my-family/issues/499) (the export option that strips vendor tags),
[#1571](https://github.com/cacack/my-family/issues/1571) (what an Ancestry import keeps)

## Context

A GEDCOM file can hold extension structures: lines whose tag begins with an underscore, with their
subordinate lines, that a program writes for its own purposes (Ancestry's `_WLNK` web link, `_WWW`
in a citation's `DATA`, `_FREL`/`_MREL` under a `CHIL`). The app gives a few of them a meaning of
its own: `_FSFTID` (an external ID), `_UID` (#1856), `_APID` on a citation (#1175) and `_RESN`
(ADR-008 §2). Every other one was dropped on import, mostly without a warning, so a tree moved in
could not be moved out again whole.

What the pieces allow:

- **gedcom-go** (the pinned v3) decodes a record's whole raw lines into the entity's `Tags`, a
  citation's lines into `SourceCitation.Tags` and its `DATA`'s into `SourceCitationData.Tags`,
  and a `CHIL`'s `_FREL` and `_MREL` into `Family.ChildLinks`. An entity built for export writes
  the level-1 extension blocks of those same fields after its typed lines. Since v3.24.0 an event
  or attribute (`BIRT`, `OCCU`, ...) has one too (`Event.Tags`, `Attribute.Tags`), and a `CHIL`'s
  other extensions are in `Family.ChildExtensions` (cacack/gedcom-go#1009).
- **The read model** already keeps import-only facts on the row of the record they belong to, as
  JSON columns (REFNs and UIDs, #1856), so a branch copy, an edit and a rebuild keep them and a
  delete removes them.

## Decision Drivers

- A tree must come out as it went in: what the app does not understand it must still keep.
- No vendor tag gains a meaning in the app by being kept.
- One way to store import-only facts; no new table or event type for this alone.
- Privacy redaction (ADR-008 §3) must cover what is kept.

## Considered Options

### Option 1: A JSON column on the owning row, filled by the created event

**Description:** Each extension block is stored as written (`domain.GedcomExtension`: the lines,
levels relative to the line they sit under, and `Under`, the standard substructure of the owner
they sit in, such as `DATA`). The created event of the owner carries them (`PersonCreated`,
`FamilyCreated`, `CitationCreated`, `ChildLinkedToFamily`, `LifeEventCreated`,
`AttributeCreated`), and the projection stores them in a `gedcom_extensions` JSON column of
`persons`, `families`, `citations`, `family_children`, `life_events` and `attributes`.

**Pros:**
- Follows #1856: the column rides with the row through branches, edits, deletes and rebuilds.
- Redaction is the row's: a protected family or child link hides them as it hides its facts.

**Cons:**
- Every new owner type is a column on its table.

### Option 2: One side table of extension blocks keyed by owner ID

**Description:** A `gedcom_extensions` table keyed by owner ID, filled by its own event.

**Pros:**
- One place for every owner type.

**Cons:**
- Needs its own branch tombstones, delete cascades and privacy filter for each owner type, which
  the row-bound columns get for free; a new event type and projection for an import-only fact.

### Option 3: Keep the file's raw record and write it back verbatim

**Description:** Store each record's raw lines and write them back in place of the typed export.

**Cons:**
- An edit in the app would no longer reach the export, the opposite of the app being the tree's
  home.

## Decision

We chose **Option 1**.

Where extensions may sit, and so are kept:

| Owner | Position | Read from | Written back through |
| --- | --- | --- | --- |
| Person, family record | directly under the record | `Individual.Tags`, `Family.Tags` | the entity's `Tags` |
| Source citation (on a person or family record, an event, an attribute or a name) | directly under the `SOUR` | `SourceCitation.Tags` | `SourceCitation.Tags` |
| Source citation | in its `DATA` (`Under: "DATA"`) | `SourceCitationData.Tags` | `SourceCitationData.Tags`; a `DATA` is written for it |
| A family's `CHIL` | `_FREL` and `_MREL` | `Family.ChildLinks` | `Family.ChildLinks` |
| A family's `CHIL` | any other extension | `Family.ChildExtensions` | `Family.ChildExtensions` |
| Life event, attribute | directly under the event or attribute | `Event.Tags`, `Attribute.Tags` | the same fields |
| Person, family record | in the `BIRT`, `DEAT` or `MARR` the record holds (`Under: "BIRT"`, ...) | `Event.Tags` | `Event.Tags` of the record's event |

An event's extensions go where its citations go: to the life event it is imported as, or, for a
`BIRT`, `DEAT` or `MARR` the record holds or folds a bare one into, to the record under the event's
tag. An export that writes a life event into the record's event (its age, cause or address, or a
bare birth or death) writes that event's extensions there too.

An extension the app keeps in a field of its own is not kept again as written: `_UID` and
`_FSFTID` on a record, `_APID` and `_RESN` on a citation. A media record keeps its Ancestry `_OID`
as an external ID, written back as `_OID`, and `_SIZE`, `_WDTH` and `_HGHT` under its `FORM` as the
file's declared size and dimensions, which export does not write yet. Values are kept as written, pointers
included. Extensions are set only by an import; no edit in the app changes them. A `NOTE` inside a
kept extension is kept with it and draws no "not imported" warning.

Not kept yet: any other extension on a source, repository, note or media record, or one under a name or an
association; they need the same column on their tables. Only the first `CHIL` of a child keeps
its extensions, as the read model keeps one link per child.

The export option of #499 drops extension tags through the encoder's `DropUnknownTags`, which
filters every encoded line whose tag begins with an underscore, so it removes these too.

### Declaring extension tags in `HEAD.SCHMA` (#1852)

A GEDCOM 7.0 file says what each extension tag means with a `2 TAG <tag> <URI>` line under
`HEAD.SCHMA`. The import keeps those URIs: `GedcomImported` carries them (`schema_tags`) and its
projection stores them in the main-only `gedcom_schema_tags` table, a later import's URI for a tag
replacing an earlier one. A 7.0 export writes a `SCHMA` straight after `GEDC` with one `TAG` line
for each extension tag its records are written with, kept or written by the app of its own accord
(`_APID`, `_RESN`, `_FREL`, `_LINK_ORDER`, ...), and for no other tag. A tag takes the URI an import gave it; one
no import declared takes the documented default,
`https://github.com/cacack/my-family/blob/main/docs/adr/013-gedcom-extension-structures.md#<tag>`:
this record, which says how the app keeps and writes such tags. An export with no extension tag
writes no `SCHMA`, and a 5.5 or 5.5.1 export never does: neither version has one.

The records are encoded once to learn which extension tags they hold, then again under the header
that declares them, since gedcom-go writes no `SCHMA` for a document built from typed fields; a
7.0 export with no extension tag is encoded once.

## Consequences

### Positive

- An Ancestry or other vendor tree round-trips its unmodeled extensions in place, as 7.0 and as
  5.5.1.
- No new event type or table; a rebuild replays them from the created events.

### Negative

- A pointer inside a kept extension (`2 _ASSO @I1@`) is written as it was imported, not remapped
  to the export's xrefs or a renamed note's.
- Mitigation: tracked as a follow-up.

### Neutral

- No rebuild is required: no event logged before this change carries extensions, so only a
  re-import fills them.

## References

- [ADR-008](./008-privacy-model.md) — `_RESN` and redaction
- `internal/gedcom/extensions.go` — the import and export rules
