import { describe, it, expect, vi, beforeEach } from 'vitest';
import * as apiModule from '#lib/api/client.js';
import type { MediaTag } from '#lib/api/client.js';
import { PhotoTagEditor, clampBox, tagLabel } from './photoTags.svelte';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: { listMediaTags: vi.fn(), createMediaTag: vi.fn(), updateMediaTag: vi.fn(), deleteMediaTag: vi.fn() }
	};
});

const api = vi.mocked(apiModule.api);

const saved: MediaTag = {
	id: 't-1',
	media_id: 'm-1',
	left: 10,
	top: 20,
	width: 30,
	height: 40,
	version: 3,
	created_at: '2026-01-01T00:00:00Z',
	updated_at: '2026-01-01T00:00:00Z'
};

function editor() {
	const e = new PhotoTagEditor('m-1');
	e.image = { width: 100, height: 80 };
	e.loaded = true;
	return e;
}

describe('clampBox', () => {
	it.each([
		['keeps a box that fits', { left: 10, top: 10, width: 20, height: 20 }, { left: 10, top: 10, width: 20, height: 20 }],
		['pulls a box back inside', { left: 95, top: -5, width: 20, height: 20 }, { left: 80, top: 0, width: 20, height: 20 }],
		['shrinks a box bigger than the image', { left: 0, top: 0, width: 500, height: 500 }, { left: 0, top: 0, width: 100, height: 80 }],
		['keeps at least a pixel each way', { left: 5, top: 5, width: 0, height: -3 }, { left: 5, top: 5, width: 1, height: 1 }],
		['rounds to whole pixels', { left: 1.4, top: 2.6, width: 3.5, height: 4.4 }, { left: 1, top: 3, width: 4, height: 4 }]
	])('%s', (_name, box, want) => {
		expect(clampBox(box, { width: 100, height: 80 })).toEqual(want);
	});
});

describe('tagLabel', () => {
	it.each([
		['a named person', { person_id: 'p', person_name: 'Ann' }, 'Ann'],
		['a person the reader may not see', { person_id: 'p', redacted: true }, 'Hidden person'],
		['no person', {}, 'Unknown face']
	])('%s', (_name, tag, want) => {
		expect(tagLabel(tag)).toBe(want);
	});
});

describe('PhotoTagEditor', () => {
	beforeEach(() => vi.clearAllMocks());

	it('reports a failed load', async () => {
		api.listMediaTags.mockRejectedValue({ message: 'offline' });
		const e = editor();
		await e.load();
		expect(e.error).toBe('offline');
		expect(e.loading).toBe(false);
	});

	it('starts no box before the image has loaded', () => {
		const e = new PhotoTagEditor('m-1');
		e.startNew();
		expect(e.draft).toBeNull();
	});

	it('edits no box until the image has loaded and the tags are listed', () => {
		const e = new PhotoTagEditor('m-1');
		e.loaded = true;
		e.select({ ...saved, width: undefined, height: undefined });
		expect(e.draft).toBeNull();
		e.image = { width: 100, height: 80 };
		e.loaded = false;
		e.startNew();
		e.select(saved);
		expect(e.draft).toBeNull();
	});

	it('keeps a box with no size running to the edge while it still reaches it', async () => {
		const edge = { ...saved, width: undefined, height: undefined };
		api.updateMediaTag.mockResolvedValue({ ...edge, left: 5, version: 4 });
		const e = editor();
		e.tags = [edge];
		e.select(edge);
		expect(e.draft?.box).toEqual({ left: 10, top: 20, width: 90, height: 60 });
		expect(e.dirty).toBe(false);
		e.moveTo(5, 20);
		e.resizeTo(95, 60);
		expect(await e.save()).toBe(true);
		expect(api.updateMediaTag).toHaveBeenCalledWith('m-1', 't-1', { left: 5, version: 3 });
	});

	it('sends a size once a box with none no longer reaches the edge', async () => {
		const edge = { ...saved, width: undefined, height: undefined };
		api.updateMediaTag.mockResolvedValue({ ...edge, width: 50, version: 4 });
		const e = editor();
		e.select(edge);
		e.resizeTo(50, 60);
		expect(await e.save()).toBe(true);
		expect(api.updateMediaTag).toHaveBeenCalledWith('m-1', 't-1', { width: 50, version: 3 });
	});

	it('reloads the tags after a stale save', async () => {
		api.updateMediaTag.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'conflict' });
		api.listMediaTags.mockResolvedValue([{ ...saved, version: 4 }]);
		const e = editor();
		e.select(saved);
		e.move(1, 0);
		expect(await e.save()).toBe(false);
		expect(e.draft).toBeNull();
		expect(e.tags[0].version).toBe(4);
		expect(e.error).toBe('This tag was changed elsewhere and has been reloaded.');
	});

	it('reports a failed reload after a stale save', async () => {
		api.updateMediaTag.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'conflict' });
		api.listMediaTags.mockRejectedValue({ message: 'offline' });
		const e = editor();
		e.select(saved);
		e.move(1, 0);
		expect(await e.save()).toBe(false);
		expect(e.error).toBe('offline');
		expect(e.ready).toBe(false);
	});

	it('resizes up to the image edge only', () => {
		const e = editor();
		e.select(saved);
		e.resize(500, 500);
		expect(e.draft?.box).toEqual({ left: 10, top: 20, width: 90, height: 60 });
	});

	it('is not dirty until the box or person changes', () => {
		const e = editor();
		e.select(saved);
		expect(e.dirty).toBe(false);
		e.move(1, 0);
		expect(e.dirty).toBe(true);
		e.move(-1, 0);
		e.setPerson({ id: 'p-2', given_name: 'B', surname: '' });
		expect(e.dirty).toBe(true);
	});

	it('keeps the draft and reports a failed save', async () => {
		api.createMediaTag.mockRejectedValue({ message: 'box ends past the image' });
		const e = editor();
		e.startNew();
		expect(await e.save()).toBe(false);
		expect(e.error).toBe('box ends past the image');
		expect(e.draft).not.toBeNull();
	});

	it('reports a failed remove', async () => {
		api.deleteMediaTag.mockRejectedValue({});
		const e = editor();
		e.tags = [saved];
		e.select(saved);
		expect(await e.remove()).toBe(false);
		expect(e.error).toBe('Failed to remove the tag');
		expect(e.tags).toHaveLength(1);
	});

	it('removes nothing for a box not yet saved', async () => {
		const e = editor();
		e.startNew();
		expect(await e.remove()).toBe(false);
		expect(api.deleteMediaTag).not.toHaveBeenCalled();
	});
});
