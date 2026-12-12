import { describe, it, expect } from 'vitest';
import { MAX_MEDIA_TITLE_LENGTH, mediaTitleLength, mediaTitleTooLong } from './mediaTitle.js';

describe('mediaTitleLength', () => {
	it.each([
		['empty', '', 0],
		['ASCII', 'Portrait', 8],
		['accented', 'Élise Müller', 12],
		['emoji outside the BMP counts once', '😀😀', 2],
		['CJK', '家族写真', 4]
	])('%s', (_name, title, want) => {
		expect(mediaTitleLength(title)).toBe(want);
	});
});

describe('mediaTitleTooLong', () => {
	it('accepts 500 emoji, which maxlength would refuse as 1000 code units', () => {
		const title = '😀'.repeat(MAX_MEDIA_TITLE_LENGTH);
		expect(title.length).toBe(2 * MAX_MEDIA_TITLE_LENGTH);
		expect(mediaTitleTooLong(title)).toBeNull();
	});

	it('refuses 501 characters, as the backend does', () => {
		expect(mediaTitleTooLong('😀'.repeat(MAX_MEDIA_TITLE_LENGTH + 1))).toBe(
			'Title is 501 characters; the limit is 500.'
		);
		expect(mediaTitleTooLong('a'.repeat(MAX_MEDIA_TITLE_LENGTH + 1))).not.toBeNull();
	});

	it('counts the title as sent, without surrounding spaces', () => {
		expect(mediaTitleTooLong(`  ${'a'.repeat(MAX_MEDIA_TITLE_LENGTH)}  `)).toBeNull();
	});
});
