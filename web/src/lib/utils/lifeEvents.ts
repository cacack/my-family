/**
 * How life events read on the person (#1621) and family (#1949) pages.
 */

import type { Address, LifeEvent } from '#lib/api/client.js';
import { FAMILY_LIFE_EVENT_TYPE_OPTIONS, PERSON_LIFE_EVENT_TYPE_OPTIONS, optionLabel } from './enumOptions';

/** Labels for the record facts a life event list can also hold (imported negations, competing deaths). */
const RECORD_FACT_LABELS = [
	{ value: 'person_birth', label: 'Birth' },
	{ value: 'person_death', label: 'Death' },
	{ value: 'family_marriage', label: 'Marriage' }
] as const;

const LIFE_EVENT_LABELS = [...PERSON_LIFE_EVENT_TYPE_OPTIONS, ...FAMILY_LIFE_EVENT_TYPE_OPTIONS, ...RECORD_FACT_LABELS];

/**
 * A row held on its owner's own record (a birth, death or marriage): the API
 * refuses to change it as a life event, so it is shown without an Edit control. It can
 * still be deleted (#1951); the row holding the record's own detail, which
 * cannot, is never listed (listedLifeEvents).
 */
export function isRecordFactRow(event: LifeEvent): boolean {
	return RECORD_FACT_LABELS.some((fact) => fact.value === event.fact_type);
}

/**
 * The event's type as a reader sees it. A negative assertion reads as what did
 * not happen ("No death"), never as an event that did.
 */
export function lifeEventLabel(event: LifeEvent): string {
	const label = optionLabel(LIFE_EVENT_LABELS, event.fact_type);
	return event.is_negated ? `No ${label.toLowerCase()}` : label;
}

/** The events a life event list shows: all but the rows holding the record birth's, death's or marriage's detail. */
export function listedLifeEvents(events: LifeEvent[]): LifeEvent[] {
	return events.filter((event) => !event.holds_record_detail);
}

/**
 * The row holding the detail (cause, age, address) of the person's record
 * birth or death, which the page shows on that record instead of as a second,
 * empty event (#1455).
 */
export function recordDetail(events: LifeEvent[], factType: 'person_birth' | 'person_death'): LifeEvent | undefined {
	return events.find((event) => event.holds_record_detail && event.fact_type === factType);
}

/** An address on one line, its parts joined by commas; empty when it has none. */
export function formatAddress(address: Address | undefined): string {
	if (!address) return '';
	return [address.line1, address.line2, address.line3, address.city, address.state, address.postal_code, address.country]
		.map((part) => part?.trim())
		.filter(Boolean)
		.join(', ');
}
