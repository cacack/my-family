import { describe, it, expect } from 'vitest';
import type { LifeEvent } from '#lib/api/client.js';
import { formatAddress, isRecordFactRow, lifeEventLabel, listedLifeEvents, recordDetail } from './lifeEvents';

function lifeEvent(overrides: Partial<LifeEvent>): LifeEvent {
	return { id: 'e', owner_type: 'person', owner_id: 'p', fact_type: 'person_burial', is_negated: false, version: 1, ...overrides };
}

describe('lifeEvents', () => {
	it.each([
		['person_burial', false, 'Burial'],
		['person_generic_event', false, 'Event'],
		['person_bar_mitzvah', false, 'Bar mitzvah'],
		['person_death', false, 'Death'],
		['person_death', true, 'No death'],
		['person_baptism', true, 'No baptism'],
		['family_engagement', false, 'Engagement'],
		['family_marriage_bann', false, 'Marriage bann'],
		['family_marriage', true, 'No marriage']
	] as const)('labels %s (negated: %s) as %s', (fact_type, is_negated, label) => {
		expect(lifeEventLabel(lifeEvent({ fact_type, is_negated }))).toBe(label);
	});

	it('marks birth, death and marriage rows as held on the owner record', () => {
		expect(isRecordFactRow(lifeEvent({ fact_type: 'person_birth' }))).toBe(true);
		expect(isRecordFactRow(lifeEvent({ fact_type: 'person_death', is_negated: true }))).toBe(true);
		expect(isRecordFactRow(lifeEvent({ fact_type: 'family_marriage', is_negated: true }))).toBe(true);
		expect(isRecordFactRow(lifeEvent({ fact_type: 'person_burial' }))).toBe(false);
		expect(isRecordFactRow(lifeEvent({ fact_type: 'family_divorce' }))).toBe(false);
	});

	it("lists every row but those holding the record's detail, which it finds by fact", () => {
		const burial = lifeEvent({ id: 'b' });
		const deathDetail = lifeEvent({ id: 'd', fact_type: 'person_death', holds_record_detail: true });
		const otherDeath = lifeEvent({ id: 'o', fact_type: 'person_death' });
		expect(listedLifeEvents([burial, deathDetail, otherDeath])).toEqual([burial, otherDeath]);
		expect(recordDetail([burial, otherDeath, deathDetail], 'person_death')).toBe(deathDetail);
		expect(recordDetail([burial, deathDetail], 'person_birth')).toBeUndefined();
	});

	it('writes an address on one line, skipping empty parts', () => {
		expect(formatAddress({ line1: '12 Mill St', line2: ' ', city: 'Lowell', state: 'MA', country: 'USA' })).toBe(
			'12 Mill St, Lowell, MA, USA'
		);
		expect(formatAddress(undefined)).toBe('');
	});
});
