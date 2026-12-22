import { api, type GedcomImport } from '#lib/api/client.js';

/**
 * The import of filename the server started since attemptedAt, null when it
 * started none, or 'unknown' when the server cannot be asked.
 *
 * A lost connection or a proxy's timeout on the start does not say the server
 * refused the upload: the import may have started, and offering the same
 * file again would import it twice (#2120). Shared by the import page and
 * the onboarding import step (#2123).
 */
export async function findStartedImport(
	filename: string,
	attemptedAt: number
): Promise<GedcomImport | null | 'unknown'> {
	try {
		const latest = await api.getLatestGedcomImport();
		// A minute's grace for the clocks of the server and this page.
		const ours =
			latest?.filename === filename && Date.parse(latest.started_at) >= attemptedAt - 60_000;
		return ours ? latest : null;
	} catch {
		return 'unknown';
	}
}
