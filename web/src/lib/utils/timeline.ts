/**
 * One person's life in date order for the person page's timeline (#1031):
 * which events it holds, how they are ordered, and the person's age at each.
 */

import { formatPersonName, type FamilyDetail, type GenDate, type LifeEvent, type PersonDetail } from '#lib/api/client.js';
import { lifeEventLabel, listedLifeEvents } from './lifeEvents';

export interface TimelineEntry {
	key: string;
	/** What happened ("Birth", "Residence", "Marriage"). */
	label: string;
	/** A second part of the label, such as the GEDCOM TYPE or the spouse. */
	detail?: string;
	date?: GenDate;
	place?: string;
	/** Birth sorts first and the events after a death last within the same date. */
	rank: number;
}

export interface Timeline {
	/** Entries with a year, in date order. */
	dated: TimelineEntry[];
	/** Entries with no year to place them by, in the order given. */
	undated: TimelineEntry[];
}

const BIRTH_RANK = 0;
const EVENT_RANK = 1;
const DEATH_RANK = 2;
const AFTER_DEATH_RANK = 3;
/** Events that follow a death, so a burial dated "1901" never reads before a death dated "1901". */
const AFTER_DEATH_TYPES = new Set(['person_burial', 'person_cremation', 'person_probate']);

/**
 * The entries of a person's timeline: the record birth and death, each life
 * event but negated ones and the rows holding the record's own detail, and the
 * marriage of each of the person's families. A record fact with no date and no
 * place is not an event anyone recorded, so it is left out.
 */
export function timelineEntries(
	person: Pick<PersonDetail, 'id' | 'birth_date' | 'birth_place' | 'death_date' | 'death_place'>,
	lifeEvents: LifeEvent[],
	families: FamilyDetail[]
): TimelineEntry[] {
	const entries: TimelineEntry[] = [];
	if (person.birth_date || person.birth_place) {
		entries.push({ key: 'birth', label: 'Birth', date: person.birth_date, place: person.birth_place, rank: BIRTH_RANK });
	}
	for (const event of listedLifeEvents(lifeEvents)) {
		if (event.is_negated) continue;
		entries.push({
			key: event.id,
			label: lifeEventLabel(event),
			detail: event.type_detail,
			date: event.date,
			place: event.place,
			rank: AFTER_DEATH_TYPES.has(event.fact_type)
				? AFTER_DEATH_RANK
				: event.fact_type === 'person_death'
					? DEATH_RANK
					: event.fact_type === 'person_birth'
						? BIRTH_RANK
						: EVENT_RANK
		});
	}
	for (const family of families) {
		if (!family.marriage_date && !family.marriage_place) continue;
		const spouse = family.partner1_id === person.id ? family.partner2 : family.partner1;
		entries.push({
			key: `marriage-${family.id}`,
			label: 'Marriage',
			detail: spouse ? `to ${formatPersonName(spouse)}` : undefined,
			date: family.marriage_date,
			place: family.marriage_place,
			rank: EVENT_RANK
		});
	}
	if (person.death_date || person.death_place) {
		entries.push({ key: 'death', label: 'Death', date: person.death_date, place: person.death_place, rank: DEATH_RANK });
	}
	return entries;
}

/**
 * Splits entries into those placed by date and those with no year. Within a
 * year, a date missing its month or day sorts before a fuller one, and equal
 * dates keep birth first and the events after a death last.
 */
export function buildTimeline(entries: TimelineEntry[]): Timeline {
	const dated = entries.filter((entry) => entry.date?.year != null);
	const undated = entries.filter((entry) => entry.date?.year == null);
	const sortKey = (entry: TimelineEntry) => {
		const date = entry.date!;
		return [date.year!, date.month ?? 0, date.day ?? 0, entry.rank];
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
 * both dates have them. Undefined when either year is unknown or the date is
 * before the birth, so an age is never negative.
 */
export function ageAt(birth: GenDate | undefined, date: GenDate | undefined): number | undefined {
	if (birth?.year == null || date?.year == null) return undefined;
	let age = date.year - birth.year;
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
