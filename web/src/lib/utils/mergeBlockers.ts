/**
 * Words for merge blockers (#831): the cross-entity references a merge would
 * break, as `POST /branches/{id}/merge/precheck` and a
 * `409 merge_dangling_reference` report them. Shared by the review's blockers
 * panel and the merge dialog, so both say the same thing.
 */
import type { MergeBlocker, MergeResolution } from '#lib/api/client.js';
import { entityTypeLabel, unnamedEntityLabel } from '#lib/utils/changeEntries.js';

/** An entity's name, or its type when nothing names it. */
export function blockerEntityName(blocker: MergeBlocker): string {
	return blocker.entity_name || unnamedEntityLabel(blocker.entity_type);
}

/** The referenced entity's name, or its type when nothing names it. */
export function blockerReferencedName(blocker: MergeBlocker): string {
	return blocker.referenced_name || unnamedEntityLabel(blocker.referenced_type);
}

function subject(blocker: MergeBlocker): string {
	return `${entityTypeLabel(blocker.entity_type)} "${blockerEntityName(blocker)}"`;
}

function referenced(blocker: MergeBlocker): string {
	return `${entityTypeLabel(blocker.referenced_type).toLowerCase()} "${blockerReferencedName(blocker)}"`;
}

/** One sentence saying what the merge would break, by name. */
export function describeBlocker(blocker: MergeBlocker): string {
	const e = subject(blocker);
	const r = referenced(blocker);
	switch (blocker.kind) {
		case 'missing_person':
			return `${e} names ${r}, who will not exist on the mainline.`;
		case 'missing_source':
			return `${e} cites ${r}, which will not exist on the mainline.`;
		case 'source_delete_orphans_citation':
			return `Deleting ${e} would also delete the mainline's ${r}, which still cites it.`;
		case 'missing_media_owner':
			return `${e} is attached to ${r}, which will not exist on the mainline.`;
		case 'owner_delete_orphans_media':
			return `Deleting ${e} would also delete the mainline's ${r}, which this branch never saw.`;
		case 'missing_gps_artifact':
			return `${e} edits research the mainline no longer has.`;
		case 'missing_gps_subject':
			return `${e} is about ${r}, which will not exist on the mainline.`;
		case 'subject_delete_orphans_gps':
			return `Deleting ${e} would also delete the mainline's ${r}, added or changed after the fork.`;
		case 'person_merge_conflicts_main':
			return `Merging ${r} into ${e} no longer fits the mainline, which has since merged or re-parented one of them.`;
		case 'media_group_splits_private':
			return `${e} changes the private mark of a media item whose other copy, ${r}, would keep the other mark on the mainline.`;
		case 'delete_strands_media_file':
			return `${e} deletes the stored file of a linked photo, which would leave its copy ${r} without it; delete it on the mainline instead.`;
		case 'dropped_media_loses_places':
			return `${e} is deleted by a person merge that moved its places to ${r}, which the mainline will not keep; leave the delete out to keep them.`;
		default:
			return `${e} references ${r}, which the merge would break.`;
	}
}

/** The label of the one-click fix; its visible text is also its accessible name. */
export function blockerFixLabel(blocker: MergeBlocker): string {
	return blocker.suggested_resolution === 'include_referenced'
		? `Include ${blockerReferencedName(blocker)}`
		: `Also leave out ${blockerEntityName(blocker)}`;
}

/** The single resolution a blocker's suggested fix sets: which entity, which side. */
export function blockerFix(blocker: MergeBlocker): { streamId: string; resolution: MergeResolution } {
	return blocker.suggested_resolution === 'include_referenced'
		? { streamId: blocker.referenced_id, resolution: 'branch' }
		: { streamId: blocker.stream_id, resolution: 'main' };
}

/** Every entity a blocker involves, for highlighting the rows they appear on. */
export function blockedEntityIds(blockers: MergeBlocker[]): Set<string> {
	const ids = new Set<string>();
	for (const blocker of blockers) {
		ids.add(blocker.stream_id);
		ids.add(blocker.referenced_id);
	}
	return ids;
}
