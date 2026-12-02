import { describe, it, expect } from 'vitest';
import type { LifeEvent, PersonDetail } from '#lib/api/client.js';
import { effectivePosition, personPlaces, placeEventText } from './personPlaces';

const PERSON_ID = 'p1';

function person(overrides: Partial<PersonDetail> = {}): PersonDetail {
	return {
		id: PERSON_ID,
		given_name: 'Patrick',
		surname: 'Clancy',
		birth_date: { raw: 'ABT 1838', qualifier: 'abt', year: 1838 },
		birth_place: 'Skibbereen',
		birth_place_latitude: 'N51.55',
		birth_place_longitude: 'W9.2667',
		death_date: { raw: '14 MAR 1901', year: 1901, month: 3, day: 14 },
		death_place: 'Lowell',
		death_place_latitude: 'N42.6334',
		death_place_longitude: 'W71.3162',
		version: 1,
		...overrides
	} as PersonDetail;
}

function lifeEvent(overrides: Partial<LifeEvent>): LifeEvent {
	return { id: 'e', owner_type: 'person', owner_id: PERSON_ID, fact_type: 'person_residence', is_negated: false, version: 1, ...overrides };
}

describe('effectivePosition', () => {
	const resolved = { id: 'pl', latitude: 'N42.36', longitude: 'W71.06' };

	it.each([
		['its own pair over the place', 'N1', 'E2', resolved, [2, 1]],
		["the place's pair when it has none", undefined, undefined, resolved, [-71.06, 42.36]],
		["the place's pair when its own is half set", 'N1', null, resolved, [-71.06, 42.36]],
		['none when neither has one', undefined, undefined, { id: 'pl' }, undefined],
		['none when the pair does not parse', 'E1', 'N2', undefined, undefined]
	] as const)('takes %s', (_name, latitude, longitude, place, expected) => {
		expect(effectivePosition(latitude, longitude, place)).toEqual(expected);
	});
});

describe('personPlaces', () => {
	const burial = lifeEvent({
		id: 'burial',
		fact_type: 'person_burial',
		date: { raw: '18 MAR 1901', year: 1901, month: 3, day: 18 },
		place: 'St. Patrick Cemetery',
		place_latitude: 'N42.6151',
		place_longitude: 'W71.3368'
	});
	const census = lifeEvent({ id: 'census', fact_type: 'person_census', date: { raw: '1860', year: 1860 }, place: 'Lowell' });
	const resolvedCensus = { ...census, id: 'census2', date: { raw: '1870', year: 1870 }, place_resolved: { id: 'pl', latitude: 'N42.63', longitude: 'W71.31' } };
	const confirmation = lifeEvent({ id: 'conf', fact_type: 'person_confirmation', place: 'Skibbereen', place_latitude: 'N51.55', place_longitude: 'W9.2667' });
	const noPlace = lifeEvent({ id: 'occ', fact_type: 'person_retirement', date: { raw: '1890', year: 1890 } });
	const negated = lifeEvent({ id: 'neg', fact_type: 'person_emigration', is_negated: true, place: 'Cobh', place_latitude: 'N51.85', place_longitude: 'W8.29' });

	it('numbers events with coordinates in date order, undated last, and lists the rest as not mapped', () => {
		const { mapped, notMapped } = personPlaces(person(), [confirmation, burial, census, resolvedCensus, noPlace, negated]);
		expect(mapped.map((m) => [m.number, m.entry.key])).toEqual([
			[1, 'birth'],
			[2, 'census2'],
			[3, 'death'],
			[4, 'burial'],
			[5, 'conf']
		]);
		expect(mapped[0].position).toEqual([-9.2667, 51.55]);
		expect(mapped[1].position).toEqual([-71.31, 42.63]);
		expect(notMapped.map((e) => e.key)).toEqual(['census']);
	});

	it('leaves out events with no place, negated events and an empty record birth or death', () => {
		const { mapped, notMapped } = personPlaces(
			person({ birth_place: undefined, birth_date: undefined, death_place: '  ', death_place_latitude: null, death_place_longitude: null }),
			[noPlace, negated]
		);
		expect(mapped).toEqual([]);
		expect(notMapped).toEqual([]);
	});

	it('names an event by type, detail, date and place', () => {
		const { mapped } = personPlaces(person({ death_place: undefined }), [
			lifeEvent({ id: 'svc', fact_type: 'person_generic_event', type_detail: 'Military service', date: { raw: 'BET 1862 AND 1865', year: 1862 }, place: 'New Orleans', place_latitude: 'N29.95', place_longitude: 'W90.07' }),
			confirmation
		]);
		expect(mapped.map((m) => placeEventText(m.entry))).toEqual([
			'Birth, ABT 1838, Skibbereen',
			'Event (Military service), BET 1862 AND 1865, New Orleans',
			'Confirmation, no date, Skibbereen'
		]);
	});
});
