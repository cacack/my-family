/**
 * One person's life in date order for the person page's timeline (#1031):
 * which events it holds, how they are ordered, and the person's age at each.
 */

import { formatPersonName, type FamilyDetail, type GenDate, type HistoricalEvent, type LifeEvent, type PersonDetail } from '#lib/api/client.js';
import { lifeEventLabel, listedLifeEvents } from './lifeEvents';

export interface TimelineEntry {
	key: string;
	/** The person record's own birth or death, rather than a life event or marriage. */
	isRecord: boolean;
	/** A birth, the person's own or a competing one: the person has no age at it. */
	isBirth: boolean;
	/** What happened ("Birth", "Residence", "Marriage"). */
	label: string;
	/** A second part of the label, such as the GEDCOM TYPE or the spouse. */
	detail?: string;
	date?: GenDate;
	place?: string;
	/** Birth sorts first and the events after a death last within the same date. */
	rank: number;
	/** Set on a historical event shown beside the person's own (#1032): what happened in the world, not to them. */
	historical?: HistoricalEvent;
}

export interface Timeline {
	/** Entries with a year, in date order. */
	dated: TimelineEntry[];
	/**
	 * Entries with no year to place them by, or a Hebrew or French Republican
	 * date the server could not convert to Gregorian, in the order given.
	 */
	undated: TimelineEntry[];
}

const BIRTH_RANK = 0;
const EVENT_RANK = 1;
const DEATH_RANK = 2;
const AFTER_DEATH_RANK = 3;
/** Events that follow a death, so a burial dated "1901" never reads before a death dated "1901". */
const AFTER_DEATH_TYPES = new Set(['person_burial', 'person_cremation', 'person_probate']);

function rankFor(factType: string): number {
	if (AFTER_DEATH_TYPES.has(factType)) return AFTER_DEATH_RANK;
	if (factType === 'person_death') return DEATH_RANK;
	if (factType === 'person_birth') return BIRTH_RANK;
	return EVENT_RANK;
}

interface GregorianDate {
	year: number;
	month?: number;
	day?: number;
}

/** Calendars whose own year, month and day stand in when the server sent no conversion; absent means Gregorian. */
const NATIVE_FALLBACK_CALENDARS = new Set(['DGREGORIAN', 'DJULIAN']);

/**
 * A date's Gregorian year, month and day to order and age by: the server's
 * conversion for one in another calendar (Julian, Hebrew, French Republican),
 * otherwise its own for a Gregorian date or a Julian one, whose years line up
 * closely enough. Undefined when there is no year, or a Hebrew or French
 * Republican date has no conversion.
 */
function gregorian(date: GenDate | undefined): GregorianDate | undefined {
	if (date?.gregorian_year != null) {
		return { year: date.gregorian_year, month: date.gregorian_month, day: date.gregorian_day };
	}
	if (date?.year == null || (date.calendar && !NATIVE_FALLBACK_CALENDARS.has(date.calendar))) return undefined;
	return { year: date.year, month: date.month, day: date.day };
}

/**
 * The entries of a person's timeline: the record birth and death, each life
 * event but negated ones and the rows holding the record's own detail, and the
 * marriage of each of the person's families. A record fact with no date and no
 * place is not an event anyone recorded, so it is left out. A birth or death
 * life event is competing evidence beside the record's (a second BIRT or DEAT
 * on import, or the other side of a merge), so it reads as an alternate.
 */
export function timelineEntries(
	person: Pick<PersonDetail, 'id' | 'birth_date' | 'birth_place' | 'death_date' | 'death_place'>,
	lifeEvents: LifeEvent[],
	families: FamilyDetail[]
): TimelineEntry[] {
	const entries: TimelineEntry[] = [];
	if (person.birth_date || person.birth_place) {
		entries.push({ key: 'birth', isRecord: true, isBirth: true, label: 'Birth', date: person.birth_date, place: person.birth_place, rank: BIRTH_RANK });
	}
	for (const event of listedLifeEvents(lifeEvents)) {
		if (event.is_negated) continue;
		const competing = event.fact_type === 'person_birth' || event.fact_type === 'person_death';
		entries.push({
			key: event.id,
			isRecord: false,
			isBirth: event.fact_type === 'person_birth',
			label: competing ? `${lifeEventLabel(event)} (alternate)` : lifeEventLabel(event),
			detail: event.type_detail,
			date: event.date,
			place: event.place,
			rank: rankFor(event.fact_type)
		});
	}
	for (const family of families) {
		if (!family.marriage_date && !family.marriage_place) continue;
		const spouse = family.partner1_id === person.id ? family.partner2 : family.partner1;
		entries.push({
			key: `marriage-${family.id}`,
			isRecord: false,
			isBirth: false,
			label: 'Marriage',
			detail: spouse ? `to ${formatPersonName(spouse)}` : undefined,
			date: family.marriage_date,
			place: family.marriage_place,
			rank: EVENT_RANK
		});
	}
	if (person.death_date || person.death_place) {
		entries.push({ key: 'death', isRecord: true, isBirth: false, label: 'Death', date: person.death_date, place: person.death_place, rank: DEATH_RANK });
	}
	return entries;
}

/** The label of each historical event category. */
export const HISTORICAL_CATEGORY_LABELS: Record<HistoricalEvent['category'], string> = {
	war: 'War',
	epidemic: 'Epidemic',
	famine: 'Famine',
	disaster: 'Disaster',
	migration: 'Migration',
	political: 'Political',
	law: 'Law',
	other: 'Other'
};

/** "1861–1865", or "1871" for an event of a single year. */
export function historicalYears(event: HistoricalEvent): string {
	return event.end_year != null ? `${event.start_year}–${event.end_year}` : `${event.start_year}`;
}

/** Where a historical event applied: its countries, or "Worldwide" when it lists none (#2102). */
export function historicalScope(event: HistoricalEvent): string {
	return event.countries?.length ? event.countries.join(', ') : 'Worldwide';
}

/**
 * Timeline entries for historical events (#1032, ADR-012), each dated by its
 * start year, which is when the person's age is given.
 */
export function historicalEntries(events: HistoricalEvent[]): TimelineEntry[] {
	return events.map((event) => ({
		key: `historical-${event.id}`,
		isRecord: false,
		isBirth: false,
		label: event.name,
		detail: HISTORICAL_CATEGORY_LABELS[event.category],
		date: { year: event.start_year },
		rank: EVENT_RANK,
		historical: event
	}));
}

/** The month a historical event sorts at: after every real month of its year. */
const AFTER_OWN_EVENTS_MONTH = 13;

/**
 * Splits entries into those placed by date and those with no year. Within a
 * year, a date missing its month or day sorts before a fuller one, and equal
 * dates keep birth first and the events after a death last. A historical
 * event, dated by its year alone, follows the person's own events of that
 * year, so a war that began the year they were born reads after the birth.
 */
export function buildTimeline(entries: TimelineEntry[]): Timeline {
	const dated = entries.filter((entry) => gregorian(entry.date));
	const undated = entries.filter((entry) => !gregorian(entry.date));
	const sortKey = (entry: TimelineEntry) => {
		const date = gregorian(entry.date) as GregorianDate;
		if (entry.historical) return [date.year, AFTER_OWN_EVENTS_MONTH, 0, 0];
		return [date.year, date.month ?? 0, date.day ?? 0, entry.rank];
	};
	dated.sort((a, b) => {
		const ka = sortKey(a);
		const kb = sortKey(b);
		for (let i = 0; i < ka.length; i++) {
			if (ka[i] !== kb[i]) return ka[i] - kb[i];
		}
		return 0;
	});
	return { dated, undated };
}

/** Whether a date is not exact: about, calculated, estimated, before, after, a range or an interpreted phrase. */
export function isApproximate(date: GenDate | undefined): boolean {
	return !!date?.qualifier && date.qualifier !== 'exact';
}

/**
 * The person's age in whole years on `date`, counting the month and day when
 * both dates have them, in Gregorian terms whatever calendar either is in.
 * Undefined when either has no Gregorian year, or the date is before the
 * birth, so an age is never negative.
 */
export function ageAt(birthDate: GenDate | undefined, eventDate: GenDate | undefined): number | undefined {
	const birth = gregorian(birthDate);
	const date = gregorian(eventDate);
	if (!birth || !date) return undefined;
	let age = date.year - birth.year;
	// BC years are negative and 1 BC is followed by AD 1: there is no year 0.
	if (birth.year < 0 && date.year > 0) age--;
	if (birth.month != null && date.month != null) {
		const beforeBirthday =
			date.month < birth.month || (date.month === birth.month && birth.day != null && date.day != null && date.day < birth.day);
		if (beforeBirthday) age--;
	}
	return age < 0 ? undefined : age;
}

/** "age 24", or "age about 24" when either date is not exact; empty when there is no age. */
export function ageText(birth: GenDate | undefined, date: GenDate | undefined): string {
	const age = ageAt(birth, date);
	if (age === undefined) return '';
	return isApproximate(birth) || isApproximate(date) ? `age about ${age}` : `age ${age}`;
}
