/**
 * The viewer says that the server has lost an item's file (404 file_missing,
 * ADR-020 §5) in place of a broken image or a link that fails.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import MediaLightbox from './MediaLightbox.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: { id: null } }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			listMediaTags: vi.fn().mockResolvedValue([]),
			isMediaFileMissing: vi.fn(),
			getMediaContentUrl: (id: string) => `/api/v1/media/${id}/content`,
			getMediaThumbnailUrl: (id: string) => `/api/v1/media/${id}/thumbnail`
		}
	};
});

const isMissing = vi.mocked(apiModule.api.isMediaFileMissing);

const photo: Media = {
	id: 'm-1',
	entity_type: 'person',
	entity_id: 'p-1',
	title: 'Reunion',
	mime_type: 'image/jpeg',
	filename: 'reunion.jpg',
	file_size: 2048,
	has_content: true,
	has_thumbnail: true,
	version: 1,
	created_at: '2026-01-01T00:00:00Z'
};
const pdf: Media = { ...photo, id: 'm-2', title: 'Deed', mime_type: 'application/pdf', filename: 'deed.pdf' };
const MISSING = /The file is missing from the server/;

async function openViewer(media: Media) {
	render(MediaLightbox, {
		props: { open: true, media, allMedia: [media], onClose: vi.fn(), profileOwnerId: 'p-1', onEditPhoto: vi.fn() }
	});
	return screen.findByRole('dialog');
}

describe('an item whose file is missing', () => {
	beforeEach(() => {
		auth.phase = 'open';
		isMissing.mockReset();
	});

	it('is said to be missing when its image fails to load', async () => {
		isMissing.mockResolvedValue(true);
		const dialog = await openViewer(photo);
		expect(isMissing).not.toHaveBeenCalled(); // an image is asked for only once, unless it fails
		await fireEvent.error(within(dialog).getByRole('img', { name: 'Reunion' }));
		expect((await within(dialog).findByText(MISSING)).textContent).toMatch(/Uploading the same file again/);
		expect(within(dialog).queryByRole('img', { name: 'Reunion' })).toBeNull();
		for (const name of ['Tag people', 'Edit photo']) {
			expect(within(dialog).queryByRole('button', { name })).toBeNull();
		}
	});

	it('is said to be missing in place of a link to open it', async () => {
		isMissing.mockResolvedValue(true);
		const dialog = await openViewer(pdf);
		expect(await within(dialog).findByText(MISSING)).toBeTruthy();
		expect(within(dialog).queryByRole('link', { name: /View PDF/ })).toBeNull();
	});

	it('is not said to be missing when the image fails for another reason', async () => {
		isMissing.mockResolvedValue(false);
		const dialog = await openViewer(photo);
		await fireEvent.error(within(dialog).getByRole('img', { name: 'Reunion' }));
		await waitFor(() => expect(isMissing).toHaveBeenCalledWith('m-1'));
		expect(within(dialog).queryByText(MISSING)).toBeNull();
	});

	it('is not said to be missing when the server cannot be asked', async () => {
		isMissing.mockRejectedValue(new TypeError('offline'));
		const dialog = await openViewer(pdf);
		expect(within(dialog).getByRole('link', { name: /View PDF/ })).toBeTruthy();
		expect(within(dialog).queryByText(MISSING)).toBeNull();
	});

	it('does not say it of the item shown next, nor of a late answer', async () => {
		let answer: (missing: boolean) => void = () => {};
		isMissing.mockImplementation((id) => (id === 'm-1' ? new Promise((resolve) => (answer = resolve)) : Promise.resolve(false)));
		const props = { open: true, media: photo, allMedia: [photo, pdf], onClose: vi.fn() };
		const { rerender } = render(MediaLightbox, { props });
		const dialog = await screen.findByRole('dialog');
		await fireEvent.error(within(dialog).getByRole('img', { name: 'Reunion' }));
		await rerender({ ...props, media: pdf });
		await within(dialog).findByRole('link', { name: /View PDF/ });
		answer(true);
		await Promise.resolve();
		expect(within(dialog).queryByText(MISSING)).toBeNull();
	});
});
