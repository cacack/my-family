import { describe, it, expect } from 'vitest';
import type { GenDate } from '#lib/api/client.js';
import { ageInYears, vitals } from './vitals';

const born: GenDate = { year: 1840, month: 6, day: 10 };
const died: GenDate = { year: 1912, month: 6, day: 10 };

describe('ageInYears', () => {
	it.each<[string, GenDate | undefined, GenDate | undefined, string]>([
		['exact with two full dates', born, died, '72 years'],
		['one less the day before the birthday', born, { ...died, day: 9 }, '71 years'],
		['exact when qualified exact', { ...born, qualifier: 'exact' }, died, '72 years'],
		['about with years alone', { year: 1840 }, { year: 1912 }, 'about 72 years'],
		['about when one date lacks a day', born, { year: 1912, month: 7 }, 'about 72 years'],
		['singular', { year: 1840 }, { year: 1841 }, 'about 1 year'],
		['an infant', { year: 1840 }, { year: 1840 }, 'under 1 year'],
		['none for an infant by an estimated date', { year: 1840, qualifier: 'abt' }, { year: 1840 }, ''],
		['none for an infant by a converted year', { year: 1849, month: 1, day: 1 }, { year: 5610, calendar: 'DHEBREW', gregorian_year: 1849 }, ''],
		['none with no birth', undefined, died, ''],
		['none with no end', born, undefined, ''],
		['none with no year', { raw: 'in Cork' }, died, ''],
		['none when the end is before the birth', died, born, ''],
		['none for a calendar with no conversion', { year: 5610, calendar: 'DHEBREW' }, died, ''],
		['no year 0 from BC to AD', { year: -63, month: 9, day: 23 }, { year: 14, month: 8, day: 19 }, '75 years']
	])('%s', (_, birth, end, expected) => {
		expect(ageInYears(birth, end)).toBe(expected);
	});

	it.each(['abt', 'est', 'cal', 'int'] as const)('is approximate from a date qualified %s', (qualifier) => {
		expect(ageInYears({ ...born, qualifier }, died)).toBe('about 72 years');
		expect(ageInYears(born, { ...died, qualifier })).toBe('about 72 years');
	});

	it.each(['bef', 'aft', 'bet', 'from', 'to'] as const)('is not stated from a date qualified %s', (qualifier) => {
		expect(ageInYears({ ...born, qualifier }, died)).toBe('');
		expect(ageInYears(born, { ...died, qualifier })).toBe('');
	});
});

describe('vitals', () => {
	const today = new Date(2026, 11, 23);

	it('gives the years and the age at death', () => {
		expect(vitals({ birth_date: born, death_date: died }, today)).toBe('1840–1912 (72 years)');
	});

	it('gives a living person their age today', () => {
		const birth_date = { year: 1980, month: 12, day: 24 };
		expect(vitals({ birth_date, living: true }, today)).toBe('b. 1980 (45 years)');
		expect(vitals({ birth_date: { year: 1980 }, living: true }, today)).toBe('b. 1980 (about 46 years)');
	});

	it('gives no age to someone who died on an unknown date', () => {
		expect(vitals({ birth_date: born, living: false }, today)).toBe('b. 1840');
		expect(vitals({ birth_date: born, death_date: { raw: 'in infancy' } }, today)).toBe('b. 1840');
	});

	it('gives what is known', () => {
		expect(vitals({ death_date: died }, today)).toBe('d. 1912');
		expect(vitals({ living: true }, today)).toBe('');
	});
});
