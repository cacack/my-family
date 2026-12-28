/**
 * TIFF scans upload through the form, and the viewer shows them by their
 * thumbnail as a download, since Chrome and Firefox cannot draw a TIFF (#2038).
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/svelte';
import MediaLightbox from './MediaLightbox.svelte';
import MediaUpload from './MediaUpload.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: { id: null } }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			uploadPersonMedia: vi.fn(),
			listMediaTags: vi.fn().mockResolvedValue([]),
			getMediaContentUrl: (id: string) => `/api/v1/media/${id}/content`,
			getMediaThumbnailUrl: (id: string) => `/api/v1/media/${id}/thumbnail`
		}
	};
});

const jpeg: Media = {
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
const tiff: Media = { ...jpeg, id: 'm-2', title: 'Census 1900', mime_type: 'image/tiff', filename: 'census-1900.tif' };

const PHOTO_ACTIONS = ['Tag people', 'Make profile photo', 'Edit photo'];

async function openViewer(media: Media) {
	render(MediaLightbox, {
		props: { open: true, media, allMedia: [media], onClose: vi.fn(), profileOwnerId: 'p-1', onEditPhoto: vi.fn() }
	});
	return screen.findByRole('dialog');
}

describe('a TIFF in the viewer', () => {
	beforeEach(() => {
		auth.phase = 'open';
	});

	it('shows its thumbnail and a download, not the file as an image', async () => {
		const dialog = await openViewer(tiff);
		expect(dialog.querySelector('img.media-image')).toBeNull();
		const preview = within(dialog).getByRole('img', { name: 'Census 1900' }) as HTMLImageElement;
		expect(preview.getAttribute('src')).toBe('/api/v1/media/m-2/thumbnail');
		expect(within(dialog).getByRole('link', { name: /Download File/ }).getAttribute('href')).toBe(
			'/api/v1/media/m-2/content'
		);
	});

	it('offers no tagging, photo editing or profile photo', async () => {
		const dialog = await openViewer(tiff);
		for (const name of PHOTO_ACTIONS) {
			expect(within(dialog).queryByRole('button', { name })).toBeNull();
		}
	});

	it('still lets a TIFF already chosen as the profile photo be cleared', async () => {
		const dialog = await openViewer({ ...tiff, profile_photo: true });
		expect(within(dialog).getByRole('button', { name: 'Clear profile photo' })).toBeTruthy();
		expect(within(dialog).queryByRole('button', { name: 'Make profile photo' })).toBeNull();
	});

	// The API reports the type of the library's file, whatever the GEDCOM says (#2261).
	it.each(['application/pdf', 'application/octet-stream'])('offers none on a media library file of type %s', async (mime_type) => {
		const dialog = await openViewer({ ...jpeg, mime_type, has_thumbnail: false, from_library: true, files: [{ path: 'reunion.jpg' }] });
		for (const name of PHOTO_ACTIONS) {
			expect(within(dialog).queryByRole('button', { name })).toBeNull();
		}
	});

	it('offers them on a media library JPEG whatever its path says', async () => {
		const dialog = await openViewer({ ...jpeg, filename: 'a.jfif', from_library: true, files: [{ path: 'a.jfif' }] });
		for (const name of PHOTO_ACTIONS) {
			expect(within(dialog).getByRole('button', { name })).toBeTruthy();
		}
	});

	it('lets one be picked to attach where the system knows no TIFF type (#2087)', async () => {
		await openViewer({ ...tiff, mime_type: '', has_content: false, has_thumbnail: false, files: [{ path: 'scan.tif' }] });
		const accept = document.querySelector<HTMLInputElement>('input[type="file"]')?.accept.split(',');
		expect(accept).toEqual(expect.arrayContaining(['image/tiff', '.tif', '.tiff']));
	});

	it('still offers them on a JPEG', async () => {
		const dialog = await openViewer(jpeg);
		for (const name of PHOTO_ACTIONS) {
			expect(within(dialog).getByRole('button', { name })).toBeTruthy();
		}
	});
});

describe('uploading a TIFF', () => {
	it('accepts a .tif file as a photo that cannot be edited', async () => {
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		expect(input.accept.split(',')).toEqual(expect.arrayContaining(['image/tiff', '.tif', '.tiff']));

		const file = new File(['II*\0'], 'smith-john_census_1900.tif', { type: 'image/tiff' });
		await fireEvent.change(input, { target: { files: [file] } });

		expect(await screen.findByDisplayValue('smith-john_census_1900')).toBeTruthy();
		expect(screen.queryByRole('alert')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit photo' })).toBeNull();
	});

	it.each([
		['scan.tif', ''],
		['scan.tiff', ''],
		['scan.tif', 'image/x-tiff'],
		['scan.tiff', 'image/x-tiff'],
		['SCAN.TIF', '']
	])('uploads %s reported as type "%s" as a photo that cannot be edited (#2087)', async (name, type) => {
		const upload = vi.mocked(apiModule.api.uploadPersonMedia);
		upload.mockReset().mockResolvedValue(tiff);
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		const file = new File(['II*\0'], name, { type });
		await fireEvent.change(container.querySelector('input[type="file"]')!, { target: { files: [file] } });

		const title = name.replace(/\.[^.]+$/, '');
		expect(await screen.findByDisplayValue(title)).toBeTruthy();
		expect(screen.queryByText(/File type not supported/)).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit photo' })).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'Upload' }));
		expect(await screen.findByText('Media uploaded successfully!')).toBeTruthy();
		expect(upload.mock.calls).toEqual([['p1', file, title, undefined, 'photo']]);
	});

	it.each([
		['notes.exe', ''],
		['scan.tif.exe', ''],
		['notes.tif', 'application/x-msdownload']
	])('refuses %s reported as type "%s"', async (name, type) => {
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		const file = new File(['MZ'], name, { type });
		await fireEvent.change(container.querySelector('input[type="file"]')!, { target: { files: [file] } });

		expect((await screen.findByRole('alert')).textContent).toContain('File type not supported');
		expect(screen.queryByRole('button', { name: 'Upload' })).toBeNull();
	});
});
