# ADR-012: Historical Events — a Bundled Wikidata Set Matched by Lifetime and Country

**Status:** Proposed
**Date:** 2026-11-30
**Decision Makers:** Project maintainer
**Related Features:** [#1625](https://github.com/cacack/my-family/issues/1625) (this spike),
[#1032](https://github.com/cacack/my-family/issues/1032) (the implementation),
[#1031](https://github.com/cacack/my-family/issues/1031) (the person timeline)

## Context

#1032 will show historical events, such as wars and epidemics, beside a person's own events on
their timeline. Three questions had to be answered first:

1. **Source.** Where the events come from, under what license, and what that license asks of us.
2. **Place matching.** How the app knows an event is relevant to where a person lived.
3. **User-entered events.** Whether a user can add or edit historical events in the first version.

What the code has today:

- **No historical events.** No data, no storage, no request, nothing on any timeline. The word
  "historical" appears in the code only for calendars and place names.
- **Places are records** ([ADR-009](./009-place-data-model.md)). Each place-bearing record keeps
  its text and resolves to a place through `PlaceKey` (`internal/repository/place.go`). A place has
  one parent: its key minus its leftmost part, or an explicit parent, resolved through aliases
  (`PlaceParents.Parent`, `internal/repository/place_tree.go`). Walking parents up ends at a
  top-level place. For GEDCOM-style text, smallest to largest, that is the last part: the country
  in `Boston, Suffolk, Massachusetts, USA`.
- **One binary** ([ADR-004](./004-single-binary-deployment.md)). Anything bundled is embedded with
  `go:embed`, as the frontend is (`internal/web/embed.go`).
- **The living rule** ([ADR-008](./008-privacy-model.md) §1) presumes a person with no death date
  alive until N years after birth, with N a tree setting (`LivingThresholdYears`, default 110).
- **License.** The project is AGPL-3.0 (`LICENSE`).

The data-source research is the 2026-02-16 comment on
[#27](https://github.com/cacack/my-family/issues/27). The owner set the direction on #1625
(2026-11-22):

1. **Source:** a small curated set drawn from Wikidata (CC0), bundled as seed data. Wikimedia "On
   This Day" and gramps-historical-facts stay open for later; this record states what each would
   require, with each license confirmed from its source.
2. **Place matching, first version:** time plus country only, using the top level of the place.
   Worldwide events are shown to everyone alive at the time. Finer matching waits for place
   records.
3. **User-entered events:** deferred. The first version is the bundled set, read-only, in a shape
   that does not block user-entered or user-edited events later.
4. **Addendum:** the app may one day be offered as a paid hosted service. Each source's terms on
   commercial use are stated, and none that forbids it may be chosen.

## Decision Drivers

- **Works offline, ships in one binary** (ADR-004). No live query to an outside service.
- **No license duty that slows the first version.** No attribution screen, no share-alike
  obligation on the project's own files.
- **Commercial use allowed** by every chosen source (owner's addendum).
- **Better nothing than wrong.** An event shown for a person who never lived where it happened is
  noise that undermines the timeline's credibility. Missing a relevant one is the lesser fault.
- **Builds on ADR-009.** One place-matching rule (`PlaceKey`, PL-002) and one hierarchy walk; no
  second rule for historical events.
- **Room for user-entered events** without changing the bundled data or the API response shape.

## Considered Options

### Sub-decision 1 — Where do the events come from?

Licenses were checked against each source on 2026-11-30.

#### Option 1A: A curated set drawn from Wikidata, bundled (chosen)

**License.** Structured data in Wikidata's main namespace is released under
[CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/)
([Wikidata:Licensing](https://www.wikidata.org/wiki/Wikidata:Licensing)). Labels and descriptions
are structured data too.
**Duty.** None. No attribution, no share-alike, no notice. Credit is a courtesy.
**Commercial use.** Allowed: CC0 waives every right, commercial use included.
**Pros:** structured (instance-of `P31`, start `P580`, end `P582`, point in time `P585`, country
`P17`), so dates and countries come with the item. Each entry links back to its item, which is
evidence the user can check. No license question for the hosted service.
**Cons:** curation is ours: Wikidata holds every war and epidemic, and the set has to be chosen and
its countries checked by hand. Few genealogy-specific milestones (census days, draft registrations)
are modelled as items with clean dates and countries.

#### Option 1B: Wikimedia "On This Day"

**License.** The feed returns Wikipedia text, which is
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) (and, unless noted, GFDL)
([Wikipedia:Copyrights](https://en.wikipedia.org/wiki/Wikipedia:Copyrights)). The #27 research
says 3.0; Wikipedia's text has been 4.0 since 2023.
**Duty.** Attribution: credit the authors, normally by a link to each page used, with a license
notice on every copy. Share-alike: a changed or adapted text is released under CC BY-SA 4.0 or
later, marked as changed. Bundling it would put a CC BY-SA file beside AGPL code; the two can sit
side by side as separate works, but the file keeps its own license, notice and attribution, and
the timeline has to show the credit.
**Commercial use.** Allowed: CC BY-SA has no non-commercial clause.
**Pros:** curated and readable.
**Cons:** text only: no country, often no end date, and keyed to a day of the year, so a place
match would need parsing prose. The API documentation at `api.wikimedia.org` now redirects to the
general Wikimedia APIs page, so the endpoint itself is in flux. Rejected for the first version;
it fits a later optional live source better than a bundled one.

#### Option 1C: gramps-historical-facts

**License.** [hartenthaler/gramps-historical-facts](https://github.com/hartenthaler/gramps-historical-facts)
is GPL-3.0 or later, and states no separate license for its data, so the CSV files are GPL-3.0 too.
**Duty.** GPL-3.0 §13 lets a GPL-3.0 work be combined with an AGPL-3.0 work. Each part keeps its
own license: the data stays GPL-3.0, with its notices kept, and the combined binary carries the
AGPL's network terms. Anyone receiving the data gets the GPL-3.0 rights to it.
**Commercial use.** Allowed: the GPL places no limit on commercial use, only on the terms of
redistribution.
**Pros:** made for genealogy timelines, with country-specific sets (US, Danish, Swedish,
Ukrainian).
**Cons:** the repository is marked deprecated and superseded by another of the author's projects,
whose license this spike could not confirm. Its rows are `from;to;text;url` with no country field
(the country is the file's locale), so a set has to be mapped to countries by hand. Rejected for
now; a successor under a compatible license can be reconsidered as described in *Reopening the
source*.

#### Option 1D: A large harvested set

**Pros:** coverage.
**Cons:** quality. Bulk Wikidata harvests are full of minor battles and local events, and country
claims (`P17`) are often modern states for historical events. Contradicts "better nothing than
wrong". Rejected.

#### Option 1E: Live queries to an outside service

**Cons:** breaks offline use and ADR-004, and sends a person's dates to a third party. Out of
scope (#1032).

### Sub-decision 2 — How is an event matched to a person?

#### Option 2A: Time only

**Cons:** a German ancestor sees the US Civil War. Noise.

#### Option 2B: Time plus the country at the top level of the person's places (chosen)

**Pros:** uses what ADR-009 already gives: every place has a top-level place, found by one walk.
No new rule, no free-text guessing below the country.
**Cons:** a place recorded without a country (`Boston`) matches no country, and a place recorded
under a modern country does not match an event filed under its historical state unless the event
lists both. Both miss rather than mislead.

#### Option 2C: Finer matching (state, region, coordinates, dated places)

**Cons:** needs dated names and parents (ADR-009 §11), or geometry the app does not have. Deferred
to the follow-up *Match historical events below the country*.

### Sub-decision 3 — Are user-entered historical events in the first version?

#### Option 3A: Yes, as a full entity

**Cons:** events, projections, both SQL stores, API, history, privacy and export: the 20-item entity
checklist ([INTEGRATION-MATRIX](../INTEGRATION-MATRIX.md)) for a feature whose first value is the
bundled set.

#### Option 3B: Deferred; the bundled set is read-only, in a shape that admits them later (chosen)

**Pros:** #1032 needs no event, table or projection, only a loader and a query.
**Cons:** a user cannot add a local event (a mill fire, a county flood) until the follow-up lands.

## Decision

We chose **1A + 2B + 3B**.

### 1. Source and license

- The bundled set is drawn **only from Wikidata**. Every entry names the Wikidata item it was taken
  from, and its dates, countries and name come from that item, checked by hand. A genealogy
  milestone with no Wikidata item is left out of the first version rather than written by us, so
  the file has one license.
- **License: CC0 1.0.** A `README.md` beside the data file says so, names Wikidata as the source,
  and says when and how the set was drawn. No attribution is shown on the timeline, because none
  is required; each event links to its Wikidata item instead, which serves the reader as a source.
- **Size.** A small curated set: on the order of a few hundred events, a file of a few hundred
  kilobytes, embedded with `go:embed`. Growth past that is a new decision, since it changes binary
  size (ADR-004).
- **Selection.** Events a genealogist would recognize as shaping lives: wars, epidemics, famines,
  mass migrations, major disasters, and changes of state or law that affected records. An event is
  in only when its dates and its countries are clear from the item.

### 2. Data shape

One JSON file of events and one of countries, embedded in a new read-only package (for example
`internal/historicalevent`). No events, projections or database tables (#1032).

An **event**:

| Field | Type | Notes |
|---|---|---|
| `id` | string | Stable: `wikidata:` plus the item ID (`wikidata:Q8676` for the American Civil War). |
| `wikidata` | string | The item ID. The link is derived from it. |
| `name` | string | English label, as on the item or shortened. |
| `start_year` | int | From `P580` or `P585`. |
| `end_year` | int, optional | From `P582`. Absent for a point in time. |
| `category` | enum | `war`, `epidemic`, `famine`, `disaster`, `migration`, `political`, `law`. |
| `countries` | list of country IDs | Empty means worldwide. |

A **country** is a Wikidata item ID and the names it is recorded under in genealogy data: its
labels, common short forms and abbreviations (`United States of America`, `United States`, `USA`,
`US`, `U.S.A.`). Historical states are countries of their own (`Kingdom of Prussia`,
`Prussia`), and an event that spans a change of state lists each state it applied to. A country
name never contains a comma (`Korea, Republic of`): `PlaceKey` would read it as two parts, and a
top-level place has one, so it could never match. The loader rejects such a name.

Years only: an event's month and day add little beside a lifetime and would raise calendar
questions (Julian dates, partial dates) for no gain.

**The response shape admits user events.** Each event in an API response also carries `origin`,
`bundled` for every entry in the first version, and a `source_url` in place of `wikidata`. A later
user-entered event has `origin: user`, a UUID `id` and its own citations, and is returned by the
same request in the same shape. Bundled IDs start with `wikidata:` and can never collide with a
UUID.

### 3. Place matching, first version

An event is shown on a person's timeline when **both** hold:

1. **Time.** The event's years, `start_year` to `end_year` (or `start_year` alone), overlap the
   person's lifetime, both ends inclusive: an event that ends in the birth year or starts in the
   death year is shown. An event without `end_year` is a point in time (`P585`); an item with a
   start but no clear end, such as an ongoing state, is left out by the selection rule
   (section 1), so a long event is never matched as one year. The lifetime runs from the birth
   year to the death year. The birth year is that of the birth date, or of the christening or
   baptism date when there is no birth date, as in ADR-008 §1. For a range or approximation the
   lifetime takes the narrowest reading: the latest year a birth value allows (as ADR-008 §1
   compares) and the earliest year a death value allows, the earliest across the record's death
   and the death life events that are not negated; a value with no bound on that side counts as
   no date. With no death year the lifetime runs to the birth year plus the tree's living
   threshold N (ADR-008 §1), or to the current year at request time if that is earlier, but
   never before the birth year.
   With no birth year, or a death year before the birth year, no event is shown (#1032).
2. **Place.** The event lists no country (worldwide), **or** one of its countries matches one of
   the person's **country places**.

A person's **country places** are found from the place-bearing records of that person that the
reader may see: birth, death, life events, attributes, and the marriage of each family the person
is a partner in. For each record whose text names a place, walk parents up from its resolved place
to the place that has none, with the walk `PlaceParents.Above` performs (ADR-009 §4). That
top-level place is a country place. `Above` is the one hierarchy walk and drops a parent that
closes a cycle, which an alias stated later can cause; a bare loop over `PlaceParents.Parent`
could then never end, so it is not used.

A country **matches** a country place when one of the country's names, put through `PlaceKey`
and then resolved through aliases (ADR-009 §3), equals the country place's key, which the walk
has already resolved. Both sides resolve, so an alias in either direction (`Deutschland` to
`Germany`, or `Germany` to `Deutschland`) makes them match. `PlaceKey` is the
only comparison (PL-002): letter case and spacing around commas are ignored, and nothing else.
`Deutschland` does not match `Germany` unless the country lists it or the user aliases one to the
other.

Consequences of the rule, all deliberate:

- **One-part places match only when they are a country.** `Boston` has itself as top level and
  matches nothing; `USA` matches the United States.
- **Only largest-last text matches.** Text written largest first (`Germany, Bavaria, Munich`), or
  a place whose explicit parent is not a country, has a top level that is not a country and
  matches nothing until the user fixes the text, parent or alias.
- **The place is not dated.** A person with any record in a country sees that country's events
  from across their lifetime, not only from the years they lived there. Dated matching waits for
  the follow-up below.
- **The country list is curated, not inferred.** A top-level place that no country lists (a
  misspelling, a language the list lacks) matches nothing until the user aliases it to a listed
  spelling.
- **Privacy.** Only records the reader may see are walked, so an event never appears because of a
  hidden record (ADR-008). Historical events themselves are public data.
- **Branches.** The records walked are those of the branch being read, as for any other read
  (ADR-005). Place facts, aliases and parents are main-only (ADR-009 §6).

### 4. User-entered historical events

Delivered in [#1893](https://github.com/cacack/my-family/issues/1893): a main-only entity
(`HistoricalEventCreated`, `Updated` and `Deleted`) with a name, start and optional end year,
category (any of section 2's, or `other` for an event none of them fits, [#2101](https://github.com/cacack/my-family/issues/2101); no bundled event has it), countries and free-text citations, returned beside the bundled set by the same requests
in the section 2 shape (`origin: user`, a UUID `id`). A user event's countries are written as a
place's top level is; one that is a name of a bundled country stands for every name of that
country, and otherwise it is matched by section 3's rule as written. A bundled event can be hidden
for the tree (`BundledHistoricalEventHidden` and `Shown`, on a stream derived from its id); its data
is never changed. User events and hidden marks are in the history, the JSON tree export and every
backup. The first version, recorded below, deferred them.

Deferred. The first version is the bundled set, read-only. The follow-up
*User-entered historical events* (#1893) makes them a main-only entity with its own events,
citations and export, returned beside the bundled set in the response shape of section 2. A
bundled event is never edited in place; hiding one or adding a local note to one is part of that
follow-up.

### 5. Reopening the source

To add a source later, check four things and record them in an ADR amending this one:

| Source | License | Duty when bundled | Commercial use |
|---|---|---|---|
| Wikidata | CC0 1.0 | None | Allowed |
| Wikimedia "On This Day" | CC BY-SA 4.0 (and GFDL) | Attribution with a link per page and a license notice, shown where the text is displayed; changes released under CC BY-SA 4.0 or later; the file keeps its own license beside the AGPL code | Allowed |
| gramps-historical-facts | GPL-3.0 or later | Keep the notices; the data stays GPL-3.0 inside the AGPL-3.0 binary (GPL-3.0 §13); recipients get the source of the data | Allowed |

A source whose terms forbid commercial use is never chosen. The table states the terms as checked
on 2026-11-30; the source itself is the authority.

## Consequences

### Positive

- #1032 needs no events, projections, tables or migrations: a loader, a query and a component.
- No license duty, no attribution screen, and no question for a paid hosted service.
- No second place-matching rule: country matching is `PlaceKey` over ADR-009's top-level places.
- Every event links to a checkable source.
- User-entered events can be added without changing the bundled data or the response shape.

### Negative

- Coverage is small and curated by hand.
  - Mitigation: the selection rule and the source item make each entry reviewable; the set grows
    by pull request.
- Places recorded without a country, or under a spelling no country lists, match no regional event.
  - Mitigation: an alias to a listed spelling fixes every record at once (ADR-009 §3).
- Matching is by lifetime and country, not by when the person lived there. An emigrant sees events
  of both countries across their whole life.
  - Mitigation: the follow-up *Match historical events below the country* covers dated matching.
- Country names are curated in one language family to start.
  - Mitigation: the country file takes more names without a code change.

### Neutral

- Bundled events are not user data and are not exported (ETHOS "Everything comes out" applies to
  user-entered events, which the follow-up exports).
- Wikidata items change; the set is a snapshot. Refreshing it is a data change by pull request,
  never at run time.

## Deferred Parts

Filed in the *Places & Geography* milestone:

1. **User-entered historical events** (#1893). A main-only entity with citations, history, privacy and
   export, returned beside the bundled set (section 4).
2. **Match historical events below the country** (#1894). Regions and dated places, after dated names and
   parents on the place record (ADR-009 §11, #52).

## References

- [ADR-004](./004-single-binary-deployment.md) - single binary, `go:embed`
- [ADR-005](./005-research-branch-data-model.md) - branch overlays
- [ADR-008](./008-privacy-model.md) - living rule and threshold N; reads through the privacy overlay
- [ADR-009](./009-place-data-model.md) - `PlaceKey`, aliases, the parent walk
- [#1625](https://github.com/cacack/my-family/issues/1625) - this spike, with the owner's decisions
  in its comments; [#1032](https://github.com/cacack/my-family/issues/1032) - the implementation;
  [#27](https://github.com/cacack/my-family/issues/27) - the 2026-02-16 data-source research;
  [#52](https://github.com/cacack/my-family/issues/52) - historical place context;
  [#540](https://github.com/cacack/my-family/issues/540) - structured places
- [Wikidata:Licensing](https://www.wikidata.org/wiki/Wikidata:Licensing),
  [Wikipedia:Copyrights](https://en.wikipedia.org/wiki/Wikipedia:Copyrights),
  [hartenthaler/gramps-historical-facts](https://github.com/hartenthaler/gramps-historical-facts),
  [GNU GPL-3.0](https://www.gnu.org/licenses/gpl-3.0.html) §13
