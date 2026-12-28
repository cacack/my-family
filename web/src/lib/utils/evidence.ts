/**
 * Shared utility functions for evidence analysis UI.
 */

import type { FactType } from '#lib/api/client.js';

/** Every fact type the API accepts (domain.FactType); it rejects any other value. */
export const FACT_TYPES: readonly FactType[] = [
	'person_birth', 'person_death', 'person_name', 'person_gender',
	'person_burial', 'person_cremation', 'person_baptism', 'person_christening',
	'person_emigration', 'person_immigration', 'person_naturalization', 'person_census',
	'person_adoption', 'person_bar_mitzvah', 'person_bas_mitzvah', 'person_blessing',
	'person_adult_christening', 'person_confirmation', 'person_first_communion',
	'person_graduation', 'person_retirement', 'person_ordination', 'person_probate',
	'person_will', 'person_generic_event', 'person_occupation', 'person_residence', 'person_education',
	'person_religion', 'person_title', 'person_physical_description', 'person_nationality',
	'person_caste', 'person_property', 'person_social_security_number',
	'person_identification_number', 'person_children_count', 'person_marriage_count',
	'person_generic_fact',
	'family_marriage', 'family_divorce', 'family_marriage_bann', 'family_marriage_contract',
	'family_marriage_license', 'family_marriage_settlement', 'family_annulment',
	'family_engagement', 'family_divorce_filing', 'family_census', 'family_residence',
	'family_generic_event',
	'person_association', 'family_association',
	'person_general', 'family_general'
];

/** Narrow an arbitrary string (a URL parameter, say) to a fact type the API accepts. */
export function isFactType(value: string): value is FactType {
	return (FACT_TYPES as readonly string[]).includes(value);
}

/**
 * The fact types of a person (person_*), without its associations, whose
 * citations name the association they are under (#1981).
 */
export const PERSON_FACT_TYPES = FACT_TYPES.filter((t) => t.startsWith('person_') && t !== 'person_association');

/** Labels of the fact types whose name does not read as one: the record as a whole (#1581). */
const FACT_TYPE_LABELS: Record<string, string> = {
	person_general: 'Person as a Whole',
	family_general: 'Family as a Whole'
};

/** Format a fact_type enum value for display (e.g., "person_birth" → "Person Birth"). */
export function formatFactType(factType: string): string {
	return FACT_TYPE_LABELS[factType] ?? factType
		.replace(/_/g, ' ')
		.replace(/\b\w/g, (c) => c.toUpperCase());
}

/** Format a fact_type with prefix stripped (e.g., "person_birth" → "Birth"). Use in contexts where the subject type is already clear. */
export function formatFactTypeShort(factType: string): string {
	return FACT_TYPE_LABELS[factType] ?? factType
		.replace(/^(person_|family_)/, '')
		.replace(/_/g, ' ')
		.replace(/\b\w/g, (c) => c.toUpperCase());
}

/** Derive the route prefix from a fact_type (person_* → "persons", family_* → "families"). */
export function subjectRoute(factType: string): string {
	return factType.startsWith('family_') ? 'families' : 'persons';
}

/** Whether a fact is about a person or a family (person_* or family_*). */
export function subjectTypeOf(factType: string): 'person' | 'family' {
	return factType.startsWith('family_') ? 'family' : 'person';
}

/**
 * A conflict's description as a reader wants it. The server writes
 * "Conflicting conclusions for person_birth on subject <uuid>"; this shows the
 * fact type readably and the subject by name, or as "this subject" until the
 * name is known, so no raw id reaches the page (#1108).
 */
export function readableConflictDescription(
	description: string,
	factType: string,
	subjectId: string,
	subjectName: string | undefined
): string {
	return description
		.replaceAll(`subject ${subjectId}`, subjectName ?? 'this subject')
		.replaceAll(subjectId, subjectName ?? 'this subject')
		.replaceAll(factType, formatFactType(factType));
}

/** Format a date string for display, with fallback to the raw string. */
export function formatDate(dateStr: string): string {
	try {
		// Parse date-only strings as UTC to avoid timezone day-shift
		if (/^\d{4}-\d{2}-\d{2}$/.test(dateStr)) {
			const [year, month, day] = dateStr.split('-').map(Number);
			const date = new Date(Date.UTC(year, month - 1, day));
			if (isNaN(date.getTime())) return dateStr;
			return date.toLocaleDateString();
		}
		const date = new Date(dateStr);
		if (isNaN(date.getTime())) return dateStr;
		return date.toLocaleDateString();
	} catch {
		return dateStr;
	}
}

/** Convert a date input value (YYYY-MM-DD) to RFC3339 for the API. */
export function toRFC3339(dateStr: string): string {
	if (dateStr.includes('T')) return dateStr;
	return dateStr + 'T00:00:00Z';
}

/**
 * Props for rendering a research log's outcome as a <Badge>.
 *
 * Single source of truth so EvidencePanel, the evidence hub list, and any
 * future surface share the same colour and label per outcome value.
 */
export interface BadgeProps {
	variant: 'default' | 'secondary' | 'destructive' | 'outline';
	class: string;
	label: string;
}

export function outcomeBadgeProps(outcome: string): BadgeProps {
	switch (outcome) {
		case 'found':
			return {
				variant: 'secondary',
				class:
					'border-green-200 bg-green-50 text-green-700 dark:border-green-800 dark:bg-green-950 dark:text-green-400',
				label: 'Found'
			};
		case 'not_found':
			return { variant: 'destructive', class: '', label: 'Not Found' };
		case 'inconclusive':
			return {
				variant: 'secondary',
				class:
					'border-yellow-200 bg-yellow-50 text-yellow-700 dark:border-yellow-800 dark:bg-yellow-950 dark:text-yellow-400',
				label: 'Inconclusive'
			};
		default:
			return {
				variant: 'secondary',
				class:
					'border-yellow-200 bg-yellow-50 text-yellow-700 dark:border-yellow-800 dark:bg-yellow-950 dark:text-yellow-400',
				label: outcome.replace(/_/g, ' ')
			};
	}
}

/**
 * Props for rendering a conflict's status as a <Badge>.
 *
 * Single source of truth so EvidencePanel, the hub list, and the conflict
 * detail page render the same colours for the same status.
 */
export function conflictBadgeProps(status: string): BadgeProps {
	if (status === 'open') {
		return { variant: 'destructive', class: '', label: 'Open' };
	}
	return {
		variant: 'secondary',
		class: 'border-green-200 bg-green-50 text-green-700',
		label: 'Resolved'
	};
}

/** Tailwind classes for an EvidencePanel conflict row's wrapper (open vs resolved). */
export function conflictRowClass(status: string): string {
	return status === 'open'
		? 'border-amber-200 bg-amber-50'
		: 'border-slate-200 bg-slate-50';
}
