/**
 * The viewer pages through the files of an imported record that names several
 * (#2250), by button and keyboard, and says which are not stored.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import MediaLightbox from './MediaLightbox.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media, MediaTag } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: { id: null } }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getMedia: vi.fn(),
			listMediaTags: vi.fn(),
			listMediaLinks: vi.fn().mockResolvedValue([]),
			isMediaFileMissing: vi.fn().mockResolvedValue(false),
			getMediaContentUrl: actual.api.getMediaContentUrl.bind(actual.api),
			getMediaThumbnailUrl: actual.api.getMediaThumbnailUrl.bind(actual.api)
		}
	};
});

const getMedia = vi.mocked(apiModule.api.getMedia);

/** As a list gives it: the later files' names, but not whether they are there. */
const letter: Media = {
	id: 'm-1',
	entity_type: 'person',
	entity_id: 'p-1',
	title: 'Letter',
	mime_type: 'image/jpeg',
	filename: 'p1.jpg',
	file_size: 2048,
	has_content: true,
	has_thumbnail: true,
	from_library: true,
	version: 1,
	created_at: '2026-01-01T00:00:00Z',
	files: [
		{ path: 'letter/p1.jpg', title: 'Letter' },
		{ path: 'letter/p2.jpg', title: 'Second page' },
		{ path: 'letter/p3.pdf' },
		{ path: 'letter/p4.tif', title: 'Envelope' }
	]
};
const image = { has_content: true, has_thumbnail: true, mime_type: 'image/jpeg', file_size: 1024 };
const letterRead: Media = {
	...letter,
	files: [
		{ ...letter.files![0], ...image, filename: 'p1.jpg' },
		{ ...letter.files![1], has_content: false },
		{ ...letter.files![2], ...image, has_thumbnail: false, mime_type: 'application/pdf', filename: 'p3.pdf' },
		{ ...letter.files![3], ...image, mime_type: 'image/tiff', filename: 'p4.tif' }
	]
};
const photo: Media = { ...letter, id: 'm-2', title: 'Reunion', files: [{ path: 'reunion.jpg' }] };

async function openViewer(media = letter, allMedia = [letter, photo]) {
	render(MediaLightbox, {
		props: { open: true, media: { ...media }, allMedia, onClose: vi.fn(), profileOwnerId: 'p-1', onEditPhoto: vi.fn() }
	});
	const dialog = within(await screen.findByRole('dialog'));
	return { dialog, next: () => fireEvent.click(dialog.getByRole('button', { name: 'Next file' })) };
}

describe('an item of several files', () => {
	beforeEach(() => {
		auth.phase = 'open';
		getMedia.mockReset().mockResolvedValue(letterRead);
		vi.mocked(apiModule.api.listMediaTags).mockReset().mockResolvedValue([]);
	});

	it('pages through them in order by button, each with its own title', async () => {
		const { dialog, next } = await openViewer();
		expect(dialog.getByText('File 1 of 4').textContent).toContain('Letter');
		expect(dialog.getByRole('img', { name: 'Letter' }).getAttribute('src')).toBe('/api/v1/media/m-1/content?library=1');
		await waitFor(() => expect(getMedia).toHaveBeenCalledWith('m-1'));

		await next();
		expect(dialog.getByText('File 2 of 4').textContent).toContain('Second page');
		expect(await dialog.findByText(/^File not stored/)).toBeDefined();
		expect(dialog.getByText('letter/p2.jpg')).toBeDefined();
		expect(dialog.queryByRole('img', { name: 'Letter' })).toBeNull();

		await next();
		expect(dialog.getByText('File 3 of 4').textContent?.trim()).toBe('File 3 of 4');
		expect(dialog.getByRole('link', { name: /View PDF/ }).getAttribute('href')).toBe('/api/v1/media/m-1/content?file=3');

		await next();
		expect(dialog.getByText('File 4 of 4').textContent).toContain('Envelope');
		expect(dialog.getByRole('img', { name: 'Envelope' }).getAttribute('src')).toBe('/api/v1/media/m-1/thumbnail?file=4');
		const download = dialog.getByRole('link', { name: /Download File/ });
		expect([download.getAttribute('href'), download.getAttribute('download')]).toEqual(['/api/v1/media/m-1/content?file=4', 'p4.tif']);

		// The last page: Next stays, with its focus, and does nothing.
		expect(dialog.getByRole('button', { name: 'Next file' }).getAttribute('aria-disabled')).toBe('true');
		await next();
		expect(dialog.getByText('File 4 of 4')).toBeDefined();
		await fireEvent.click(dialog.getByRole('button', { name: 'Previous file' }));
		expect(dialog.getByText('File 3 of 4')).toBeDefined();
	});

	it('draws the pager with icons from the icon set (DESIGN.md, Icons)', async () => {
		const { dialog } = await openViewer();
		for (const [name, icon] of [['Previous file', 'lucide-chevron-left'], ['Next file', 'lucide-chevron-right']]) {
			const svg = dialog.getByRole('button', { name }).querySelector('svg');
			expect(svg?.classList.contains(icon), name).toBe(true);
			expect(svg?.getAttribute('aria-hidden')).toBe('true');
		}
	});

	it('drops a late reply to an earlier read of the same item', async () => {
		const there: Media = { ...letter, files: [letterRead.files![0], { ...letter.files![1], ...image, filename: 'p2.jpg' }] };
		let answerSecond = (_: Media) => {};
		getMedia
			.mockResolvedValueOnce(there)
			.mockReturnValueOnce(new Promise<Media>((resolve) => (answerSecond = resolve)));
		const { dialog, next } = await openViewer();
		await next();
		const page = await dialog.findByRole('img', { name: 'Second page' });
		await fireEvent.error(page);
		await fireEvent.error(page);
		expect(await dialog.findByText(/^File not stored/)).toBeDefined();
		expect(getMedia).toHaveBeenCalledTimes(3);

		// The second read's lookup timed out: it does not say which files are there.
		answerSecond(letter);
		await new Promise((resolve) => setTimeout(resolve));
		expect(dialog.getByText(/^File not stored/)).toBeDefined();
		expect(dialog.queryByRole('button', { name: 'Retry' })).toBeNull();
	});

	it('pages by Page Up and Page Down', async () => {
		const { dialog } = await openViewer();
		await fireEvent.keyDown(window, { key: 'PageUp' });
		expect(dialog.getByText('File 1 of 4')).toBeDefined();
		await fireEvent.keyDown(window, { key: 'PageDown' });
		await fireEvent.keyDown(window, { key: 'PageDown' });
		expect(dialog.getByText('File 3 of 4')).toBeDefined();
		await fireEvent.keyDown(window, { key: 'PageUp' });
		expect(dialog.getByText('File 2 of 4')).toBeDefined();
	});

	it('does not page while the details are edited', async () => {
		const { dialog } = await openViewer();
		await fireEvent.click(dialog.getByRole('button', { name: 'Edit details' }));
		expect(dialog.queryByRole('button', { name: 'Next file' })).toBeNull();
		await fireEvent.keyDown(window, { key: 'PageDown' });
		await fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
		expect(dialog.getByText('File 1 of 4')).toBeDefined();
	});

	it('opens the later files of an item whose first is not stored, and offers to attach only the first', async () => {
		const missing: Media = { ...letter, has_content: false, has_thumbnail: false, from_library: undefined };
		const { dialog, next } = await openViewer(missing, [missing]);
		expect(dialog.getByText(/^File not stored/)).toBeDefined();
		expect(dialog.getByRole('button', { name: 'Attach file' })).toBeDefined();
		await next();
		expect(await dialog.findByText('letter/p2.jpg')).toBeDefined();
		expect(dialog.queryByRole('button', { name: 'Attach file' })).toBeNull();
		await next();
		expect(dialog.getByRole('link', { name: /View PDF/ })).toBeDefined();
	});

	it('keeps tags and photo actions to the first file', async () => {
		vi.mocked(apiModule.api.listMediaTags).mockResolvedValue([{ id: 't-1' } as MediaTag]);
		const { dialog, next } = await openViewer();
		const actions = ['Tag people', 'Edit photo', 'Make profile photo', 'Attach file', 'Hide names'];
		for (const name of actions) expect(await dialog.findByRole('button', { name })).toBeDefined();
		await next();
		for (const name of actions) expect(dialog.queryByRole('button', { name })).toBeNull();
		expect(dialog.getByRole('button', { name: 'Mark private' })).toBeDefined();
	});

	it('offers to read the files again when that failed', async () => {
		getMedia.mockRejectedValueOnce({ message: 'Server unavailable' });
		const { dialog, next } = await openViewer();
		await next();
		expect((await dialog.findByRole('alert')).textContent).toContain('Server unavailable');
		await fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
		expect(await dialog.findByText(/^File not stored/)).toBeDefined();
		await waitFor(() => expect(document.activeElement).toBe(dialog.getByRole('button', { name: 'Previous file' })));
	});

	it('says a file is not stored when it goes while the viewer is open', async () => {
		const both = { ...letterRead, files: letterRead.files!.map((f) => ({ ...f, ...image })) };
		getMedia.mockResolvedValueOnce(both);
		const { dialog, next } = await openViewer();
		await next();
		const page = await dialog.findByRole('img', { name: 'Second page' });
		expect(page.getAttribute('src')).toBe('/api/v1/media/m-1/content?file=2');
		await fireEvent.error(page);
		expect(await dialog.findByText(/^File not stored/)).toBeDefined();
	});

	it('offers to look again for a file the server could not say is there', async () => {
		const unanswered = { ...letterRead, files: letterRead.files!.map((f, i) => (i === 1 ? letter.files![1] : f)) };
		getMedia.mockResolvedValueOnce(unanswered).mockResolvedValueOnce(unanswered);
		const { dialog, next } = await openViewer();
		await next();
		expect((await dialog.findByRole('alert')).textContent).toContain('did not answer in time');
		expect(dialog.queryByText(/^File not stored/)).toBeNull();
		await fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
		await waitFor(() => expect(getMedia).toHaveBeenCalledTimes(2));
		expect(dialog.getByRole('alert')).toBeDefined();
		await fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
		expect(await dialog.findByText(/^File not stored/)).toBeDefined();
	});

	it('offers a retry when a file fails to load and so does reading the files again', async () => {
		const both = { ...letterRead, files: letterRead.files!.map((f) => ({ ...f, ...image })) };
		getMedia.mockResolvedValueOnce(both).mockRejectedValueOnce({ message: 'Server unavailable' });
		const { dialog, next } = await openViewer();
		await next();
		await fireEvent.error(await dialog.findByRole('img', { name: 'Second page' }));
		expect((await dialog.findByRole('alert')).textContent).toContain('Server unavailable');
		expect(dialog.getByRole('button', { name: 'Retry' })).toBeDefined();
	});

	it('does not read the files of an item with one', async () => {
		await openViewer(photo, [photo]);
		expect(getMedia).not.toHaveBeenCalled();
	});
});
