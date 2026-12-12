/**
 * A media title's length limit, counted the way the backend counts it
 * (#1905). The backend counts Unicode code points (Go runes), while an
 * input's maxlength counts UTF-16 code units, so maxlength would refuse a
 * 500-character title holding emoji that the backend accepts.
 */

/** The longest title the backend accepts, in characters: domain.MaxMediaTitleLength. */
export const MAX_MEDIA_TITLE_LENGTH = 500;

/** The title's length in Unicode code points, as the backend counts it. */
export function mediaTitleLength(title: string): number {
	return [...title].length;
}

/**
 * Why the title, trimmed as the forms send it, is too long for the backend;
 * null when it fits.
 */
export function mediaTitleTooLong(title: string): string | null {
	const length = mediaTitleLength(title.trim());
	if (length <= MAX_MEDIA_TITLE_LENGTH) return null;
	return `Title is ${length} characters; the limit is ${MAX_MEDIA_TITLE_LENGTH}.`;
}
