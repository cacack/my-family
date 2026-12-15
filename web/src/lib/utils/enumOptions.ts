/**
 * Option lists for the form controls whose values are API enums. Each list is
 * typed against the union generated from openapi.yaml, so offering a value the
 * API rejects fails `svelte-check` instead of failing the save.
 */

import type {
	EvidenceType,
	FactType,
	Gender,
	InformantType,
	LivingOverride,
	MediaType,
	NameType,
	RelationType,
	ResearchStatus,
	SourceQuality
} from '#lib/api/client.js';

export interface EnumOption<T extends string> {
	readonly value: T;
	readonly label: string;
}

/** The label `options` give `value`, else the value itself. */
export function optionLabel(options: readonly EnumOption<string>[], value: string): string {
	return options.find((option) => option.value === value)?.label ?? value;
}

export const GENDER_OPTIONS:readonly EnumOption<Gender>[] = [
	{ value: 'unknown', label: 'Unknown' },
	{ value: 'male', label: 'Male' },
	{ value: 'female', label: 'Female' }
];

/** Who decides whether a person counts as living (ADR-008 §1). */
export const LIVING_OVERRIDE_OPTIONS: readonly EnumOption<LivingOverride>[] = [
	{ value: 'auto', label: 'Decided by the living rule' },
	{ value: 'living', label: 'Living' },
	{ value: 'deceased', label: 'Deceased' }
];

export const RELATION_TYPE_OPTIONS: readonly EnumOption<RelationType>[] = [
	{ value: 'unknown', label: 'Unknown' },
	{ value: 'marriage', label: 'Marriage' },
	{ value: 'partnership', label: 'Partnership' }
];

export const NAME_TYPE_OPTIONS: readonly EnumOption<NameType>[] = [
	{ value: 'birth', label: 'Birth' },
	{ value: 'married', label: 'Married' },
	{ value: 'aka', label: 'AKA' },
	{ value: 'immigrant', label: 'Immigrant' },
	{ value: 'religious', label: 'Religious' },
	{ value: 'professional', label: 'Professional' },
	{ value: 'maiden', label: 'Maiden' },
	{ value: 'other', label: 'Other' }
];

/**
 * The types a person's life event can be added as, in the order and set the
 * API accepts (domain.PersonLifeEventFactTypes, #1360). Birth and death are
 * not among them: they are edited on the person itself.
 */
export const PERSON_LIFE_EVENT_TYPE_OPTIONS: readonly EnumOption<FactType>[] = [
	{ value: 'person_burial', label: 'Burial' },
	{ value: 'person_cremation', label: 'Cremation' },
	{ value: 'person_baptism', label: 'Baptism' },
	{ value: 'person_christening', label: 'Christening' },
	{ value: 'person_emigration', label: 'Emigration' },
	{ value: 'person_immigration', label: 'Immigration' },
	{ value: 'person_naturalization', label: 'Naturalization' },
	{ value: 'person_census', label: 'Census' },
	{ value: 'person_residence', label: 'Residence' },
	{ value: 'person_adoption', label: 'Adoption' },
	{ value: 'person_bar_mitzvah', label: 'Bar mitzvah' },
	{ value: 'person_bas_mitzvah', label: 'Bas mitzvah' },
	{ value: 'person_blessing', label: 'Blessing' },
	{ value: 'person_adult_christening', label: 'Adult christening' },
	{ value: 'person_confirmation', label: 'Confirmation' },
	{ value: 'person_first_communion', label: 'First communion' },
	{ value: 'person_graduation', label: 'Graduation' },
	{ value: 'person_retirement', label: 'Retirement' },
	{ value: 'person_ordination', label: 'Ordination' },
	{ value: 'person_probate', label: 'Probate' },
	{ value: 'person_will', label: 'Will' },
	{ value: 'person_generic_event', label: 'Event' }
];

/**
 * The types a family's life event can be added as, in the order and set the
 * API accepts (domain.FamilyLifeEventFactTypes, #1360). The marriage is not
 * among them: it is edited on the family itself.
 */
export const FAMILY_LIFE_EVENT_TYPE_OPTIONS: readonly EnumOption<FactType>[] = [
	{ value: 'family_divorce', label: 'Divorce' },
	{ value: 'family_marriage_bann', label: 'Marriage bann' },
	{ value: 'family_marriage_contract', label: 'Marriage contract' },
	{ value: 'family_marriage_license', label: 'Marriage license' },
	{ value: 'family_marriage_settlement', label: 'Marriage settlement' },
	{ value: 'family_annulment', label: 'Annulment' },
	{ value: 'family_engagement', label: 'Engagement' },
	{ value: 'family_divorce_filing', label: 'Divorce filing' },
	{ value: 'family_census', label: 'Census' },
	{ value: 'family_residence', label: 'Residence' },
	{ value: 'family_generic_event', label: 'Event' }
];

export const RESEARCH_STATUS_OPTIONS: readonly (EnumOption<ResearchStatus> & { readonly description: string })[] = [
	{ value: 'certain', label: 'Certain', description: 'Confirmed with strong evidence' },
	{ value: 'probable', label: 'Probable', description: 'Good supporting evidence' },
	{ value: 'possible', label: 'Possible', description: 'Limited evidence' },
	// The API's unassessed status. A person with no status recorded reads the
	// same, so the UI has one label and one bucket for both (#1110).
	{ value: 'unknown', label: 'Not assessed', description: 'No conclusion yet' }
];

/** Every media type, which editing an item offers: an imported one may be audio or video. */
export const MEDIA_TYPE_OPTIONS: readonly EnumOption<MediaType>[] = [
	{ value: 'photo', label: 'Photo' },
	{ value: 'document', label: 'Document' },
	{ value: 'certificate', label: 'Certificate' },
	{ value: 'audio', label: 'Audio' },
	{ value: 'video', label: 'Video' }
];

/** The media types an upload offers, which takes only images and PDFs. */
export const UPLOAD_MEDIA_TYPE_OPTIONS: readonly EnumOption<MediaType>[] = MEDIA_TYPE_OPTIONS.filter(
	(o) => o.value !== 'audio' && o.value !== 'video'
);

export const SOURCE_QUALITY_OPTIONS: readonly EnumOption<SourceQuality>[] = [
	{ value: 'original', label: 'Original' },
	{ value: 'derivative', label: 'Derivative' },
	{ value: 'authored', label: 'Authored' }
];

export const INFORMANT_TYPE_OPTIONS: readonly EnumOption<InformantType>[] = [
	{ value: 'primary', label: 'Primary' },
	{ value: 'secondary', label: 'Secondary' },
	{ value: 'indeterminate', label: 'Indeterminate' }
];

export const EVIDENCE_TYPE_OPTIONS: readonly EnumOption<EvidenceType>[] = [
	{ value: 'direct', label: 'Direct' },
	{ value: 'indirect', label: 'Indirect' },
	{ value: 'negative', label: 'Negative' }
];
