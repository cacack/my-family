# What an Ancestry Import Keeps

Ancestry's GEDCOM export adds tags of its own and writes some standard ones where GEDCOM does not
allow them. This page says what an import does with each. Ancestry supplies no media files and no
place coordinates, so there is nothing to keep of those.

The tables cover [`ancestry-dialect.ged`](../testdata/gedcom-5.5/ancestry-dialect.ged), an invented
file modeled on an [anonymized 2025 export](https://github.com/cacack/gedcom-go/blob/v3.29.0/testdata/edge-cases/ancestry-5.5.1-utf8.ged).
It has every vendor tag of that export and every kind of warning its import gives. We know
of no documentation of the tags, so what each one means is inferred from that export.

- **Kept**: stored, and written back by an export.
- **Import only**: stored, but an export leaves it out or writes it another way.
- **Dropped**: not stored. The last column links the open issue about it, or says that nothing the
  user recorded is lost.

"Where" is the tag path in the fixture, from the record down; `*` stands for any tags between. The
import's own report lists what it did not keep by the same paths, apart from the header, which it
does not count.

`TestAncestryFidelity` in [`ancestry_fidelity_test.go`](../internal/gedcom/ancestry_fidelity_test.go)
reads these tables. It fails when the fixture holds a vendor tag, a loss or a warning that they do
not list, when an export starts or stops writing back a line they are about, and when a kept value
comes back changed. It compares values by path, not by record. It does not check the last column of
the warnings table, nor notice that a dropped value is now stored if an export still leaves it out.
**When a change alters what is kept, change the row here.** To cover something new, add it to the
fixture first.

## Vendor tags

| Tag | Where | Result | What it is and why | Issue |
|---|---|---|---|---|
| `_APID`, on a citation | `*.SOUR._APID` | Kept | The record in Ancestry's collections that the citation is of. Kept on the citation, whether it stands under a name, an event or an attribute, or on the person or family itself. | [#1581](https://github.com/cacack/my-family/issues/1581) |
| `_APID`, the second and later on one citation | `INDI.NAME.SOUR._APID` | Dropped | The import stores one per citation. The same is true of a citation anywhere else. | [#1999](https://github.com/cacack/my-family/issues/1999) |
| `_APID`, naming a member tree | `INDI.SOUR._APID` | Dropped | Ancestry writes `_APID 200000000001:1030:100000002` on a citation of its "Ancestry Family Trees" source. The GEDCOM parser skips a value of this form, wherever it stands. | [gedcom-go#1176](https://github.com/cacack/gedcom-go/issues/1176) |
| `_APID`, on a source | `SOUR._APID` | Dropped | Ancestry's number for the collection. Extension tags on a source record are not stored yet. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_ATL` | `OBJE._ATL` | Dropped | Undocumented; always `N` in the export this fixture is modeled on. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_CLON` | `OBJE._CLON` | Dropped | The item in another tree that this one was copied from. The six tags under it go with it. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_CREA` | `OBJE._CREA` | Dropped | When the item was added to Ancestry. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_DATE` | `OBJE._CLON._DATE` | Dropped | When the copied item was added to Ancestry. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_ENCR` | `OBJE._USER._ENCR`, `OBJE._CLON._USER._ENCR` | Dropped | Says that the user ID above it is encrypted. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_ENV` | `HEAD.SOUR._TREE._ENV` | Dropped | The Ancestry system that wrote the file. | Not user data |
| `_HGHT` | `OBJE.FILE.FORM._HGHT` | Import only | The picture's height in pixels. The media API returns it as declared by the file. | [#1569](https://github.com/cacack/my-family/issues/1569), [#2295](https://github.com/cacack/my-family/issues/2295) |
| `_HPID` | `*.SOUR._HPID` | Kept | The husband's record behind a marriage citation. Kept as written, but not shown in the app ([ADR-013](./adr/013-gedcom-extension-structures.md)). |  |
| `_LKID` | `OBJE._MSER._LKID` | Dropped | An object ID; undocumented. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_MILT` | `INDI._MILT` | Kept | A military event, with its date, place, note and citation. Kept as written, but not shown in the app or on timelines ([ADR-013](./adr/013-gedcom-extension-structures.md)). |  |
| `_MSER` | `OBJE._MSER` | Dropped | Undocumented; seen on an item that came from Fold3. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_MTYPE` | `OBJE.FILE.FORM._MTYPE` | Dropped | Ancestry's category for the item, such as `portrait` or `document`. | [#2295](https://github.com/cacack/my-family/issues/2295) |
| `_OID`, on a media record | `OBJE._OID` | Kept | Ancestry's ID for the item. Kept as an external ID. | [#1569](https://github.com/cacack/my-family/issues/1569) |
| `_OID`, of the item copied | `OBJE._CLON._OID` | Dropped | The ID of the item in the other tree. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_ORIG` | `OBJE._ORIG` | Dropped | Where the item came from: `u` for most, or a site such as `fold3`. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_PID` | `OBJE._CLON._PID` | Dropped | The person in the other tree. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_PRIM` | `INDI.OBJE._PRIM` | Kept | Marks the person's main picture. It becomes the profile photo. |  |
| `_SIZE` | `OBJE.FILE.FORM._SIZE` | Import only | The file's size in bytes. The media API returns it as declared by the file. | [#1569](https://github.com/cacack/my-family/issues/1569), [#2295](https://github.com/cacack/my-family/issues/2295) |
| `_STYPE` | `OBJE.FILE.FORM._STYPE` | Dropped | The format of the file on Ancestry, which can differ from `FORM`: a `png` or `heic` under `FORM jpg`. | [#2295](https://github.com/cacack/my-family/issues/2295) |
| `_TID` | `OBJE._CLON._TID` | Dropped | The other tree. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_TREE` | `HEAD.SOUR._TREE`, `HEAD.SOUR._TREE.RIN`, `HEAD.SOUR._TREE.NOTE` | Dropped | The name, number and description of the tree on Ancestry. | [#2296](https://github.com/cacack/my-family/issues/2296) |
| `_URL` | `OBJE._ORIG._URL` | Dropped | The page the item came from. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_USER` | `OBJE._USER`, `OBJE._CLON._USER` | Dropped | The Ancestry user who added the item, encrypted. | [#1952](https://github.com/cacack/my-family/issues/1952) |
| `_WDTH` | `OBJE.FILE.FORM._WDTH` | Import only | The picture's width in pixels. The media API returns it as declared by the file. | [#1569](https://github.com/cacack/my-family/issues/1569), [#2295](https://github.com/cacack/my-family/issues/2295) |
| `_WPID` | `*.SOUR._WPID` | Kept | The wife's record behind a marriage citation. Kept like `_HPID`. |  |

## Other structures

| Structure | Where | Result | What happens and why | Issue |
|---|---|---|---|---|
| A citation on the person as a whole | `INDI.SOUR` | Kept | Ancestry cites the same source under the fact and again on the person. Both citations are kept, each in its place. | [#1581](https://github.com/cacack/my-family/issues/1581) |
| A citation under the person's sex | `INDI.SEX.SOUR`, `INDI.SEX.SOUR.*` | Dropped | There is no place for it yet. The import warns. | [#2293](https://github.com/cacack/my-family/issues/2293) |
| A citation that names no source | `INDI.SOUR`, `INDI.SOUR._APID`, `INDI.DEAT.SOUR`, `INDI.DEAT.SOUR.*` | Dropped | A `SOUR` with nothing after it and only an `_APID` below, under any name or fact, or on the person. The import warns. | [#2293](https://github.com/cacack/my-family/issues/2293) |
| The web address of a citation | `*.SOUR.DATA`, `*.SOUR.DATA.WWW` | Dropped | GEDCOM allows no `WWW` there, and the GEDCOM parser does not pass it on. The import warns. | [gedcom-go#1177](https://github.com/cacack/gedcom-go/issues/1177) |
| A marriage or divorce on a person | `INDI.MARR`, `INDI.MARR.*` | Kept | GEDCOM allows these on a family only. The import moves the event to the family, or joins it to the copy already there, and export writes it there. | [#1967](https://github.com/cacack/my-family/issues/1967) |
| A marriage or divorce that could be of several families | `INDI.MARR`, `INDI.MARR.*` | Dropped | The person has several families and nothing in the file says which one is meant. The import warns, giving the date and place. | [#2294](https://github.com/cacack/my-family/issues/2294) |
| A date in words, or text that is no date | `INDI.*.DATE` | Kept | `1 June 1925`, `Before 1961`, `1917-1923` or a cemetery's name. The text is kept and written back as it was. The import warns. |  |
| A note under a fact | `INDI.*.NOTE` | Kept | Kept on the fact. An earlier version dropped some with a warning. |  |
| The date and place of a publication | `SOUR.PUBL.DATE`, `SOUR.PUBL.PLAC` | Import only | GEDCOM allows only text in `PUBL`. The date becomes the source's publish date and the place joins its publisher. Export writes all of it as one `PUBL` text. |  |
| A media item with an empty `FILE` | `OBJE.FILE` | Kept | Ancestry names each item but gives neither the file nor its address. The item is imported without a file and listed under Research > Media Without Files. |  |
| The date of a media item | `OBJE.DATE` | Import only | GEDCOM allows no `DATE` there. The media API returns it. The import warns. | [#1569](https://github.com/cacack/my-family/issues/1569), [#2295](https://github.com/cacack/my-family/issues/2295) |
| The place of a media item | `OBJE.PLAC` | Dropped | GEDCOM allows no `PLAC` there, and media have no place in the app. The import warns. | [#2295](https://github.com/cacack/my-family/issues/2295) |
| The rest of the header | `HEAD.SUBM`, `HEAD.SOUR.VERS`, `HEAD.SOUR.NAME`, `HEAD.SOUR.CORP`, `HEAD.SOUR.CORP.*`, `HEAD.DATE`, `HEAD.DATE.TIME` | Dropped | Says which program wrote the file and when. Export writes its own header. The submitter's record is kept. | Not user data |

## Warnings

What the import's warnings about such a file mean. The quoted part is the same for every line of
the kind, except where a row says that the tag in it varies.

| Warning | About | The data is |
|---|---|---|
| `NONSTANDARD_DATE: non-standard value for DATE` | A date in words that can still be read, such as `1 June 1925`. | Kept as written, but a month spelled out is not used for sorting yet ([#2313](https://github.com/cacack/my-family/issues/2313)) |
| `INVALID_VALUE: invalid value for DATE` | A date that cannot be read, such as `1917-1923`, or text that is no date. | Kept as written, but not used for sorting |
| `is not a GEDCOM date` | The dates of the two rows above, checked a second time, and such a date on a media item. | Kept as written; import only for a media item |
| `MISPLACED_TAG: DATE is not allowed under OBJE` | The date of a media item. | Import only |
| `MISPLACED_TAG: PLAC is not allowed under OBJE` | The place of a media item. | Dropped |
| `MISPLACED_TAG: WWW is not allowed under DATA` | The web address of a citation. | Dropped |
| `MISPLACED_TAG: MARR is not allowed under INDI` | A marriage on a person. | Kept, unless the next warning names it |
| `not imported: it is a family event` | A marriage or divorce that could be of several families. | Dropped |
| `SOUR under SEX not imported` | A citation under the person's sex. | Dropped |
| `SOUR under DEAT not imported: ""` | A citation under a name or fact that names no source. The tag varies: it is what the citation stands under, such as `NAME` or `RESI`. | Dropped |
| `SOUR not imported: ""` | A citation on the person that names no source. | Dropped |
| `SOUR under _MILT not imported as a citation` | A citation of a military event. | Kept inside the `_MILT` event, but it is no citation in the app |
