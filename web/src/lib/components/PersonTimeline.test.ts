import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import PersonTimeline from './PersonTimeline.svelte';
import * as apiModule from '#lib/api/client.js';
import type { FamilyDetail, HistoricalEvent, LifeEvent, PersonDetail, PersonHistoricalEvents } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { getFamily: vi.fn(), getPersonHistoricalEvents: vi.fn(), setBundledHistoricalEventHidden: vi.fn() } };
});

const PERSON_ID = 'p1';
const api = vi.mocked(apiModule.api);

function person(overrides: Partial<PersonDetail> = {}): PersonDetail {
	return {
		id: PERSON_ID,
		given_name: 'Patrick',
		surname: 'Clancy',
		birth_date: { raw: '12 MAY 1850', year: 1850, month: 5, day: 12 },
		birth_place: 'Skibbereen, County Cork',
		death_date: { raw: '14 MAR 1901', year: 1901, month: 3, day: 14 },
		death_place: 'Lowell, Massachusetts',
		families_as_partner: [{ id: 'fam1', partner1_name: 'Patrick Clancy', partner2_name: 'Mary Flynn' }],
		version: 1,
		...overrides
	} as PersonDetail;
}

function lifeEvent(overrides: Partial<LifeEvent>): LifeEvent {
	return { id: 'e', owner_type: 'person', owner_id: PERSON_ID, fact_type: 'person_residence', is_negated: false, version: 1, ...overrides };
}

const family = {
	id: 'fam1',
	partner1_id: PERSON_ID,
	partner2_id: 'mary',
	partner2: { id: 'mary', given_name: 'Mary', surname: 'Flynn' },
	marriage_date: { raw: '22 NOV 1874', year: 1874, month: 11, day: 22 },
	marriage_place: "St. Patrick's, Lowell"
} as FamilyDetail;

const emigration = lifeEvent({
	id: 'emig',
	fact_type: 'person_emigration',
	date: { raw: 'ABT 1868', qualifier: 'abt', year: 1868 },
	place: 'Queenstown'
});
const census = lifeEvent({ id: 'census', fact_type: 'person_census', date: { raw: '1880', year: 1880 }, place: 'Lowell' });
const undatedEvent = lifeEvent({ id: 'conf', fact_type: 'person_confirmation', place: 'Skibbereen church' });
const noBirth = lifeEvent({ id: 'no-birth', fact_type: 'person_birth', is_negated: true, date: { raw: '1849', year: 1849 } });
const noBaptism = lifeEvent({ id: 'no-bapt', fact_type: 'person_baptism', is_negated: true });

function timelineItems() {
	return within(screen.getByRole('list', { name: 'Life timeline' })).getAllByRole('listitem');
}

describe('PersonTimeline', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		localStorage.clear();
		auth.phase = 'open';
		api.getFamily.mockResolvedValue(family);
		api.getPersonHistoricalEvents.mockResolvedValue({ items: [], total: 0, lifetime: { from_year: 1850, to_year: 1901 } });
	});

	it("lists birth, life events, marriage and death in date order with type, date, place and the person's age", async () => {
		render(PersonTimeline, { person: person(), lifeEvents: [census, emigration] });

		await waitFor(() => expect(timelineItems()).toHaveLength(5));
		const rows = timelineItems().map((item) => item.textContent?.replace(/\s+/g, ' ').trim());
		expect(rows).toEqual([
			'Birth 12 MAY 1850 Skibbereen, County Cork',
			'Emigration ABT 1868 approximate age about 18 Queenstown',
			"Marriage · to Mary Flynn 22 NOV 1874 age 24 St. Patrick's, Lowell",
			'Census 1880 age 30 Lowell',
			'Death 14 MAR 1901 age 50 Lowell, Massachusetts'
		]);
		expect(api.getFamily).toHaveBeenCalledWith('fam1');
	});

	it('places and ages Hebrew and French Republican dates by their Gregorian equivalent (#1946)', async () => {
		const hebrew = lifeEvent({
			id: 'heb',
			fact_type: 'person_residence',
			date: { raw: '@#DHEBREW@ 5630', calendar: 'DHEBREW', year: 5630, gregorian_year: 1869 },
			place: 'Cork'
		});
		const french = lifeEvent({
			id: 'fr',
			fact_type: 'person_naturalization',
			date: { raw: '@#DFRENCH R@ 1 VEND 0086', calendar: 'DFRENCH R', year: 86, month: 1, day: 1, gregorian_year: 1877, gregorian_month: 9, gregorian_day: 23 }
		});
		render(PersonTimeline, { person: person(), lifeEvents: [french, census, hebrew, emigration] });

		await waitFor(() => expect(timelineItems()).toHaveLength(7));
		const rows = timelineItems().map((item) => item.textContent?.replace(/\s+/g, ' ').trim());
		expect(rows[2]).toMatch(/^Residence .*age 19 Cork$/);
		expect(rows[4]).toMatch(/^Naturalization .*age 27$/);
		expect(rows.map((row) => row?.split(' ')[0])).toEqual(['Birth', 'Emigration', 'Residence', 'Marriage', 'Naturalization', 'Census', 'Death']);
		expect(screen.queryByRole('list', { name: 'Undated' })).toBeNull();
	});

	it('marks a date that is not exact in text', async () => {
		const service = lifeEvent({ id: 'svc', fact_type: 'person_generic_event', date: { raw: 'BET 1862 AND 1865', qualifier: 'bet', year: 1862, year2: 1865 } });
		const estimated = lifeEvent({ id: 'est', fact_type: 'person_census', date: { raw: 'EST 1870', qualifier: 'est', year: 1870 } });
		const before = lifeEvent({ id: 'bef', fact_type: 'person_naturalization', date: { raw: 'BEF 1890', qualifier: 'bef', year: 1890 } });
		render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [service, estimated, before] });

		const row = (text: string) => screen.getByText(text).closest('li')!;
		for (const text of ['BET 1862 AND 1865', 'EST 1870', 'BEF 1890']) {
			expect(within(row(text)).getByText('approximate')).toBeDefined();
		}
		expect(within(row('12 MAY 1850')).queryByText('approximate')).toBeNull();
	});

	it('lists an event with no date under Undated, not on the timeline, and leaves negated events out of both', async () => {
		render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [undatedEvent, noBirth, noBaptism, census] });

		const undated = screen.getByRole('list', { name: 'Undated' });
		expect(within(undated).getAllByRole('listitem').map((li) => li.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
			'Confirmation · Skibbereen church'
		]);
		expect(within(screen.getByRole('list', { name: 'Life timeline' })).queryByText('Confirmation')).toBeNull();
		expect(timelineItems()).toHaveLength(3);
		expect(screen.queryByText(/^No /)).toBeNull();
		expect(screen.queryByText('1849')).toBeNull();
	});

	it('shows no age when the birth year is unknown', async () => {
		render(PersonTimeline, {
			person: person({ birth_date: undefined, families_as_partner: [] }),
			lifeEvents: [census]
		});
		expect(timelineItems()).toHaveLength(2);
		expect(screen.queryByText(/^age /)).toBeNull();
	});

	it('shows no age for an event before the birth year, and never a negative one', async () => {
		const early = lifeEvent({ id: 'early', fact_type: 'person_residence', date: { raw: '1845', year: 1845 } });
		const sameYearBefore = lifeEvent({ id: 'jan', fact_type: 'person_residence', date: { raw: 'JAN 1850', year: 1850, month: 1 } });
		render(PersonTimeline, { person: person({ death_date: undefined, death_place: undefined, families_as_partner: [] }), lifeEvents: [early, sameYearBefore] });

		expect(timelineItems()).toHaveLength(3);
		expect(screen.queryByText(/^age /)).toBeNull();
		expect(screen.queryByText(/-\d/)).toBeNull();
	});

	it('is an ordered list with one item per dated event', async () => {
		render(PersonTimeline, { person: person(), lifeEvents: [census, undatedEvent] });

		const list = screen.getByRole('list', { name: 'Life timeline' });
		expect(list.tagName).toBe('OL');
		await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(4));
	});

	it('leaves out a family that fails to load and keeps the rest', async () => {
		vi.spyOn(console, 'error').mockImplementation(() => {});
		api.getFamily.mockRejectedValue(new Error('gone'));
		render(PersonTimeline, { person: person(), lifeEvents: [] });

		await waitFor(() => expect(api.getFamily).toHaveBeenCalled());
		expect(timelineItems()).toHaveLength(2);
		expect(screen.queryByText('Marriage')).toBeNull();
		expect(await screen.findByText(/Some marriages could not be loaded/)).toBeDefined();
	});

	it('keeps the marriage in place while the same person is read again', async () => {
		const { rerender } = render(PersonTimeline, { person: person(), lifeEvents: [] });
		await screen.findByText("St. Patrick's, Lowell");

		api.getFamily.mockImplementationOnce(() => new Promise(() => {}));
		await rerender({ person: person({ version: 2 }), lifeEvents: [] });
		expect(api.getFamily).toHaveBeenCalledTimes(2);
		expect(screen.getByText("St. Patrick's, Lowell")).toBeDefined();
	});

	it('shows no age at a competing birth', async () => {
		const altBirth = lifeEvent({ id: 'alt-birth', fact_type: 'person_birth', date: { raw: '1852', year: 1852 } });
		render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [altBirth] });

		const rows = timelineItems().map((item) => item.textContent?.replace(/\s+/g, ' ').trim());
		expect(rows[1]).toBe('Birth (alternate) 1852');
	});

	it("never shows an earlier person's marriages after the person changes", async () => {
		let resolveFirst!: (family: FamilyDetail) => void;
		api.getFamily.mockImplementationOnce(() => new Promise((resolve) => (resolveFirst = resolve)));
		const { rerender } = render(PersonTimeline, { person: person(), lifeEvents: [] });
		api.getFamily.mockResolvedValue({ ...family, id: 'fam2', marriage_place: 'Boston' });
		await rerender({ person: person({ id: 'p2', families_as_partner: [{ id: 'fam2' }] }), lifeEvents: [] });
		await screen.findByText('Boston');

		resolveFirst(family);
		await new Promise((resolve) => setTimeout(resolve, 0));
		expect(screen.queryByText("St. Patrick's, Lowell")).toBeNull();
	});

	it('says so when there is nothing to place', () => {
		render(PersonTimeline, {
			person: person({ birth_date: undefined, birth_place: undefined, death_date: undefined, death_place: undefined, families_as_partner: [] }),
			lifeEvents: []
		});
		expect(screen.getByText('No dated events yet.')).toBeDefined();
		expect(screen.queryByRole('list')).toBeNull();
	});

	describe('historical context (#1032)', () => {
		const civilWar: HistoricalEvent = {
			id: 'wikidata:Q8676',
			origin: 'bundled',
			name: 'American Civil War',
			start_year: 1861,
			end_year: 1865,
			category: 'war',
			source_url: 'https://www.wikidata.org/wiki/Q8676',
			countries: ['United States of America', 'Confederate States of America']
		};
		const fire: HistoricalEvent = {
			id: 'wikidata:Q70520',
			origin: 'bundled',
			name: 'Great Chicago Fire',
			start_year: 1880,
			category: 'disaster',
			source_url: 'https://www.wikidata.org/wiki/Q70520'
		};
		const toggle = () => screen.getByRole('checkbox', { name: 'Historical context' });

		it('shows historical events in year order among the person’s own, marked and linked to their source', async () => {
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar, fire], total: 2, lifetime: { from_year: 1850, to_year: 1901 } });
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [census] });

			await waitFor(() => expect(timelineItems()).toHaveLength(5));
			expect(api.getPersonHistoricalEvents).toHaveBeenCalledWith(PERSON_ID);
			expect((toggle() as HTMLInputElement).checked).toBe(true);
			const rows = timelineItems().map((item) => item.textContent?.replace(/\s+/g, ' ').trim());
			expect(rows).toEqual([
				'Birth 12 MAY 1850 Skibbereen, County Cork',
				'Historical American Civil War · War · United States of America, Confederate States of America 1861–1865 age about 11 Hide',
				'Census 1880 age 30 Lowell',
				'Historical Great Chicago Fire · Disaster · Worldwide 1880 age about 30 Hide',
				'Death 14 MAR 1901 age 50 Lowell, Massachusetts'
			]);
			const link = screen.getByRole('link', { name: 'American Civil War' });
			expect(link.getAttribute('href')).toBe('https://www.wikidata.org/wiki/Q8676');
			expect(link.closest('li')?.classList.contains('historical')).toBe(true);
			expect(screen.getByText('Census').closest('li')?.classList.contains('historical')).toBe(false);
		});

		it('links an event entered for the tree to the Historical events page (#1893)', async () => {
			const mill: HistoricalEvent = {
				id: '7f1c2a9e-0000-4000-8000-000000000001',
				origin: 'user',
				name: 'Mill fire',
				start_year: 1889,
				category: 'disaster',
				countries: ['USA'],
				version: 1
			};
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [mill], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });

			const link = await screen.findByRole('link', { name: 'Mill fire' });
			expect(link.getAttribute('href')).toBe('/historical-events');
			expect(link.closest('li')?.textContent).toContain('Historical');
		});

		it('labels an event of the Other category (#2101)', async () => {
			const strike: HistoricalEvent = {
				id: '7f1c2a9e-0000-4000-8000-000000000002',
				origin: 'user',
				name: 'Mill strike',
				start_year: 1911,
				category: 'other',
				countries: ['USA'],
				version: 1
			};
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [strike], total: 1, lifetime: { from_year: 1850, to_year: 1920 } });
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });

			const link = await screen.findByRole('link', { name: 'Mill strike' });
			expect(link.closest('li')?.textContent?.replace(/\s+/g, ' ')).toContain('Mill strike · Other · USA');
		});

		it('hides them when turned off and remembers the choice', async () => {
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
			const { unmount } = render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
			await screen.findByText('American Civil War');

			await fireEvent.click(toggle());
			expect(screen.queryByText('American Civil War')).toBeNull();
			expect(timelineItems()).toHaveLength(2);
			unmount();

			api.getPersonHistoricalEvents.mockClear();
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
			expect((toggle() as HTMLInputElement).checked).toBe(false);
			await new Promise((resolve) => setTimeout(resolve, 0));
			expect(api.getPersonHistoricalEvents).not.toHaveBeenCalled();
			expect(screen.queryByText('American Civil War')).toBeNull();

			await fireEvent.click(toggle());
			expect(await screen.findByText('American Civil War')).toBeDefined();
			expect(localStorage.getItem('timeline-historical-context')).toBe('on');
		});

		it('links the section to the Historical events page', () => {
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
			expect(screen.getByRole('link', { name: 'Manage historical events' }).getAttribute('href')).toBe('/historical-events');
		});

		describe('hiding a bundled event (#2103)', () => {
			const mill: HistoricalEvent = {
				id: '7f1c2a9e-0000-4000-8000-000000000001',
				origin: 'user',
				name: 'Mill fire',
				start_year: 1889,
				category: 'disaster',
				version: 1
			};

			it('hides it for the tree, takes it off the timeline at once and offers to show it again', async () => {
				api.getPersonHistoricalEvents
					.mockResolvedValueOnce({ items: [civilWar, fire], total: 2, lifetime: { from_year: 1850, to_year: 1901 } })
					.mockResolvedValue({ items: [fire], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
				api.setBundledHistoricalEventHidden.mockResolvedValue(undefined);
				render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' }));

				expect(api.setBundledHistoricalEventHidden).toHaveBeenCalledWith('wikidata:Q8676', true);
				await waitFor(() => expect(screen.queryByText('American Civil War', { selector: 'a' })).toBeNull());
				expect(screen.getByRole('link', { name: 'Great Chicago Fire' })).toBeDefined();
				const notice = screen.getByRole('status');
				expect(notice.textContent?.replace(/\s+/g, ' ').trim()).toBe(
					'American Civil War is hidden for the whole tree. Show again Manage hidden events'
				);
				expect(within(notice).getByRole('link', { name: 'Manage hidden events' }).getAttribute('href')).toBe(
					'/historical-events'
				);
				expect(document.activeElement).toBe(notice);
			});

			it('shows it again from the confirmation and reads the timeline afresh', async () => {
				const lifetime = { from_year: 1850, to_year: 1901 };
				api.getPersonHistoricalEvents
					.mockResolvedValueOnce({ items: [civilWar], total: 1, lifetime })
					// The read after the hide no longer lists it, so only a fresh read can bring it back.
					.mockResolvedValueOnce({ items: [], total: 0, lifetime })
					.mockResolvedValue({ items: [civilWar], total: 1, lifetime });
				api.setBundledHistoricalEventHidden.mockResolvedValue(undefined);
				render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' }));
				await waitFor(() => expect(api.getPersonHistoricalEvents).toHaveBeenCalledTimes(2));
				await fireEvent.click(await screen.findByRole('button', { name: 'Show again' }));

				expect(api.setBundledHistoricalEventHidden).toHaveBeenLastCalledWith('wikidata:Q8676', false);
				await waitFor(() => expect(screen.getByRole('link', { name: 'American Civil War' })).toBeDefined());
				const notice = screen.getByRole('status');
				expect(notice.textContent?.replace(/\s+/g, ' ').trim()).toBe('American Civil War is shown again.');
				expect(document.activeElement).toBe(notice);
			});

			it('drops a read that started before the hide, so it cannot bring the event back', async () => {
				const lifetime = { from_year: 1850, to_year: 1901 };
				let landStale: (r: PersonHistoricalEvents) => void = () => {};
				api.getPersonHistoricalEvents
					.mockResolvedValueOnce({ items: [civilWar], total: 1, lifetime })
					.mockReturnValueOnce(new Promise((r) => (landStale = r)))
					.mockResolvedValue({ items: [], total: 0, lifetime });
				api.setBundledHistoricalEventHidden.mockResolvedValue(undefined);
				const { rerender } = render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				// A read starts (a life event changed), then the hide lands before it does.
				await rerender({ person: person({ families_as_partner: [] }), lifeEvents: [census] });
				await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' }));
				await waitFor(() => expect(api.getPersonHistoricalEvents).toHaveBeenCalledTimes(3));
				landStale({ items: [civilWar], total: 1, lifetime });
				await new Promise((resolve) => setTimeout(resolve, 0));

				expect(screen.queryByRole('link', { name: 'American Civil War' })).toBeNull();
			});

			it('lets a later read show it again after someone else shows it', async () => {
				const lifetime = { from_year: 1850, to_year: 1901 };
				api.getPersonHistoricalEvents
					.mockResolvedValueOnce({ items: [civilWar], total: 1, lifetime })
					.mockResolvedValueOnce({ items: [], total: 0, lifetime })
					.mockResolvedValue({ items: [civilWar], total: 1, lifetime });
				api.setBundledHistoricalEventHidden.mockResolvedValue(undefined);
				const { rerender } = render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' }));
				await waitFor(() => expect(api.getPersonHistoricalEvents).toHaveBeenCalledTimes(2));
				// Shown again on the Historical events page; the next read lists it.
				await rerender({ person: person({ families_as_partner: [] }), lifeEvents: [census] });

				expect(await screen.findByRole('link', { name: 'American Civil War' })).toBeDefined();
				expect(screen.queryByText(/is hidden for the whole tree/)).toBeNull();
			});

			it('keeps the event and says so when the hide fails', async () => {
				api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
				api.setBundledHistoricalEventHidden.mockRejectedValue(new Error('Forbidden'));
				render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' }));

				expect((await screen.findByRole('alert')).textContent).toBe('Forbidden');
				expect(screen.getByRole('link', { name: 'American Civil War' })).toBeDefined();
				expect(screen.queryByText(/is hidden for the whole tree/)).toBeNull();
			});

			it('offers no hide for an event entered for the tree', async () => {
				api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar, mill], total: 2, lifetime: { from_year: 1850, to_year: 1901 } });
				render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('Mill fire');

				expect(screen.getByRole('button', { name: 'Hide American Civil War for the whole tree' })).toBeDefined();
				expect(screen.queryByRole('button', { name: 'Hide Mill fire for the whole tree' })).toBeNull();
			});

			it('offers no hide to a viewer', async () => {
				auth.phase = 'visitor';
				api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
				render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
				await screen.findByText('American Civil War');

				expect(screen.queryByRole('button', { name: /^Hide/ })).toBeNull();
			});
		});

		it('explains why a person with no birth year has none', async () => {
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [], total: 0, no_lifetime_reason: 'no_birth_year' });
			render(PersonTimeline, { person: person({ birth_date: undefined, families_as_partner: [] }), lifeEvents: [] });

			expect(await screen.findByText(/Historical events need a birth year/)).toBeDefined();
		});

		it('explains why a death before the birth shows none', async () => {
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [], total: 0, no_lifetime_reason: 'death_before_birth' });
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });

			expect(await screen.findByText(/death year is before the birth year/)).toBeDefined();
		});

		it('says so when they fail to load and keeps the person’s own events', async () => {
			vi.spyOn(console, 'error').mockImplementation(() => {});
			api.getPersonHistoricalEvents.mockRejectedValue(new Error('down'));
			render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });

			expect(await screen.findByText('Historical events could not be loaded.')).toBeDefined();
			expect(timelineItems()).toHaveLength(2);
		});

		it('drops earlier matches when a read after a change fails', async () => {
			vi.spyOn(console, 'error').mockImplementation(() => {});
			api.getPersonHistoricalEvents.mockResolvedValue({ items: [civilWar], total: 1, lifetime: { from_year: 1850, to_year: 1901 } });
			const { rerender } = render(PersonTimeline, { person: person({ families_as_partner: [] }), lifeEvents: [] });
			await screen.findByText('American Civil War');

			api.getPersonHistoricalEvents.mockRejectedValue(new Error('down'));
			await rerender({ person: person({ families_as_partner: [] }), lifeEvents: [census] });

			expect(await screen.findByText('Historical events could not be loaded.')).toBeDefined();
			expect(screen.queryByText('American Civil War')).toBeNull();
		});
	});
});
