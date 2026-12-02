/**
 * Where one person's events happened, for the person page's map (#1030): the
 * events of their timeline that name a place, split into those with
 * coordinates, numbered in date order, and those without.
 */

import { formatGenDate, type LifeEvent, type PersonDetail } from '#lib/api/client.js';
import { parseGedcomCoordinate } from './coordinates';
import { buildTimeline, timelineEntries, type TimelineEntry } from './timeline';

export interface MappedPlace {
	/** Its place in date order, from 1; undated events come last. */
	number: number;
	entry: TimelineEntry;
	/** [longitude, latitude] in degrees, as d3 projections take them. */
	position: [number, number];
}

export interface PersonPlaces {
	mapped: MappedPlace[];
	/** Events with a place but no usable coordinates, in the same order. */
	notMapped: TimelineEntry[];
}

type PersonPlaceFields = Pick<
	PersonDetail,
	| 'id'
	| 'birth_date'
	| 'birth_place'
	| 'birth_place_latitude'
	| 'birth_place_longitude'
	| 'birth_place_resolved'
	| 'death_date'
	| 'death_place'
	| 'death_place_latitude'
	| 'death_place_longitude'
	| 'death_place_resolved'
>;

/**
 * A record's effective coordinates (ADR-009 §5): its own pair when both halves
 * are set, otherwise its resolved place's pair, otherwise none. A pair that
 * does not parse is none, as on the site-wide map.
 */
export function effectivePosition(
	latitude: string | null | undefined,
	longitude: string | null | undefined,
	resolved: LifeEvent['place_resolved']
): [number, number] | undefined {
	const own = latitude && longitude;
	const lat = parseGedcomCoordinate(own ? latitude : resolved?.latitude, 'latitude');
	const lon = parseGedcomCoordinate(own ? longitude : resolved?.longitude, 'longitude');
	return lat === undefined || lon === undefined ? undefined : [lon, lat];
}

/**
 * The person's birth, death and life events that name a place, in timeline
 * order (dated first, then undated). Negated events and marriages are left
 * out, as the map does not show them.
 */
export function personPlaces(person: PersonPlaceFields, lifeEvents: LifeEvent[]): PersonPlaces {
	const positions = new Map<string, [number, number] | undefined>([
		['birth', effectivePosition(person.birth_place_latitude, person.birth_place_longitude, person.birth_place_resolved)],
		['death', effectivePosition(person.death_place_latitude, person.death_place_longitude, person.death_place_resolved)],
		...lifeEvents.map(
			(event) => [event.id, effectivePosition(event.place_latitude, event.place_longitude, event.place_resolved)] as const
		)
	]);
	const { dated, undated } = buildTimeline(timelineEntries(person, lifeEvents, []));
	const mapped: MappedPlace[] = [];
	const notMapped: TimelineEntry[] = [];
	for (const entry of [...dated, ...undated]) {
		if (!entry.place?.trim()) continue;
		const position = positions.get(entry.key);
		if (position) mapped.push({ number: mapped.length + 1, entry, position });
		else notMapped.push(entry);
	}
	return { mapped, notMapped };
}

/** An event as one line: "Event (Military service), BET 1862 AND 1865, New Orleans". */
export function placeEventText(entry: TimelineEntry): string {
	const type = entry.detail ? `${entry.label} (${entry.detail})` : entry.label;
	return `${type}, ${formatGenDate(entry.date) || 'no date'}, ${entry.place}`;
}
