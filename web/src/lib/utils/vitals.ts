/**
 * The years and age under a person's name (#1027), e.g. "1840–1912 (72 years)".
 */
import { lifespanYears, type GenDate, type Person } from '#lib/api/client.js';
import { ageAt, isApproximate } from './timeline';

/** Qualifiers that give only a bound or a span, too loose to state an age from. */
const NO_AGE_QUALIFIERS = new Set(['bef', 'aft', 'bet', 'from', 'to']);

const isFullDate = (date: GenDate) => date.month != null && date.day != null;

/** A year alone converted from another calendar, which spans two Gregorian years. */
const isConvertedYear = (date: GenDate) => date.gregorian_year != null && date.gregorian_month == null;

/**
 * The length of the life from `birth` to `end`: "72 years" when both dates are
 * exact to the day, "about 72 years" when either is not, and empty when they
 * cannot support an age.
 */
export function ageInYears(birth: GenDate | undefined, end: GenDate | undefined): string {
	if (!birth || !end) return '';
	if ([birth, end].some((date) => NO_AGE_QUALIFIERS.has(date.qualifier ?? ''))) return '';
	const age = ageAt(birth, end);
	if (age === undefined) return '';
	const estimated = isApproximate(birth) || isApproximate(end);
	if (age === 0) return estimated || isConvertedYear(birth) || isConvertedYear(end) ? '' : 'under 1 year';
	const years = `${age} ${age === 1 ? 'year' : 'years'}`;
	return estimated || !isFullDate(birth) || !isFullDate(end) ? `about ${years}` : years;
}

function asGenDate(day: Date): GenDate {
	return { year: day.getFullYear(), month: day.getMonth() + 1, day: day.getDate() };
}

/**
 * A person's years with their age at death or, for a living person, on
 * `today`. Someone with no death date who is not marked living has no age,
 * since when they died is unknown.
 */
export function vitals(
	person: Pick<Person, 'birth_date' | 'death_date' | 'living'>,
	today: Date = new Date()
): string {
	const end = person.death_date ?? (person.living ? asGenDate(today) : undefined);
	const age = ageInYears(person.birth_date, end);
	return [lifespanYears(person), age && `(${age})`].filter(Boolean).join(' ');
}
