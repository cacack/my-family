/**
 * Links and text for the About page (#2112). The server reports its version
 * without a leading `v` ("0.26.0"), or `dev` for a build from source; release
 * tags carry the `v`. Every project URL is built here, from `REPO_URL`.
 */
import type { About } from '#lib/api/client.js';

export const REPO_URL = 'https://github.com/cacack/my-family';

const RELEASE = /^v?\d+\.\d+\.\d+$/;

/** The release's tag (`v0.26.0`), or undefined for `dev`, an unknown version, or anything not a release. */
function tag(version?: string): string | undefined {
	if (!version || !RELEASE.test(version)) return undefined;
	return version.startsWith('v') ? version : `v${version}`;
}

/** The source of the running release, or the repository when the release is unknown or `dev`. */
export function sourceUrl(version?: string): string {
	const t = tag(version);
	return t ? `${REPO_URL}/tree/${t}` : REPO_URL;
}

/** The release's notes, or undefined when it is not a release. */
export function releaseUrl(version?: string): string | undefined {
	const t = tag(version);
	return t ? `${REPO_URL}/releases/tag/${t}` : undefined;
}

/** A new bug report, with the running version filled in when it is known. */
export function reportUrl(version?: string): string {
	const url = `${REPO_URL}/issues/new?template=bug_report.yml`;
	if (!version) return url;
	const name = tag(version) ?? version;
	return `${url}&environment=${encodeURIComponent(`my-family ${name}`)}`;
}

/**
 * The build details as plain text, for pasting into a bug report. Like the
 * report's environment line, it names the project as the repository does
 * (my-family), not by its display name.
 */
export function buildText(about: About): string {
	const lines = [`my-family ${tag(about.version) ?? about.version ?? 'unknown'}`];
	if (about.build) {
		lines.push(
			`commit: ${about.build.commit}`,
			`built: ${about.build.build_date}`,
			`database: ${about.build.database}`
		);
	}
	return lines.join('\n');
}
