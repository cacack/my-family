# Historical events data

The historical events the person timeline shows beside a person's own events
([ADR-012](../../../docs/adr/012-historical-events.md), #1032).

- `events.json`: the events. Each has a stable `id` (`wikidata:` plus the item ID), the `wikidata`
  item it was drawn from, a `name`, a `start_year`, an `end_year` when it spans more than one year,
  a `category` (`war`, `epidemic`, `famine`, `disaster`, `migration`, `political`, `law`) and the
  `countries` it applied to (empty means worldwide).
- `countries.json`: the countries the events name. Each is a Wikidata item `id` and the `names`
  it is recorded under in genealogy data, the first shown as where an event applied. A historical
  state is a country of its own. A name never
  contains a comma and no two countries share a name (under `PlaceKey`).

`go test ./internal/historicalevent` checks that both files are well formed.

## Source and license

**Source:** [Wikidata](https://www.wikidata.org/). Every event names the Wikidata item it was
drawn from, and the timeline links each event to that item.

**License:** Wikidata's structured data is released under
[CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/)
([Wikidata:Licensing](https://www.wikidata.org/wiki/Wikidata:Licensing)), so these files are
CC0 1.0 too. No attribution is required.

## How the set was drawn

Drawn on 2026-12-20, by hand, from the Wikidata API (`wbgetentities`), looking items up by
their English Wikipedia titles:

- **Selection:** events a genealogist would recognize as shaping lives: wars, epidemics, famines,
  mass migrations, major disasters, and changes of state or law that affected records. An item is
  left out when its dates are not clear from it: no start (`P580`) or point in time (`P585`), or
  a start with no end (`P582`) for an event that ran longer than a year, such as the COVID-19
  pandemic.
- **Name:** the item's English label, with typography or a disambiguating word adjusted.
- **Years:** `start_year` from `P580`, else `P585`; `end_year` from `P582`, left out when it is
  the start year.
- **Countries:** chosen by hand from the item's country (`P17`), participants and location
  statements, which are often incomplete or name a modern state for a historical event. An event
  that spans a change of state lists each state it applied to; events of the United Kingdom also
  list England, Scotland and Wales, the names genealogy data records them under. A worldwide
  event (the world wars, the influenza pandemics) lists none.

The set is a snapshot: refreshing or growing it is a data change by pull request, never at run
time. ADR-012 expects it to grow toward a few hundred events.
