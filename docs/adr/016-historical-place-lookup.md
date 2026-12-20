# ADR-016: Historical Place Lookup — Wikidata as the Second Geocoder Provider, No Fallback or Date Ranking Yet

**Status:** Proposed
**Date:** 2026-12-20
**Decision Makers:** Project maintainer
**Related Features:** [#1564](https://github.com/cacack/my-family/issues/1564) (this spike),
[#1562](https://github.com/cacack/my-family/issues/1562) (the geocoder and its Nominatim provider),
[#1563](https://github.com/cacack/my-family/issues/1563) (match precision `full` or `partial`),
[#52](https://github.com/cacack/my-family/issues/52) (historical place context),
milestone Places & Geography

## Context

The geocoder (#1562) asks Nominatim for candidate coordinates for a place name, behind a small
`geocode.Provider` interface (`internal/geocode/geocode.go`). It is opt-in (`GEOCODER_ENABLED`),
cached and paced at one request a second, and the app shows up to five candidates
(`geocode.MaxCandidates`) for a person to pick from. Modern geocoders are expected to fail on the
names genealogists record: renamed towns, dissolved states, old spellings. This spike measured how
badly, compared the sources that know historical names, and measured two things the app could do
without any outside source.

The owner set the ground rules on #1564 (2026-11-22): a source needs no API key by default, its
terms allow use from a self-hosted app and from a paid hosted service, it is off unless the server's
operator turns it on, and one that works offline wins a tie. FamilySearch Places and the Newberry
atlas were dropped up front. "No second provider" is an acceptable answer. Per
[ADR-009](./009-place-data-model.md) §11, a historical name the app learns becomes an alias of a
place record.

### The test set

[`testdata/historical-places/places.tsv`](../../testdata/historical-places/places.tsv): 56 place
names copied as written from `testdata/gedcom-5.5/royal92.ged`, each with the year of the event it
sits on there (1090 to 1945) and where the place is today. They span 21 present-day countries:
renamed towns (Konigsberg, Stettin, Tiflis, Salonika, Leghorn), exonyms (Lyons, Louvain,
Flensborg), old spellings and typos (Bolongne, Marlebridge, Ni jmegen), dissolved states and
regions (Yugoslavia, Czechoslovakia, Castile, Holy Land), and qualified names
(`Near Borga,Finland,Finland`, `Olesko,Now:,Ukraine,SSR`). Place names only, no person data.

A source's answer is a **hit** when its top candidate lies within the place's tolerance of the
known location (25 km for a town, 40 km for "near" places, 150 to 500 km for regions and states), a
**wrong match** when it lies outside, and a **miss** when there is none. **In first 5** counts the
places whose location is among the first five candidates, the list the app shows.

[`testdata/historical-places/measure`](../../testdata/historical-places/measure/main.go) runs it:
`go run ./testdata/historical-places/measure -geonames cities500.txt`. Nominatim is asked through
the app's own provider with the whole name, its non-empty parts joined (so `Tunis,,,Africa` is
asked as `Tunis, Africa`). The other sources look up a name, not an address, so they are asked for
the leftmost part. A lookup that failed (a timeout or an HTTP error) counts as a miss; the harness
prints the number of failed lookups per source. The numbers are a snapshot of live services run on
2026-12-20, not a reproducible baseline: a repeat run moved Wikidata by one place.

## Results

| Source | Hit | Wrong match | Miss | In first 5 |
|---|---|---|---|---|
| Nominatim (today's provider) | 29 (52%) | 15 (27%) | 12 (21%) | 33 (59%) |
| Nominatim + fallback | 32 (57%) | 21 (38%) | 3 (5%) | 36 (64%) |
| **Wikidata** | **37 (66%)** | **8 (14%)** | 11 (20%) | **43 (77%)** |
| Wikidata + fallback | 38 (68%) | 12 (21%) | 6 (11%) | 46 (82%) |
| Wikidata + date ranking | 38 (68%) | 7 (12%) | 11 (20%) | 43 (77%) |
| World Historical Gazetteer | 19 (34%) | 16 (29%) | 21 (38%) | 32 (57%) |
| WHG + date ranking | 19 (34%) | 16 (29%) | 21 (38%) | 32 (57%) |
| GOV | 12 (21%) | 19 (34%) | 25 (45%) | 16 (29%) |
| Getty TGN | 27 (48%) | 7 (12%) | 22 (39%) | 32 (57%) |
| GeoNames (offline dump) | 29 (52%) | 4 (7%) | 23 (41%) | 31 (55%) |

What the numbers hide:

- **Nominatim's hits flatter it.** Four of its 29 are accidents that land near the right place:
  `Konigsberg,Prussia` matched a café named "Пруссия" in Kaliningrad, `Tunis,,,Africa` a street
  named "africa", `Acre,Palestine` a "Palestine Street" 22 km from Akko, and `Czechoslovakia` a
  street in Austria. Its wrong matches are the failure the spike was about: Salonika in Bogotá,
  Odessa in Texas, Holy Land in Minneapolis, Castile in New York, Yugoslavia a Bolivian peak,
  Brunn and Gottorp the wrong village.
- **Wikidata gets the historical names right** that Nominatim gets wrong: Salonika, Brunn, Odessa,
  Lyons, Marseilles, Holy Land, Castile, Yugoslavia. Its wrong matches are homonyms it ranks first
  (Cassel in the Nord, Bruges in the Gironde, Acre in Brazil, Chalus in Iran, Livadia in Greece).
  Six more places have the right answer somewhere in its first five than have it first. Its
  misses are the misspellings and minor Danish manors (Coldingen, Klausholm, Bolongne, Marlebridge).
- **WHG** answers many names with records that carry no point, or ranks an unrelated record first.
- **GOV** is the richest for central Europe's dated jurisdictions, but its name search is unranked
  substring matching (the first settlement for "Konigsberg" is in Silesia), its REST search
  answered HTTP 500 on every call during the spike (the harness read the search page instead), and
  outside central Europe it has little. The harness takes only its first three settlements, since
  each needs a paced position request, so its "in first 5" counts three candidates.
- **Getty TGN** matches only the exact literal (no "Konigsberg" without the umlaut) and has no
  relevance order (the harness ranks by number of names).
- **GeoNames offline** (the `cities500` dump) is accurate when it answers, but it holds populated
  places only, so every region and state is a miss, and its alternate names are not flagged as
  historical in that file.

### The two options that need no outside source

- **Fallback matching** (on a miss, drop the leading part and retry, down to the last part) turned
  9 of Nominatim's 12 misses into answers, but only 3 into hits (Afflighem to Flanders, Herdeby to
  Lincolnshire, `Isle of Kerkira,Mon Repos` to Mon Repos) and 6 into wrong matches: `Livadia,Crimea`
  to the centroid of Russia, `Antvorslev,Castle` to a castle in India, `Near Borga,Finland` to
  another Finnish region. On Wikidata it added one hit and four wrong matches. **Dropped.** A
  broader part is a different, larger place; offering its centroid as the place's location blurs
  uncertain data into established fact, which the [ethos](../ETHOS.md) says to keep apart.
- **Date-aware ranking** (prefer a candidate whose inception and dissolution dates contain the
  event's year) changed the top candidate for 4 of 56 places on Wikidata: one fix (`Tunis,,,Africa`
  moved from Tunisia to the city), one better entity (the Kingdom rather than the Socialist Federal
  Republic of Yugoslavia for 1929), one neutral (Brittany), and one worse (Thuringia became the
  river Saale, still inside the tolerance). On WHG it changed nothing. Nominatim, GeoNames and TGN
  carry no dates to rank by. **Dropped for now.** One net hit does not pay for the parsing of
  Wikidata's dates; it is worth revisiting when places carry dated names (ADR-009 §11).

### Terms of each source

| Source | Licence and attribution | Commercial use | Key | Rate limit | Offline |
|---|---|---|---|---|---|
| Nominatim (public) | Data ODbL 1.0, credit "© OpenStreetMap contributors" ([copyright](https://www.openstreetmap.org/copyright)) | Data yes; the public service warns commercial apps it may withdraw access ([policy](https://operations.osmfoundation.org/policies/nominatim/)) | No; identifying User-Agent required | 1 request/s absolute maximum, no bulk ([policy](https://operations.osmfoundation.org/policies/nominatim/)) | Only by running your own Nominatim server |
| Wikidata | CC0, no attribution required ([licensing](https://www.wikidata.org/wiki/Wikidata:Licensing)) | Yes | No; identifying User-Agent required ([policy](https://foundation.wikimedia.org/wiki/Policy:Wikimedia_Foundation_User-Agent_Policy)) | No fixed read limit; requests in series, not parallel ([etiquette](https://www.mediawiki.org/wiki/API:Etiquette)) | Full dumps ([dumps](https://dumps.wikimedia.org/wikidatawiki/entities/)); a place subset would have to be extracted |
| World Historical Gazetteer | Per contributing dataset (e.g. CC BY 4.0); records of undetermined licence are withheld ([API docs](https://docs.whgazetteer.org/content/technical/apis.html)) | Depends on each record's licence | **Yes**: the supported API needs a token; the keyless index API used here is deprecated and being retired ([API docs](https://docs.whgazetteer.org/content/technical/apis.html)) | 600 queries/min, 5,000 requests/day per token ([API docs](https://docs.whgazetteer.org/content/technical/apis.html)) | No bulk download found |
| GOV | CC BY-SA 4.0, name GOV as the source ([REST API](https://docs.genealogy.net/gov/referenz/rest-api/)) | Yes, with attribution and share-alike | No | None stated ([REST API](https://docs.genealogy.net/gov/referenz/rest-api/)) | No bulk download found |
| Getty TGN | ODC-By 1.0, cite Getty and its contributors ([obtain](https://www.getty.edu/research/tools/vocabularies/obtain/)) | Yes, with attribution | No | None stated; SPARQL at `data.getty.edu/vocab/sparql` (the old `vocab.getty.edu/sparql` answers 404) | Full N-Triples download ([obtain](https://www.getty.edu/research/tools/vocabularies/obtain/)) |
| GeoNames | CC BY 4.0, credit GeoNames ([readme](https://download.geonames.org/export/dump/readme.txt)) | Yes ([terms](https://www.geonames.org/export/)) | Web services **yes**: a free `username` ([terms](https://www.geonames.org/export/)) | 10,000 credits/day, 1,000/hour per username ([terms](https://www.geonames.org/export/)) | Yes: daily dumps ([readme](https://download.geonames.org/export/dump/readme.txt)) |

## Decision Drivers

- **Better nothing than wrong.** A wrong candidate costs a researcher more than a missing one.
- **The owner's ground rules**: no key by default, commercial use allowed, opt-in, offline wins a
  tie.
- **Fits the existing interface.** A second provider implements `geocode.Provider` and reuses the
  cache, pacing and opt-in of #1562.
- **Simple over complex.** No new storage, no bundled dataset, no second matching rule.

## Considered Options

### Option 1: No second provider

**Pros:** Nothing to build. **Cons:** Nominatim misses or gets wrong 48% of the test set, and its
wrong matches are on another continent.

### Option 2: Wikidata as a second provider

**Pros:** The best hit rate (66%), a wrong-match rate (14%) second only to Getty TGN's (12%)
among the online sources, the right place in the first five for 77%. CC0, no key, commercial use allowed. Dates on its entities
leave room for date ranking later. **Cons:** Another outside service receiving place names, so it
needs the same opt-in. Homonyms still rank first sometimes.

### Option 3: GeoNames bundled offline

**Pros:** Works offline, the fewest wrong matches (7%). **Cons:** A 13 MB download to keep fresh,
a CC BY credit to show, and every region and state is a miss; a dump that covered them
(`allCountries`) is far larger. Its hit rate is no better than Nominatim's.

### Option 4: WHG, GOV or Getty TGN

**Cons:** WHG needs a token and has the lowest coverage of the online sources. GOV's search is
unranked and was failing. TGN has slightly fewer wrong matches than Wikidata (7 to 8), but it
matches only exact spellings and misses 39% of the set, so it answers far fewer places right
(48% to 66%, and 57% to 77% in the first five). None beats Wikidata on hits or the first five.

## Decision

We chose **Option 2: a Wikidata provider** behind `geocode.Provider`, opt-in like Nominatim, asked
for the leftmost part of the place name and returning only items that have coordinates. Its
candidates are shown beside Nominatim's, so a person can pick either; neither is applied
automatically. **Fallback matching and date-aware ranking are not built.**

GeoNames would win a tie on being offline, but there was no tie: it scored no better than the
provider the app already has.

## Consequences

### Positive

- Historical and foreign names that Nominatim places on the wrong continent get a correct
  candidate in most cases.
- No licence duty: Wikidata is CC0, so a candidate carries no attribution text.

### Negative

- A second outside service sees place names when the operator enables it.
  - Mitigation: its own opt-in setting, documented beside `GEOCODER_ENABLED`, with the same
    cache and pacing.
- A homonym can still rank first (Cassel, Bruges, Acre).
  - Mitigation: the candidate list shows Wikidata's description, so the person can tell the
    Brazilian state from the city in Israel; filtering by the later parts of the place name is a
    possible follow-up, not measured here.

### Neutral

- A Wikidata item ID on a chosen candidate is the external ID that ADR-009 §11 reserves for
  gazetteer links.

## Follow-up issues

- Add an opt-in Wikidata provider for historical place names (behind `geocode.Provider`, its own
  enable setting, candidates with Wikidata's description, tests with a fake server). Two points
  it must settle:
  - **Cache key.** The geocode cache is keyed by the place name alone (`geocode.Lookup.Search`,
    the `geocode_cache` table), so a second provider sharing it would serve the other provider's
    answers. The key must include the provider, and each provider keeps its own pacing.
  - **Match precision.** `Candidate.Query` is the text that matched, and `partial` today means a
    broader part of the name (#1563). A leftmost-part match is the narrowest part with the context
    unchecked, so the provider must state what `Query` holds and which precision such a pick is
    saved with, updating the `MatchPrecision` doc comment if `partial` is widened.
- Update #52's children and its "Where the original scope went" table: the "historical place name
  database" row now points at the Wikidata provider; boundaries stay with map work.

## References

- [#1564](https://github.com/cacack/my-family/issues/1564) — the spike and the owner's ground rules
- [ADR-009](./009-place-data-model.md) §11 — dated historical names as aliases; gazetteer IDs
- [`internal/geocode`](../../internal/geocode/geocode.go) — the provider interface
- [ETHOS](../ETHOS.md) — uncertain data kept distinct from established facts
