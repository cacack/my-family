import type { GedcomImport } from '#lib/api/client.js';

/**
 * What to tell the user about a failed import, or null when job did not fail.
 * Shared by the import page and the onboarding import step (#2123).
 */
export function importFailure(job: GedcomImport | null): string | null {
	if (job?.state !== 'failed') return null;
	const message = job.error?.message ?? 'Import failed';
	if (job.error?.code === 'import_incomplete') {
		return `The import of "${job.filename}" was interrupted: the server stopped, or could not store it, before it finished. Nothing it stored was kept, so your tree is as it was before it, and you can import the file again.`;
	}
	// The parser's own wording means nothing to most people.
	return message.startsWith('failed to parse GEDCOM')
		? `"${job.filename}" could not be read as a GEDCOM file. Check that it is a GEDCOM export from your genealogy software.`
		: message;
}
