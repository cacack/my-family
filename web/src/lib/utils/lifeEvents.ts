/**
 * How a person's life events read on the person page (#1621).
 */

import type { Address, LifeEvent } from '#lib/api/client.js';
import { PERSON_LIFE_EVENT_TYPE_OPTIONS, optionLabel } from './enumOptions';

/** Labels for the record facts a life event list can also hold (imported negations, competing deaths). */
const RECORD_FACT_LABELS = [
	{ value: 'person_birth', label: 'Birth' },
	{ value: 'person_death', label: 'Death' }
] as const;

/**
 * A row held on the person's own record (a birth or death): the API refuses to
 * change it as a life event, so it is shown without an Edit control. It can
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
	const label = optionLabel([...PERSON_LIFE_EVENT_TYPE_OPTIONS, ...RECORD_FACT_LABELS], event.fact_type);
	return event.is_negated ? `No ${label.toLowerCase()}` : label;
}

/** The events a person's life event list shows: all but the rows holding the record birth's or death's detail. */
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
