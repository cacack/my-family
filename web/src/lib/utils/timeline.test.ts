import { describe, it, expect } from 'vitest';
import type { FamilyDetail, GenDate, LifeEvent } from '#lib/api/client.js';
import { ageAt, ageText, buildTimeline, historicalEntries, historicalYears, isApproximate, timelineEntries, type TimelineEntry } from './timeline';

const PERSON_ID = 'p';

function lifeEvent(overrides: Partial<LifeEvent>): LifeEvent {
	return { id: 'e', owner_type: 'person', owner_id: PERSON_ID, fact_type: 'person_residence', is_negated: false, version: 1, ...overrides };
}

function entry(key: string, date: GenDate | undefined, rank = 1): TimelineEntry {
	return { key, isRecord: false, isBirth: false, label: key, date, rank };
}

describe('timeline', () => {
	describe('timelineEntries', () => {
		const person = {
			id: PERSON_ID,
			birth_date: { raw: '1850', year: 1850 },
			birth_place: 'Skibbereen',
			death_date: { raw: '1901', year: 1901 }
		};

		it('holds birth, life events, marriages and death, leaving out negated rows and record detail rows', () => {
			const family = {
				id: 'f1',
				partner1_id: PERSON_ID,
				partner2_id: 's',
				partner2: { id: 's', given_name: 'Mary', surname: 'Flynn' },
				marriage_date: { raw: '1874', year: 1874 },
				marriage_place: 'Lowell'
			} as FamilyDetail;
			const entries = timelineEntries(
				person,
				[
					lifeEvent({ id: 'res', type_detail: 'Boarding' }),
					lifeEvent({ id: 'no-death', fact_type: 'person_death', is_negated: true }),
					lifeEvent({ id: 'detail', fact_type: 'person_death', holds_record_detail: true })
				],
				[family]
			);
			expect(entries.map((e) => [e.key, e.label, e.detail])).toEqual([
				['birth', 'Birth', undefined],
				['res', 'Residence', 'Boarding'],
				['marriage-f1', 'Marriage', 'to Mary Flynn'],
				['death', 'Death', undefined]
			]);
		});

		it('leaves out a birth, death or marriage with no date and no place', () => {
			const entries = timelineEntries({ id: PERSON_ID }, [], [{ id: 'f1' } as FamilyDetail]);
			expect(entries).toEqual([]);
		});

		it('marks the record birth and death, and labels a competing birth or death life event as an alternate', () => {
			const entries = timelineEntries(
				person,
				[
					lifeEvent({ id: 'alt-birth', fact_type: 'person_birth', date: { year: 1852 } }),
					lifeEvent({ id: 'alt-death', fact_type: 'person_death', date: { year: 1902 } })
				],
				[]
			);
			expect(entries.map((e) => [e.key, e.label, e.isRecord, e.isBirth])).toEqual([
				['birth', 'Birth', true, true],
				['alt-birth', 'Birth (alternate)', false, true],
				['alt-death', 'Death (alternate)', false, false],
				['death', 'Death', true, false]
			]);
		});

		it('names the other partner when the person is partner 2', () => {
			const family = {
				id: 'f1',
				partner1_id: 's',
				partner1: { id: 's', given_name: 'Mary', surname: 'Flynn' },
				partner2_id: PERSON_ID,
				marriage_place: 'Lowell'
			} as FamilyDetail;
			expect(timelineEntries({ id: PERSON_ID }, [], [family])[0].detail).toBe('to Mary Flynn');
		});
	});

	describe('buildTimeline', () => {
		it('orders by year, month and day, a date missing its month first, and puts entries with no year in undated', () => {
			const { dated, undated } = buildTimeline([
				entry('death', { year: 1901 }, 2),
				entry('march', { year: 1874, month: 3 }),
				entry('phrase', { raw: 'in his youth' }),
				entry('year', { year: 1874 }),
				entry('day', { year: 1874, month: 3, day: 2 }),
				entry('none', undefined)
			]);
			expect(dated.map((e) => e.key)).toEqual(['year', 'march', 'day', 'death']);
			expect(undated.map((e) => e.key)).toEqual(['phrase', 'none']);
		});

		it('orders a date in another calendar by its Gregorian equivalent and leaves one without it undated', () => {
			const { dated, undated } = buildTimeline([
				entry('1851', { year: 1851 }),
				entry('hebrew', { year: 5610, calendar: 'DHEBREW', gregorian_year: 1849 }),
				entry('french', { year: 2, month: 1, day: 1, calendar: 'DFRENCH R', gregorian_year: 1793, gregorian_month: 9, gregorian_day: 22 }),
				entry('julian', { year: 1700, month: 2, day: 20, calendar: 'DJULIAN', gregorian_year: 1700, gregorian_month: 3, gregorian_day: 3 }),
				entry('1700-feb-25', { year: 1700, month: 2, day: 25 }),
				entry('1848', { year: 1848 }),
				entry('unconverted', { year: 5610, calendar: 'DHEBREW' }),
				entry('julian-unconverted', { year: 1750, calendar: 'DJULIAN' })
			]);
			expect(dated.map((e) => e.key)).toEqual(['1700-feb-25', 'julian', 'julian-unconverted', 'french', '1848', 'hebrew', '1851']);
			expect(undated.map((e) => e.key)).toEqual(['unconverted']);
		});

		it('keeps birth first and events after a death last on the same date', () => {
			const { dated } = buildTimeline([
				entry('burial', { year: 1901 }, 3),
				entry('death', { year: 1901 }, 2),
				entry('census', { year: 1901 }, 1)
			]);
			expect(dated.map((e) => e.key)).toEqual(['census', 'death', 'burial']);
		});

		it('ranks a burial after the death', () => {
			const entries = timelineEntries(
				{ id: PERSON_ID, death_date: { year: 1901 } },
				[lifeEvent({ id: 'burial', fact_type: 'person_burial', date: { year: 1901 } })],
				[]
			);
			expect(buildTimeline(entries).dated.map((e) => e.key)).toEqual(['death', 'burial']);
		});
	});

	describe('ages', () => {
		it.each([
			['whole years by year alone', { year: 1850 }, { year: 1874 }, 24],
			['one less before the birthday', { year: 1850, month: 6, day: 10 }, { year: 1874, month: 6, day: 9 }, 23],
			['the full count on the birthday', { year: 1850, month: 6, day: 10 }, { year: 1874, month: 6, day: 10 }, 24],
			['zero in the birth year', { year: 1850 }, { year: 1850 }, 0],
			['no year 0 from BC to AD', { year: -63, month: 9, day: 23 }, { year: 14, month: 8, day: 19 }, 75],
			['none with no birth year', { raw: 'in Cork' }, { year: 1874 }, undefined],
			['none with no birth', undefined, { year: 1874 }, undefined],
			['none before the birth year', { year: 1850 }, { year: 1849 }, undefined],
			['none, never negative, before the birthday in the birth year', { year: 1850, month: 6 }, { year: 1850, month: 2 }, undefined],
			['Gregorian years on a Hebrew date (#1946)', { year: 1820 }, { year: 5610, calendar: 'DHEBREW', gregorian_year: 1849 }, 29],
			['none on a Hebrew date with no Gregorian equivalent', { year: 1850 }, { year: 5610, calendar: 'DHEBREW' }, undefined],
			['from a French Republican birth', { year: 8, calendar: 'DFRENCH R', gregorian_year: 1799 }, { year: 1874 }, 75],
			['native years on a Julian date with no Gregorian equivalent', { year: 1700, calendar: 'DJULIAN' }, { year: 1724 }, 24],
			['the Gregorian birthday on a Julian date', { year: 1700, month: 2, day: 20, calendar: 'DJULIAN', gregorian_year: 1700, gregorian_month: 3, gregorian_day: 3 }, { year: 1724, month: 3, day: 1 }, 23]
		] as const)('%s', (_, birth, date, age) => {
			expect(ageAt(birth as GenDate | undefined, date as GenDate)).toBe(age);
		});

		it('says "about" when either date is not exact', () => {
			expect(ageText({ year: 1850 }, { year: 1874 })).toBe('age 24');
			expect(ageText({ year: 1850, qualifier: 'abt' }, { year: 1874 })).toBe('age about 24');
			expect(ageText({ year: 1850 }, { year: 1874, qualifier: 'bef' })).toBe('age about 24');
			expect(ageText(undefined, { year: 1874 })).toBe('');
		});

		it('marks every qualifier but exact as approximate', () => {
			expect(isApproximate({ year: 1850, qualifier: 'exact' })).toBe(false);
			expect(isApproximate({ year: 1850 })).toBe(false);
			for (const qualifier of ['abt', 'cal', 'est', 'bef', 'aft', 'bet', 'from', 'to', 'int'] as const) {
				expect(isApproximate({ year: 1850, qualifier })).toBe(true);
			}
		});
	});

	describe('historical events (#1032)', () => {
		const war = {
			id: 'wikidata:Q8676',
			origin: 'bundled' as const,
			name: 'American Civil War',
			start_year: 1861,
			end_year: 1865,
			category: 'war' as const,
			source_url: 'https://www.wikidata.org/wiki/Q8676'
		};

		it('dates each by its start year and names its category', () => {
			const [e] = historicalEntries([war]);
			expect(e).toMatchObject({ key: 'historical-wikidata:Q8676', label: 'American Civil War', detail: 'War', date: { year: 1861 }, historical: war });
			expect(historicalYears(war)).toBe('1861–1865');
			expect(historicalYears({ ...war, end_year: undefined })).toBe('1861');
		});

		it("follows the person's own events of the same year, whatever their month", () => {
			const { dated } = buildTimeline([
				...historicalEntries([war]),
				entry('birth', { year: 1861, month: 12, day: 31 }, 0),
				entry('census', { year: 1861 }),
				entry('later', { year: 1862 })
			]);
			expect(dated.map((e) => e.key)).toEqual(['census', 'birth', 'historical-wikidata:Q8676', 'later']);
		});
	});
});
