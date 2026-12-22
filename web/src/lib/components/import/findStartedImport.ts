import { api, type GedcomImport } from '#lib/api/client.js';

/**
 * The id of the import the server started last, read just before a start so
 * findStartedImport can tell an import that start began from an earlier one:
 * null when the server has run none, 'unknown' when it cannot be asked.
 */
export async function latestImportId(): Promise<string | null | 'unknown'> {
	try {
		return (await api.getLatestGedcomImport())?.id ?? null;
	} catch {
		return 'unknown';
	}
}

/**
 * The import of filename the server started after the import before (from
 * latestImportId), null when it started none, or 'unknown' when the server
 * cannot be asked.
 *
 * A lost connection or a proxy's timeout on the start does not say the server
 * refused the upload: the import may have started, and offering the same
 * file again would import it twice (#2120). A filename alone is no proof: an
 * earlier import of a file with the same name is not this one. Shared by the
 * import page and the onboarding import step (#2123).
 */
export async function findStartedImport(
	filename: string,
	before: string | null | 'unknown'
): Promise<GedcomImport | null | 'unknown'> {
	if (before === 'unknown') return 'unknown';
	try {
		const latest = await api.getLatestGedcomImport();
		const ours = latest !== null && latest.id !== before && latest.filename === filename;
		return ours ? latest : null;
	} catch {
		return 'unknown';
	}
}
