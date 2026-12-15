import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import PersonPlaces from './PersonPlaces.svelte';
import type { LifeEvent, PersonDetail } from '#lib/api/client.js';

// The real bundled outline, unless a test makes it fail
const atlas = vi.hoisted(() => ({ fail: false }));
vi.mock('#lib/utils/worldAtlas.js', async (importOriginal) => {
	const actual = await importOriginal<typeof import('#lib/utils/worldAtlas.js')>();
	return {
		loadWorldAtlas: () => (atlas.fail ? Promise.reject(new Error('blocked')) : actual.loadWorldAtlas())
	};
});

const PERSON_ID = 'p1';

function person(overrides: Partial<PersonDetail> = {}): PersonDetail {
	return {
		id: PERSON_ID,
		given_name: 'Patrick',
		surname: 'Clancy',
		birth_date: { raw: 'ABT 1838', qualifier: 'abt', year: 1838 },
		birth_place: 'Skibbereen, County Cork',
		birth_place_latitude: 'N51.55',
		birth_place_longitude: 'W9.2667',
		death_date: { raw: '14 MAR 1901', year: 1901, month: 3, day: 14 },
		death_place: 'Lowell, Massachusetts',
		death_place_latitude: 'N42.6334',
		death_place_longitude: 'W71.3162',
		version: 1,
		...overrides
	} as PersonDetail;
}

function lifeEvent(overrides: Partial<LifeEvent>): LifeEvent {
	return { id: 'e', owner_type: 'person', owner_id: PERSON_ID, fact_type: 'person_residence', is_negated: false, version: 1, ...overrides };
}

const service = lifeEvent({
	id: 'svc',
	fact_type: 'person_generic_event',
	type_detail: 'Military service',
	date: { raw: 'BET 1862 AND 1865', qualifier: 'bet', year: 1862, year2: 1865 },
	place: 'New Orleans, Louisiana',
	place_latitude: 'N29.9511',
	place_longitude: 'W90.0715'
});
const confirmation = lifeEvent({
	id: 'conf',
	fact_type: 'person_confirmation',
	place: 'Cape Town',
	place_resolved: { id: 'pl', latitude: 'S33.9249', longitude: 'E18.4241' }
});
const naturalization = lifeEvent({
	id: 'nat',
	fact_type: 'person_naturalization',
	date: { raw: 'OCT 1868', year: 1868, month: 10 },
	place: 'Lowell Police Court'
});
const negatedEmigration = lifeEvent({
	id: 'neg',
	fact_type: 'person_emigration',
	is_negated: true,
	place: 'Cobh',
	place_latitude: 'N51.85',
	place_longitude: 'W8.29'
});

function markers() {
	return [...document.querySelectorAll<SVGGElement>('.marker')];
}

function rows(name: string) {
	return within(screen.getByRole('list', { name }))
		.getAllByRole('listitem')
		.map((item) => item.textContent?.replace(/\s+/g, ' ').trim());
}

describe('PersonPlaces', () => {
	beforeEach(() => {
		atlas.fail = false;
	});

	it("draws one named, focusable marker for each event with coordinates, the person's own pair or its place's", async () => {
		render(PersonPlaces, { person: person(), lifeEvents: [confirmation, service, naturalization, negatedEmigration] });

		await waitFor(() => expect(markers()).toHaveLength(4));
		expect(markers().map((m) => m.getAttribute('aria-label'))).toEqual([
			'1. Birth, ABT 1838, Skibbereen, County Cork',
			'2. Event (Military service), BET 1862 AND 1865, New Orleans, Louisiana',
			'3. Death, 14 MAR 1901, Lowell, Massachusetts',
			'4. Confirmation, no date, Cape Town'
		]);
		expect(markers().map((m) => m.textContent)).toEqual([
			'1. Birth, ABT 1838, Skibbereen, County Cork1',
			'2. Event (Military service), BET 1862 AND 1865, New Orleans, Louisiana2',
			'3. Death, 14 MAR 1901, Lowell, Massachusetts3',
			'4. Confirmation, no date, Cape Town4'
		]);
		expect(markers().every((m) => m.getAttribute('tabindex') === '0')).toBe(true);
		expect(screen.getAllByRole('img', { name: /^\d\. / })).toHaveLength(4);
	});

	it('lists the mapped events with the same numbers in date order, undated last', () => {
		render(PersonPlaces, { person: person(), lifeEvents: [confirmation, service, naturalization] });

		expect(rows('Mapped places')).toEqual([
			'1 1. Birth · ABT 1838 · Skibbereen, County Cork',
			'2 2. Event · Military service · BET 1862 AND 1865 · New Orleans, Louisiana',
			'3 3. Death · 14 MAR 1901 · Lowell, Massachusetts',
			'4 4. Confirmation · no date · Cape Town'
		]);
	});

	it('puts co-located events on one marker that names each of them', async () => {
		const burial = lifeEvent({
			id: 'burial',
			fact_type: 'person_burial',
			date: { raw: '18 MAR 1901', year: 1901, month: 3, day: 18 },
			place: 'Lowell, Massachusetts',
			place_latitude: 'N42.6334',
			place_longitude: 'W71.3162'
		});
		render(PersonPlaces, { person: person({ birth_place: undefined }), lifeEvents: [burial] });

		await waitFor(() => expect(markers()).toHaveLength(1));
		expect(markers()[0].getAttribute('aria-label')).toBe(
			'1. Death, 14 MAR 1901, Lowell, Massachusetts; 2. Burial, 18 MAR 1901, Lowell, Massachusetts'
		);
		expect(markers()[0].querySelector('text')?.textContent).toBe('1, 2');
	});

	it('lists an event whose place has no coordinates as not mapped, beside the map', async () => {
		render(PersonPlaces, { person: person(), lifeEvents: [naturalization] });

		expect(rows('Not mapped')).toEqual(['Naturalization · OCT 1868 · Lowell Police Court (no coordinates)']);
		expect(screen.getByRole('heading', { name: 'Not mapped' })).toBeTruthy();
		await waitFor(() => expect(markers()).toHaveLength(2));
	});

	it('shows only the not-mapped list when no event has coordinates', () => {
		const unmapped = person({
			birth_place_latitude: null,
			birth_place_longitude: null,
			death_place_latitude: null,
			death_place_longitude: null
		});
		render(PersonPlaces, { person: unmapped, lifeEvents: [naturalization] });

		expect(screen.getByRole('heading', { name: 'Places' })).toBeTruthy();
		expect(rows('Not mapped')).toHaveLength(3);
		expect(screen.queryByTestId('person-places-map')).toBeNull();
		expect(screen.queryByRole('list', { name: 'Mapped places' })).toBeNull();
	});

	it('shows no section when no event has a place', () => {
		const noPlaces = person({ birth_place: undefined, death_place: undefined });
		render(PersonPlaces, {
			person: noPlaces,
			lifeEvents: [lifeEvent({ id: 'r', date: { raw: '1880', year: 1880 } }), negatedEmigration]
		});

		expect(screen.queryByRole('heading', { name: 'Places' })).toBeNull();
		expect(document.querySelector('.info-section')).toBeNull();
	});

	it('draws the bundled world outline under the markers', async () => {
		render(PersonPlaces, { person: person(), lifeEvents: [] });

		await waitFor(() => expect(document.querySelectorAll('.country').length).toBeGreaterThan(100));
		expect(screen.queryByText(/world outline could not be loaded/)).toBeNull();
	});

	it('draws the outline once, on the map now shown, when the map is redrawn before it arrives (#1954)', async () => {
		const { rerender } = render(PersonPlaces, { person: person(), lifeEvents: [] });
		// The first map's outline is still loading when the events change and the map is drawn again.
		await rerender({ person: person(), lifeEvents: [service] });

		await waitFor(() => expect(document.querySelectorAll('.country').length).toBeGreaterThan(100));
		const maps = document.querySelectorAll('[data-testid="person-places-map"] svg');
		expect(maps).toHaveLength(1);
		expect(maps[0].querySelectorAll('.country')).toHaveLength(document.querySelectorAll('.country').length);
		expect(markers()).toHaveLength(3);
	});

	it('keeps the markers and says so when the world outline fails to load', async () => {
		atlas.fail = true;
		render(PersonPlaces, { person: person(), lifeEvents: [] });

		expect(await screen.findByText(/world outline could not be loaded/)).toBeTruthy();
		expect(markers()).toHaveLength(2);
	});
});
