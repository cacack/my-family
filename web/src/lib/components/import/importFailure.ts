import type { GedcomImport } from '#lib/api/client.js';

/**
 * What to tell the user about a failed import, or null when job did not fail.
 * Shared by the import page and the onboarding import step (#2123).
 */
export function importFailure(job: GedcomImport | null): string | null {
	if (job?.state !== 'failed') return null;
	const message = job.error?.message ?? 'Import failed';
	if (job.error?.code === 'import_incomplete') {
		return `The import of "${job.filename}" was interrupted: the server stopped before it finished. The records it stored stay in the tree, and importing the file again adds every record again, so empty the tree in Settings or restore a backup before you retry.`;
	}
	// The parser's own wording means nothing to most people.
	return message.startsWith('failed to parse GEDCOM')
		? `"${job.filename}" could not be read as a GEDCOM file. Check that it is a GEDCOM export from your genealogy software.`
		: message;
}
