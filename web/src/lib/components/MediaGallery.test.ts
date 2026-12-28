import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, within, waitFor } from '@testing-library/svelte';
import MediaGallery from './MediaGallery.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media, MediaTag } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';
import { DISCARD_EDITS_PROMPT } from '#lib/utils/saveConflict.svelte.js';

const branchState = vi.hoisted(() => ({ id: null as string | null }));
vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: branchState }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			listPersonMedia: vi.fn(),
			listFamilyMedia: vi.fn(),
			listSourceMedia: vi.fn(),
			uploadPersonMedia: vi.fn(),
			uploadFamilyMedia: vi.fn(),
			uploadSourceMedia: vi.fn(),
			updateMedia: vi.fn(),
			deleteMedia: vi.fn(),
			attachMediaContent: vi.fn(),
			getMedia: vi.fn(),
			listMediaTags: vi.fn(async () => []),
			listMediaLinks: vi.fn(async () => []),
			linkMedia: vi.fn(),
			getMediaThumbnailUrl: (id: string) => `/api/v1/media/${id}/thumbnail`,
			getMediaContentUrl: (id: string, fromLibrary?: boolean) => `/api/v1/media/${id}/content${fromLibrary ? '?library=1' : ''}`
		}
	};
});

function media(overrides: Partial<Media>): Media {
	return {
		id: 'm-1',
		entity_type: 'person',
		entity_id: 'p-1',
		title: 'Portrait',
		mime_type: 'image/jpeg',
		filename: 'portrait.jpg',
		file_size: 2048,
		has_content: true,
		has_thumbnail: true,
		version: 1,
		created_at: '2026-01-01T00:00:00Z',
		...overrides
	};
}

// A GEDCOM-imported item names its file but stores no content (#1477).
const reference = media({
	id: 'm-ref',
	title: 'Wedding',
	filename: '',
	file_size: 0,
	has_content: false,
	has_thumbnail: false,
	files: [{ path: 'photos/wedding.jpg', format: 'image/jpeg' }]
});

function list(items: Media[]) {
	vi.mocked(apiModule.api.listPersonMedia).mockResolvedValue({ items, total: items.length });
}

describe('MediaGallery', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
	});

	it('shows the file icon for an image that cannot be loaded (#100)', async () => {
		const tag = { left: 0, top: 0, width: 10, height: 10 } as MediaTag;
		list([media({}), media({ id: 'm-face', title: 'Group', tag })]);
		const { container } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
		await screen.findByRole('button', { name: 'View Portrait' });
		for (const img of container.querySelectorAll('.gallery-grid img')) await fireEvent.error(img);
		await waitFor(() => expect(container.querySelectorAll('.gallery-grid img')).toHaveLength(0));
		expect(container.querySelectorAll('.thumbnail-placeholder')).toHaveLength(2);
	});

	it('shows a reference-only item as a placeholder with its title and path, not an image', async () => {
		list([reference]);
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

		const card = await screen.findByRole('button', { name: /^View Wedding photos\/wedding\.jpg File not stored$/ });
		expect(within(card).getByText('Wedding')).toBeDefined();
		expect(within(card).getByText('photos/wedding.jpg')).toBeDefined();
		expect(within(card).getByText('File not stored')).toBeDefined();
		expect(card.querySelector('img')).toBeNull();
		expect(screen.getByRole('link', { name: 'All media without files' }).getAttribute('href')).toBe('/media/awaiting-file');
	});

	it('shows an uploaded item with a thumbnail as its image', async () => {
		list([media({})]);
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

		const card = await screen.findByRole('button', { name: 'View Portrait' });
		expect(card.querySelector('img')?.getAttribute('src')).toBe('/api/v1/media/m-1/thumbnail');
		expect(within(card).queryByText('File not stored')).toBeNull();
		expect(screen.queryByRole('link', { name: 'All media without files' })).toBeNull();
	});

	it('opens a reference-only item without loading or offering its content', async () => {
		list([reference]);
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

		await fireEvent.click(await screen.findByRole('button', { name: /^View Wedding photos\/wedding\.jpg File not stored$/ }));

		const dialog = await screen.findByRole('dialog');
		expect(within(dialog).getByText('photos/wedding.jpg')).toBeDefined();
		expect(within(dialog).getByText('Not stored (reference only)')).toBeDefined();
		expect(dialog.querySelector('img')).toBeNull();
		expect(dialog.querySelector('a[href*="/content"]')).toBeNull();
	});

	it('shows a reference whose FILE lines repeat a path or omit it', async () => {
		list([
			media({
				...reference,
				files: [
					{ path: 'photos/wedding.jpg', format: 'image/jpeg' },
					{ path: 'photos/wedding.jpg', format: 'image/png' },
					{ format: 'image/jpeg' },
					{ format: 'image/png' }
				]
			})
		]);
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

		const card = await screen.findByRole('button', { name: /^View Wedding/ });
		expect(within(card).getAllByText('photos/wedding.jpg')).toHaveLength(1);
		expect(within(card).getByText('First of 4 files not stored')).toBeDefined();

		await fireEvent.click(card);
		const dialog = await screen.findByRole('dialog');
		expect(within(dialog).getByText('File 1 of 4')).toBeDefined();
		expect(within(dialog).getAllByText('photos/wedding.jpg')).toHaveLength(1);
	});

	it('shows an item of several files once, with their number', async () => {
		list([media({ files: [{ path: 'a.jpg' }, { path: 'b.jpg' }, { path: 'c.jpg' }] }), media({ id: 'm-2', title: 'Letter', files: [{ path: 'd.jpg' }] })]);
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

		expect(await screen.findAllByRole('button', { name: 'View Portrait' })).toHaveLength(1);
		expect(screen.getByText('3 files')).toBeDefined();
		expect(screen.queryAllByText(/^\d+ files?$/)).toHaveLength(1);
	});

	it('keeps the arrow keys for the items, each opening at its first file', async () => {
		const several = media({ files: [{ path: 'a.jpg' }, { path: 'b.jpg' }] });
		list([several, media({ id: 'm-2', title: 'Letter' }), media({ id: 'm-3', title: 'Deed' })]);
		vi.mocked(apiModule.api.getMedia).mockResolvedValue({ ...several, files: [{ has_content: true }, { has_content: false }] });
		render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
		await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
		const dialog = within(await screen.findByRole('dialog'));
		const press = (key: string) => fireEvent.keyDown(window, { key });

		await press('PageDown');
		expect(dialog.getByText('File 2 of 2')).toBeDefined();
		await press('ArrowRight');
		expect(dialog.getByRole('heading', { name: 'Letter' })).toBeDefined();
		expect(dialog.queryByText(/^File \d of/)).toBeNull();
		await press('ArrowRight');
		expect(dialog.getByRole('heading', { name: 'Deed' })).toBeDefined();
		await press('ArrowLeft');
		await press('ArrowLeft');
		expect(dialog.getByRole('heading', { name: 'Portrait' })).toBeDefined();
		expect(dialog.getByText('File 1 of 2')).toBeDefined();
	});

	describe('the private mark (#1413)', () => {
		async function openPortrait(item: Media) {
			list([item]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			return screen.findByRole('dialog');
		}

		it('marks a private item in the gallery with a named badge', async () => {
			list([media({ private: true }), media({ id: 'm-2', title: 'Letter' })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			expect(await screen.findAllByRole('img', { name: 'Private media item' })).toHaveLength(1);
		});

		it('marks an item private from its lightbox and shows the badge', async () => {
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(media({ private: true, version: 2 }));
			const dialog = await openPortrait(media({}));
			expect(within(dialog).getByText('Not private')).toBeDefined();

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Mark private' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', { private: true, version: 1 });
			expect(await within(dialog).findByRole('button', { name: 'Unmark private' })).toBeDefined();
			expect(within(dialog).getByText(/^Private: viewers and visitors do not see it$/)).toBeDefined();
			expect(screen.getByRole('img', { name: 'Private media item' })).toBeDefined();
		});

		it('unmarks a private item with its current version', async () => {
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(media({ private: false, version: 4 }));
			const dialog = await openPortrait(media({ private: true, version: 3 }));

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Unmark private' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', { private: false, version: 3 });
			expect(await within(dialog).findByRole('button', { name: 'Mark private' })).toBeDefined();
			expect(screen.queryByRole('img', { name: 'Private media item' })).toBeNull();
		});

		it('reloads a stale item and resends the same mark on Try again', async () => {
			vi.mocked(apiModule.api.updateMedia).mockRejectedValueOnce({
				status: 409,
				code: 'VERSION_CONFLICT',
				message: 'version conflict'
			});
			vi.mocked(apiModule.api.getMedia).mockResolvedValue(media({ version: 5 }));
			vi.mocked(apiModule.api.updateMedia).mockResolvedValueOnce(media({ private: true, version: 6 }));
			const dialog = await openPortrait(media({}));

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Mark private' }));
			expect((await within(dialog).findByRole('alert')).textContent).toMatch(/changed elsewhere/);

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Try again: mark private' }));
			expect(apiModule.api.updateMedia).toHaveBeenLastCalledWith('m-1', { private: true, version: 5 });
			expect(await within(dialog).findByRole('button', { name: 'Unmark private' })).toBeDefined();
			expect(within(dialog).queryByRole('button', { name: /^Try again/ })).toBeNull();
		});

		it('resends the mark when a grouped copy failed after this item was saved', async () => {
			// The item itself was saved private before a grouped copy conflicted,
			// so the reload shows it private; Try again must still send the mark.
			vi.mocked(apiModule.api.updateMedia).mockRejectedValueOnce({
				status: 409,
				code: 'VERSION_CONFLICT',
				message: 'version conflict'
			});
			vi.mocked(apiModule.api.getMedia).mockResolvedValue(media({ private: true, version: 2 }));
			vi.mocked(apiModule.api.updateMedia).mockResolvedValueOnce(media({ private: true, version: 2 }));
			const dialog = await openPortrait(media({}));

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Mark private' }));
			await fireEvent.click(await within(dialog).findByRole('button', { name: 'Try again: mark private' }));

			expect(apiModule.api.updateMedia).toHaveBeenLastCalledWith('m-1', { private: true, version: 2 });
		});

		it('shows a refusal in the lightbox', async () => {
			vi.mocked(apiModule.api.updateMedia).mockRejectedValue({ status: 403, message: 'Not allowed' });
			const dialog = await openPortrait(media({}));

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Mark private' }));

			expect((await within(dialog).findByRole('alert')).textContent).toBe('Not allowed');
		});
	});
	describe('editing the details (#1107)', () => {
		async function open(item: Media, name: string | RegExp) {
			list([item]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name }));
			return screen.findByRole('dialog');
		}

		async function fill(dialog: HTMLElement, title: string, description: string, type: string) {
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit details' }));
			await fireEvent.input(within(dialog).getByRole('textbox', { name: /^Title/ }), { target: { value: title } });
			await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Description' }), {
				target: { value: description }
			});
			await fireEvent.change(within(dialog).getByRole('combobox', { name: 'Type' }), { target: { value: type } });
		}

		it('saves a new title, description and type with the item version', async () => {
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(
				media({ title: 'Grandma, 1920', description: 'On the porch', media_type: 'document', version: 3 })
			);
			const dialog = await open(media({ media_type: 'photo', version: 2 }), 'View Portrait');

			await fill(dialog, 'Grandma, 1920', 'On the porch', 'document');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', {
				title: 'Grandma, 1920',
				description: 'On the porch',
				media_type: 'document',
				version: 2
			});
			expect(await within(dialog).findByRole('heading', { name: 'Grandma, 1920' })).toBeDefined();
			expect(within(dialog).getByText('On the porch')).toBeDefined();
			expect(within(dialog).getByText('document')).toBeDefined();
			expect(within(dialog).queryByRole('form', { name: 'Edit details' })).toBeNull();
			expect(screen.getByRole('button', { name: 'View Grandma, 1920' })).toBeDefined();
		});

		it('edits a GEDCOM-imported reference, which has no file', async () => {
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(
				media({ ...reference, title: 'Wedding, 1890', media_type: 'certificate', version: 2 })
			);
			const dialog = await open(reference, /^View Wedding/);

			await fill(dialog, 'Wedding, 1890', '', 'certificate');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-ref', {
				title: 'Wedding, 1890',
				description: null,
				media_type: 'certificate',
				version: 1
			});
			expect(await within(dialog).findByRole('heading', { name: 'Wedding, 1890' })).toBeDefined();
			expect(within(dialog).getByText('Not stored (reference only)')).toBeDefined();
			expect(screen.getByRole('button', { name: /^View Wedding, 1890 photos\/wedding\.jpg/ })).toBeDefined();
		});

		it('keeps what was typed after a stale save and resends it on Try again', async () => {
			vi.mocked(apiModule.api.updateMedia).mockRejectedValueOnce({
				status: 409,
				code: 'VERSION_CONFLICT',
				message: 'version conflict'
			});
			vi.mocked(apiModule.api.getMedia).mockResolvedValue(media({ title: 'Portrait (edited elsewhere)', version: 5 }));
			vi.mocked(apiModule.api.updateMedia).mockResolvedValueOnce(media({ title: 'Grandma', version: 6 }));
			const dialog = await open(media({}), 'View Portrait');

			await fill(dialog, 'Grandma', 'On the porch', 'photo');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

			expect((await within(dialog).findByRole('alert')).textContent).toMatch(/changed elsewhere/);
			expect((within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement).value).toBe('Grandma');
			expect((within(dialog).getByRole('textbox', { name: 'Description' }) as HTMLTextAreaElement).value).toBe(
				'On the porch'
			);

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Try again' }));
			expect(apiModule.api.updateMedia).toHaveBeenLastCalledWith('m-1', {
				title: 'Grandma',
				description: 'On the porch',
				media_type: 'photo',
				version: 5
			});
			expect(await within(dialog).findByRole('heading', { name: 'Grandma' })).toBeDefined();
			expect(within(dialog).queryByRole('button', { name: 'Try again' })).toBeNull();
		});

		it('shows a refusal and keeps the form', async () => {
			vi.mocked(apiModule.api.updateMedia).mockRejectedValue({ status: 400, message: 'title too long' });
			const dialog = await open(media({}), 'View Portrait');

			await fill(dialog, 'Grandma', '', 'photo');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

			expect((await within(dialog).findByRole('alert')).textContent).toBe('title too long');
			expect((within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement).value).toBe('Grandma');
		});

		it('counts the title in characters, as the backend does (#1905)', async () => {
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(media({ title: '😀'.repeat(500), version: 3 }));
			const dialog = await open(media({ version: 2 }), 'View Portrait');
			const save = () => within(dialog).getByRole('button', { name: 'Save' }) as HTMLButtonElement;

			await fill(dialog, '😀'.repeat(501), '', 'photo');
			expect(save().disabled).toBe(true);
			expect(within(dialog).getByRole('alert').textContent).toBe('Title is 501 characters; the limit is 500.');

			// 500 emoji are 1000 UTF-16 code units, which maxlength="500" refused.
			await fireEvent.input(within(dialog).getByRole('textbox', { name: /^Title/ }), {
				target: { value: '😀'.repeat(500) }
			});
			expect(within(dialog).queryByRole('alert')).toBeNull();
			await fireEvent.click(save());
			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', expect.objectContaining({ title: '😀'.repeat(500) }));
		});

		it('leaves the item unchanged on Cancel', async () => {
			const dialog = await open(media({}), 'View Portrait');

			await fill(dialog, 'Grandma', '', 'photo');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

			expect(apiModule.api.updateMedia).not.toHaveBeenCalled();
			expect(within(dialog).getByRole('heading', { name: 'Portrait' })).toBeDefined();
			expect(within(dialog).getByRole('button', { name: 'Edit details' })).toBeDefined();
		});

		describe('closing with the form open (#1749)', () => {
			const closers = [
				['Escape', (dialog: HTMLElement) => fireEvent.keyDown(dialog, { key: 'Escape' })],
				[
					'the close button',
					(dialog: HTMLElement) => fireEvent.click(within(dialog).getByRole('button', { name: 'Close lightbox' }))
				],
				[
					'a click outside',
					// Off the content's box, which jsdom lays out at 0,0; the dialog
					// waits 10ms before it treats a pointerdown as outside.
					async () => {
						await fireEvent.pointerDown(document.body, { button: 0, clientX: 10, clientY: 10 });
						await new Promise((r) => setTimeout(r, 20));
					}
				]
			] as const;

			it.each(closers)('asks before %s drops typed edits, and keeps them on Keep editing', async (_, close) => {
				const dialog = await open(media({}), 'View Portrait');
				await fill(dialog, 'Grandma', 'On the porch', 'photo');

				await close(dialog);
				const prompt = await screen.findByRole('alertdialog');
				expect(within(prompt).getByText(DISCARD_EDITS_PROMPT)).toBeDefined();

				await fireEvent.click(within(prompt).getByRole('button', { name: 'Keep editing' }));
				await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
				expect(screen.getByRole('dialog')).toBe(dialog);
				expect((within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement).value).toBe('Grandma');
				expect((within(dialog).getByRole('textbox', { name: 'Description' }) as HTMLTextAreaElement).value).toBe(
					'On the porch'
				);
			});

			it.each(closers)('closes on %s without asking when nothing was changed', async (_, close) => {
				const dialog = await open(media({}), 'View Portrait');
				await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit details' }));

				await close(dialog);

				expect(screen.queryByRole('alertdialog')).toBeNull();
				await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
			});

			it('closes and drops the edits on Discard', async () => {
				const dialog = await open(media({}), 'View Portrait');
				await fill(dialog, 'Grandma', '', 'photo');

				await fireEvent.click(within(dialog).getByRole('button', { name: 'Close lightbox' }));
				await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard' }));

				await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
				expect(apiModule.api.updateMedia).not.toHaveBeenCalled();
			});

			it.each(closers)('stays open on %s while a save is in flight, without asking', async (_, close) => {
				let resolve!: (m: Media) => void;
				vi.mocked(apiModule.api.updateMedia).mockReturnValue(new Promise((r) => (resolve = r)));
				const dialog = await open(media({}), 'View Portrait');
				await fill(dialog, 'Grandma', '', 'photo');
				await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

				await close(dialog);

				expect(screen.queryByRole('alertdialog')).toBeNull();
				expect(screen.getByRole('dialog')).toBe(dialog);
				resolve(media({ title: 'Grandma', version: 2 }));
				expect(await within(dialog).findByRole('heading', { name: 'Grandma' })).toBeDefined();
			});
		});

		it('disables Cancel while a save is in flight', async () => {
			let resolve!: (m: Media) => void;
			vi.mocked(apiModule.api.updateMedia).mockReturnValue(new Promise((r) => (resolve = r)));
			const dialog = await open(media({}), 'View Portrait');
			await fill(dialog, 'Grandma', '', 'photo');

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
			const cancel = within(dialog).getByRole('button', { name: 'Cancel' }) as HTMLButtonElement;
			expect(cancel.disabled).toBe(true);

			resolve(media({ title: 'Grandma', version: 2 }));
			expect(await within(dialog).findByRole('heading', { name: 'Grandma' })).toBeDefined();
		});

		it('stays on the item while the form is open, even on an arrow key', async () => {
			list([media({}), media({ id: 'm-2', title: 'Wedding day' })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');
			expect(within(dialog).getByRole('button', { name: 'Next media' })).toBeDefined();

			await fill(dialog, 'Grandma', '', 'photo');
			expect(within(dialog).queryByRole('button', { name: 'Next media' })).toBeNull();
			await fireEvent.keyDown(window, { key: 'ArrowRight' });

			expect(within(dialog).getByRole('heading', { name: 'Portrait' })).toBeDefined();
			expect((within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement).value).toBe('Grandma');
		});

		it('labels an untitled import by its file and saves it still untitled (#1975)', async () => {
			const untitled = media({ ...reference, title: '', version: 2 });
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(
				media({ ...untitled, description: 'A story', version: 3 })
			);
			const dialog = await open(untitled, /^View wedding\.jpg photos\/wedding\.jpg/);

			expect(within(dialog).getByRole('heading', { name: 'wedding.jpg' })).toBeDefined();
			await fill(dialog, '', 'A story', 'document');
			const title = within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement;
			expect(title.value).toBe('');
			expect(title.required).toBe(false);
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-ref', {
				title: '',
				description: 'A story',
				media_type: 'document',
				version: 2
			});
		});

		it('does not save an empty title', async () => {
			const dialog = await open(media({}), 'View Portrait');

			await fill(dialog, '   ', '', 'photo');

			expect((within(dialog).getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true);
		});

		it('is not offered to a viewer', async () => {
			auth.phase = 'visitor';
			const dialog = await open(media({}), 'View Portrait');

			expect(within(dialog).queryByRole('button', { name: 'Edit details' })).toBeNull();
			expect(within(dialog).queryByRole('textbox')).toBeNull();
		});
	});
	describe('attaching a file to a reference (#1504)', () => {
		async function openReference() {
			list([reference]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: /^View Wedding/ }));
			return screen.findByRole('dialog');
		}

		function chooseFile(dialog: HTMLElement, file: File) {
			const input = dialog.querySelector('input[type="file"]') as HTMLInputElement;
			Object.defineProperty(input, 'files', { value: [file], configurable: true });
			return fireEvent.change(input);
		}

		it('attaches a file and then shows the item as its image, not a reference', async () => {
			const attached = media({
				...reference,
				filename: 'wedding.jpg',
				file_size: 2048,
				has_content: true,
				has_thumbnail: true,
				version: 2
			});
			vi.mocked(apiModule.api.attachMediaContent).mockResolvedValue(attached);
			const dialog = await openReference();
			expect(within(dialog).getByRole('button', { name: 'Attach file' })).toBeDefined();

			const file = new File(['jpeg'], 'wedding.jpg', { type: 'image/jpeg' });
			await chooseFile(dialog, file);

			expect(apiModule.api.attachMediaContent).toHaveBeenCalledWith('m-ref', file);
			const img = await within(dialog).findByRole('img', { name: 'Wedding' });
			expect(img.getAttribute('src')).toBe('/api/v1/media/m-ref/content');
			expect(within(dialog).queryByText('Not stored (reference only)')).toBeNull();
			expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull();
			const card = screen.getByRole('button', { name: 'View Wedding' });
			expect(card.querySelector('img')?.getAttribute('src')).toBe('/api/v1/media/m-ref/thumbnail');
		});

		it('shows a refused file and keeps the reference', async () => {
			vi.mocked(apiModule.api.attachMediaContent).mockRejectedValue({
				status: 400,
				message: 'unsupported file type'
			});
			const dialog = await openReference();

			await chooseFile(dialog, new File(['text'], 'notes.txt', { type: 'text/plain' }));

			expect((await within(dialog).findByRole('alert')).textContent).toBe('unsupported file type');
			expect(within(dialog).getByText('Not stored (reference only)')).toBeDefined();
		});

		it('is not offered to a viewer', async () => {
			auth.phase = 'visitor';
			const dialog = await openReference();

			expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull();
			expect(dialog.querySelector('input[type="file"]')).toBeNull();
		});

		it('is not offered on a research branch, as attaching is mainline-only', async () => {
			branchState.id = 'b-1';
			const dialog = await openReference();

			expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull();
		});

		it("replaces the media library's file, whose date is that of the import", async () => {
			const served = media({ ...reference, mime_type: 'image/jpeg', filename: 'a.jpg', has_content: true, has_thumbnail: true, from_library: true });
			vi.mocked(apiModule.api.attachMediaContent).mockResolvedValue({ ...served, from_library: undefined, version: 2 });
			list([served]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Wedding' }));
			const dialog = await screen.findByRole('dialog');
			expect(within(dialog).getByText('Imported')).toBeDefined();
			expect(within(dialog).getByRole('button', { name: 'Attach file' })).toBeDefined();
			const image = () => within(dialog).getByRole('img', { name: 'Wedding' }).getAttribute('src');
			expect(image()).toBe('/api/v1/media/m-ref/content?library=1');

			const file = new File(['jpeg'], 'better.jpg', { type: 'image/jpeg' });
			await chooseFile(dialog, file);

			expect(apiModule.api.attachMediaContent).toHaveBeenCalledWith('m-ref', file);
			await waitFor(() => expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull());
			// Another URL, or the browser would keep showing the library's image.
			expect(image()).toBe('/api/v1/media/m-ref/content');
		});

		it.each(['visitor', 'branch'])("does not offer to replace the media library's file: %s", async (reader) => {
			if (reader === 'visitor') auth.phase = 'visitor';
			else branchState.id = 'b-1';
			list([media({ from_library: true })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');

			expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull();
		});

		it('is not offered for an item that has its file', async () => {
			list([media({})]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');

			expect(within(dialog).queryByRole('button', { name: 'Attach file' })).toBeNull();
		});
	});

	describe('more items than one page (#1745)', () => {
		const items = Array.from({ length: 25 }, (_, i) => media({ id: `m-${i + 1}`, title: `Item ${i + 1}` }));
		const owners = [
			['person', 'p-1', 'listPersonMedia'],
			['family', 'f-1', 'listFamilyMedia'],
			['source', 's-1', 'listSourceMedia']
		] as const;

		function pages(lister: (typeof owners)[number][2], all: Media[]) {
			vi.mocked(apiModule.api[lister]).mockImplementation(async (_id, page) => {
				const offset = page?.offset ?? 0;
				return { items: all.slice(offset, offset + (page?.limit ?? 20)), total: all.length };
			});
		}

		it.each(owners)("reaches all 25 of a %s's items through Show more", async (ownerType, ownerId, lister) => {
			pages(lister, items);
			render(MediaGallery, { props: { ownerType, ownerId } });

			expect(await screen.findByText('Showing 20 of 25')).toBeDefined();
			expect(screen.getAllByRole('listitem')).toHaveLength(20);
			expect(screen.queryByRole('button', { name: 'View Item 21' })).toBeNull();

			await fireEvent.click(screen.getByRole('button', { name: 'Show more' }));

			expect(await screen.findByRole('button', { name: 'View Item 25' })).toBeDefined();
			for (const item of items) {
				expect(screen.getByRole('button', { name: `View ${item.title}` })).toBeDefined();
			}
			expect(apiModule.api[lister]).toHaveBeenLastCalledWith(ownerId, { limit: 20, offset: 20 });
			expect(screen.queryByText(/^Showing/)).toBeNull();
			expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
		});

		it.each(owners)('shows no paging control on a %s with 20 items', async (ownerType, ownerId, lister) => {
			pages(lister, items.slice(0, 20));
			render(MediaGallery, { props: { ownerType, ownerId } });

			expect(await screen.findByRole('button', { name: 'View Item 20' })).toBeDefined();
			expect(screen.queryByText(/^Showing/)).toBeNull();
			expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
		});

		it('counts an upload, so Show more skips the items already shown', async () => {
			const uploaded = media({ id: 'm-new', title: 'certificate' });
			pages('listPersonMedia', items);
			vi.mocked(apiModule.api.uploadPersonMedia).mockImplementation(async () => {
				pages('listPersonMedia', [uploaded, ...items]);
				return uploaded;
			});
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await screen.findByText('Showing 20 of 25');

			const input = document.querySelector('input[type="file"]') as HTMLInputElement;
			const file = new File(['x'], 'certificate.jpg', { type: 'image/jpeg' });
			Object.defineProperty(input, 'files', { value: [file], configurable: true });
			await fireEvent.change(input);
			await fireEvent.click(screen.getByRole('button', { name: 'Upload' }));
			expect(await screen.findByText('Showing 21 of 26')).toBeDefined();

			await fireEvent.click(screen.getByRole('button', { name: 'Show more' }));
			expect(await screen.findByRole('button', { name: 'View Item 25' })).toBeDefined();
			expect(apiModule.api.listPersonMedia).toHaveBeenLastCalledWith('p-1', { limit: 20, offset: 21 });
			expect(screen.getAllByRole('listitem')).toHaveLength(26);
		});

		async function upload() {
			const input = document.querySelector('input[type="file"]') as HTMLInputElement;
			const file = new File(['x'], 'certificate.jpg', { type: 'image/jpeg' });
			Object.defineProperty(input, 'files', { value: [file], configurable: true });
			await fireEvent.change(input);
			await fireEvent.click(screen.getByRole('button', { name: 'Upload' }));
		}

		it('keeps an upload that finishes while an older reload is in flight (#2067)', async () => {
			const shown = media({ id: 'm-a', title: 'Older' });
			const uploaded = media({ id: 'm-new', title: 'certificate' });
			list([shown]);
			const { component } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await screen.findByRole('button', { name: 'View Older' });

			// A reload read before the upload landed; its reply comes last.
			let staleReply!: (page: { items: Media[]; total: number }) => void;
			vi.mocked(apiModule.api.listPersonMedia).mockReturnValueOnce(new Promise((r) => (staleReply = r)));
			component.reload();
			vi.mocked(apiModule.api.listPersonMedia).mockResolvedValue({ items: [uploaded, shown], total: 2 });
			vi.mocked(apiModule.api.uploadPersonMedia).mockResolvedValue(uploaded);
			await upload();
			await screen.findByRole('button', { name: 'View certificate' });
			staleReply({ items: [shown], total: 1 });

			await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(2));
			expect(screen.getAllByRole('button', { name: 'View certificate' })).toHaveLength(1);
			expect(screen.getByRole('button', { name: 'View Older' })).toBeDefined();
		});

		it('does not add an upload twice when a reload already brought it (#2067)', async () => {
			const uploaded = media({ id: 'm-new', title: 'certificate' });
			pages('listPersonMedia', items.slice(0, 20));
			const onMediaAdded = vi.fn();
			const { component } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onMediaAdded } });
			await screen.findByRole('button', { name: 'View Item 20' });

			let uploadReply!: (m: Media) => void;
			vi.mocked(apiModule.api.uploadPersonMedia).mockReturnValue(new Promise((r) => (uploadReply = r)));
			await upload();
			pages('listPersonMedia', [uploaded, ...items.slice(0, 20)]);
			component.reload();
			expect(await screen.findByText('Showing 20 of 21')).toBeDefined();
			uploadReply(uploaded);

			await waitFor(() => expect(onMediaAdded).toHaveBeenCalledWith(uploaded));
			expect(screen.getByText('Showing 20 of 21')).toBeDefined();
			expect(screen.getAllByRole('button', { name: 'View certificate' })).toHaveLength(1);
			expect(screen.queryByRole('alert')).toBeNull();
		});

		it('refuses an upload title the backend would refuse (#1905)', async () => {
			pages('listPersonMedia', items);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await screen.findByText('Showing 20 of 25');

			const input = document.querySelector('input[type="file"]') as HTMLInputElement;
			const file = new File(['x'], 'certificate.jpg', { type: 'image/jpeg' });
			Object.defineProperty(input, 'files', { value: [file], configurable: true });
			await fireEvent.change(input);
			const title = screen.getByRole('textbox', { name: /^Title/ });
			const upload = screen.getByRole('button', { name: 'Upload' }) as HTMLButtonElement;

			await fireEvent.input(title, { target: { value: 'a'.repeat(501) } });
			expect(upload.disabled).toBe(true);
			expect(screen.getByRole('alert').textContent).toBe('Title is 501 characters; the limit is 500.');

			await fireEvent.input(title, { target: { value: '😀'.repeat(500) } });
			expect(upload.disabled).toBe(false);
			expect(screen.queryByRole('alert')).toBeNull();
		});

		it('keeps the items shown when Show more fails, and tries again', async () => {
			pages('listPersonMedia', items);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await screen.findByText('Showing 20 of 25');

			vi.mocked(apiModule.api.listPersonMedia).mockRejectedValueOnce({ message: 'Network down' });
			await fireEvent.click(screen.getByRole('button', { name: 'Show more' }));

			expect((await screen.findByRole('alert')).textContent).toContain('Network down');
			expect(screen.getAllByRole('listitem')).toHaveLength(20);

			await fireEvent.click(screen.getByRole('button', { name: 'Show more' }));
			expect(await screen.findByRole('button', { name: 'View Item 25' })).toBeDefined();
			expect(screen.queryByRole('alert')).toBeNull();
		});

		it('drops a Show more reply for the previous owner once the owner changes', async () => {
			const other = [media({ id: 'b-1', title: 'Other 1' })];
			let release: () => void = () => {};
			vi.mocked(apiModule.api.listPersonMedia).mockImplementation(async (id, page) => {
				const offset = page?.offset ?? 0;
				if (id === 'p-2') return { items: other, total: 1 };
				if (offset > 0) await new Promise<void>((r) => (release = r));
				return { items: items.slice(offset, offset + 20), total: items.length };
			});
			const { rerender } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await screen.findByText('Showing 20 of 25');

			await fireEvent.click(screen.getByRole('button', { name: 'Show more' }));
			await rerender({ ownerType: 'person', ownerId: 'p-2' });
			expect(await screen.findByRole('button', { name: 'View Other 1' })).toBeDefined();

			release();
			await new Promise((r) => setTimeout(r, 0));
			expect(screen.getAllByRole('listitem')).toHaveLength(1);
			expect(screen.queryByRole('button', { name: 'View Item 21' })).toBeNull();
			expect(screen.queryByText(/^Showing/)).toBeNull();
		});
	});

	// GEDCOM import fills these fields from the file, HTML notes included, so
	// markup in them is data: it shows as text and never becomes elements (#1904).
	describe('markup in titles, descriptions and paths (#1904)', () => {
		const title = '<b>Grandma</b> <img src="x" onerror="alert(1)">';
		const description = '<p>On the <script>alert(2)</script>porch</p>';

		function expectNoInjectedMarkup() {
			expect(document.body.querySelector('b, script, p > p, img[onerror]')).toBeNull();
		}

		it('shows an uploaded item title and description as text', async () => {
			list([media({ title, description, mime_type: 'application/octet-stream', filename: '<i>scan</i>.bin', has_thumbnail: false })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const card = await screen.findByRole('button', { name: `View ${title}` });
			expect(within(card).getByText(title)).toBeDefined();
			expect(screen.getByRole('button', { name: `Delete ${title}` })).toBeDefined();
			await fireEvent.click(card);

			const dialog = await screen.findByRole('dialog');
			expect(within(dialog).getByRole('heading', { name: title })).toBeDefined();
			expect(within(dialog).getByText(description).textContent).toBe(description);
			expect(within(dialog).getAllByText('<i>scan</i>.bin')).toHaveLength(2);
			expect(document.body.querySelector('i')).toBeNull();
			expectNoInjectedMarkup();
		});

		it('labels an untitled reference by its path, as text', async () => {
			const path = 'photos/<img src="x" onerror="alert(3)">.jpg';
			list([media({ ...reference, title: '', description, files: [{ path, format: 'image/jpeg' }] })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const label = '<img src="x" onerror="alert(3)">.jpg';
			const card = await screen.findByRole('button', { name: `View ${label} ${path} File not stored` });
			expect(within(card).getByText(label)).toBeDefined();
			expect(within(card).getByText(path)).toBeDefined();
			await fireEvent.click(card);

			const dialog = await screen.findByRole('dialog');
			expect(within(dialog).getByRole('heading', { name: label })).toBeDefined();
			expect(within(dialog).getByText(path)).toBeDefined();
			expect(within(dialog).getByText(description)).toBeDefined();
			expectNoInjectedMarkup();
		});

		it('shows the title as text in the delete confirmation', async () => {
			list([media({ title })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: `Delete ${title}` }));

			const confirm = await screen.findByRole('alertdialog');
			expect(within(confirm).getByText(`Delete "${title}"?`)).toBeDefined();
			expectNoInjectedMarkup();
		});
	});

	describe('the owner (#1505, #1538)', () => {
		it.each([
			['family', 'f-1', 'listFamilyMedia'],
			['source', 's-1', 'listSourceMedia']
		] as const)("lists a %s's media and shows its reference", async (ownerType, ownerId, lister) => {
			vi.mocked(apiModule.api[lister]).mockResolvedValue({ items: [reference], total: 1 });
			render(MediaGallery, { props: { ownerType, ownerId } });

			const card = await screen.findByRole('button', { name: /^View Wedding photos\/wedding\.jpg File not stored$/ });
			expect(card).toBeDefined();
			expect(apiModule.api[lister]).toHaveBeenCalledWith(ownerId, { limit: 20, offset: 0 });
			expect(apiModule.api.listPersonMedia).not.toHaveBeenCalled();
		});

		it.each([
			['person', 'p-1', 'listPersonMedia', 'uploadPersonMedia'],
			['family', 'f-1', 'listFamilyMedia', 'uploadFamilyMedia'],
			['source', 's-1', 'listSourceMedia', 'uploadSourceMedia']
		] as const)('uploads to a %s as an editor and shows the new item', async (ownerType, ownerId, lister, uploader) => {
			vi.mocked(apiModule.api[lister]).mockResolvedValue({ items: [], total: 0 });
			const uploaded = media({ id: 'm-new', entity_type: ownerType, entity_id: ownerId, title: 'certificate' });
			vi.mocked(apiModule.api[uploader]).mockResolvedValue(uploaded);
			render(MediaGallery, { props: { ownerType, ownerId } });

			expect((await screen.findByText(/No media yet/)).textContent).toBe('No media yet. Upload photos and documents.');
			const input = document.querySelector('input[type="file"]') as HTMLInputElement;
			const file = new File(['x'], 'certificate.jpg', { type: 'image/jpeg' });
			Object.defineProperty(input, 'files', { value: [file], configurable: true });
			await fireEvent.change(input);
			await fireEvent.click(screen.getByRole('button', { name: 'Upload' }));

			expect(apiModule.api[uploader]).toHaveBeenCalledWith(ownerId, file, 'certificate', undefined, 'photo');
			expect(await screen.findByRole('button', { name: 'View certificate' })).toBeDefined();
		});

		it.each(['person', 'family', 'source'] as const)('offers a viewer no upload on a %s', async (ownerType) => {
			auth.phase = 'visitor';
			for (const lister of ['listPersonMedia', 'listFamilyMedia', 'listSourceMedia'] as const) {
				vi.mocked(apiModule.api[lister]).mockResolvedValue({ items: [], total: 0 });
			}
			render(MediaGallery, { props: { ownerType, ownerId: 'x-1' } });

			expect((await screen.findByText(/No media yet/)).textContent).toBe('No media yet.');
			expect(screen.queryByRole('heading', { name: 'Upload Media' })).toBeNull();
			expect(document.querySelector('input[type="file"]')).toBeNull();
		});
	});

	describe('photos the person is tagged in (#1846)', () => {
		/** Ann's box on a 1000 by 800 photo that Bob owns. */
		const box: MediaTag = {
			id: 't-1',
			media_id: 'm-group',
			person_id: 'p-1',
			person_name: 'Ann Smith',
			left: 400,
			top: 300,
			width: 100,
			height: 50,
			version: 1,
			created_at: '2026-01-01T00:00:00Z',
			updated_at: '2026-01-01T00:00:00Z'
		};
		const group = media({ id: 'm-group', entity_id: 'p-bob', title: 'Reunion', tag: box });

		beforeEach(() => {
			auth.phase = 'open';
		});

		it('lists them beside her own photos, each once, marked Tagged and not deletable here', async () => {
			list([media({}), group]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const cards = await screen.findAllByRole('listitem');
			expect(cards).toHaveLength(2);
			const [own, tagged] = cards;
			expect(within(own).getByRole('button', { name: 'View Portrait' })).toBeDefined();
			expect(within(own).queryByText('Tagged')).toBeNull();
			expect(within(own).getByRole('button', { name: 'Delete Portrait' })).toBeDefined();
			expect(within(tagged).getByRole('button', { name: 'View Reunion' })).toBeDefined();
			expect(within(tagged).getByText('Tagged')).toBeDefined();
			expect(within(tagged).queryByRole('button', { name: 'Delete Reunion' })).toBeNull();
		});

		it('crops a tagged photo to her box, measured on the original image', async () => {
			list([group]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const card = await screen.findByRole('button', { name: 'View Reunion' });
			const img = card.querySelector('img') as HTMLImageElement;
			expect(img.getAttribute('src')).toBe('/api/v1/media/m-group/content');
			Object.defineProperty(img, 'naturalWidth', { value: 1000 });
			Object.defineProperty(img, 'naturalHeight', { value: 800 });
			await fireEvent.load(img);

			// The box's longer side with a fifth each way is a 140 pixel square
			// centered on the box: the frame shows 380..520 by 255..395.
			await waitFor(() => expect(parseFloat(img.style.width)).toBeCloseTo((1000 / 140) * 100, 2));
			expect(parseFloat(img.style.left)).toBeCloseTo((-380 / 140) * 100);
			expect(parseFloat(img.style.top)).toBeCloseTo((-255 / 140) * 100);
		});

		it('shows her own photo she is tagged in once, cropped and still hers', async () => {
			list([media({ tag: { ...box, media_id: 'm-1' } })]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const card = await screen.findByRole('button', { name: 'View Portrait' });
			expect(card.querySelector('img')?.getAttribute('src')).toBe('/api/v1/media/m-1/content');
			expect(screen.getAllByRole('listitem')).toHaveLength(1);
			expect(screen.queryByText('Tagged')).toBeNull();
			expect(screen.getByRole('button', { name: 'Delete Portrait' })).toBeDefined();
		});
	});

	describe('the profile photo (#1871)', () => {
		beforeEach(() => {
			auth.phase = 'open';
		});

		async function openItem(name: string) {
			await fireEvent.click(await screen.findByRole('button', { name: `View ${name}` }));
			return screen.findByRole('dialog');
		}

		it('makes a person\'s photo their profile photo, clearing the one they had', async () => {
			const onProfilePhotoChange = vi.fn();
			list([media({}), media({ id: 'm-old', title: 'Old', profile_photo: true })]);
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(media({ profile_photo: true, version: 2 }));
			vi.mocked(apiModule.api.getMedia).mockResolvedValue(media({ id: 'm-old', title: 'Old', version: 2 }));
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange } });
			expect(await screen.findAllByText('Profile photo')).toHaveLength(1);

			const dialog = await openItem('Portrait');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Make profile photo' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', { profile_photo: true, version: 1 });
			expect(await within(dialog).findByRole('button', { name: 'Clear profile photo' })).toBeDefined();
			expect(onProfilePhotoChange).toHaveBeenCalledWith('m-1');
			await waitFor(() => expect(apiModule.api.getMedia).toHaveBeenCalledWith('m-old'));
			const [portrait, old] = screen.getAllByRole('listitem');
			await waitFor(() => expect(within(old).queryByText('Profile photo')).toBeNull());
			expect(within(portrait).getByText('Profile photo')).toBeDefined();
		});

		it('clears it', async () => {
			const onProfilePhotoChange = vi.fn();
			list([media({ profile_photo: true })]);
			vi.mocked(apiModule.api.updateMedia).mockResolvedValue(media({ version: 2 }));
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange } });

			const dialog = await openItem('Portrait');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Clear profile photo' }));

			expect(apiModule.api.updateMedia).toHaveBeenCalledWith('m-1', { profile_photo: false, version: 1 });
			await waitFor(() => expect(onProfilePhotoChange).toHaveBeenCalledWith(null));
		});

		it('is not offered for a document, a photo the person is only tagged in, or a family photo', async () => {
			list([
				media({ id: 'm-doc', title: 'Will', mime_type: 'application/pdf', filename: 'will.pdf', has_thumbnail: false }),
				media({ id: 'm-group', entity_id: 'p-bob', title: 'Reunion' })
			]);
			const { unmount } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			for (const name of ['Will', 'Reunion']) {
				const dialog = await openItem(name);
				expect(within(dialog).queryByRole('button', { name: 'Make profile photo' })).toBeNull();
				await fireEvent.click(within(dialog).getByRole('button', { name: 'Close lightbox' }));
				await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
			}
			unmount();

			vi.mocked(apiModule.api.listFamilyMedia).mockResolvedValue({
				items: [media({ entity_type: 'family', entity_id: 'f-1' })],
				total: 1
			});
			render(MediaGallery, { props: { ownerType: 'family', ownerId: 'f-1' } });
			const dialog = await openItem('Portrait');
			expect(within(dialog).queryByRole('button', { name: 'Make profile photo' })).toBeNull();
		});

		it('leaves the person with none when it is deleted', async () => {
			const onProfilePhotoChange = vi.fn();
			list([media({ profile_photo: true })]);
			vi.mocked(apiModule.api.deleteMedia).mockResolvedValue(undefined);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange } });

			await fireEvent.click(await screen.findByRole('button', { name: 'Delete Portrait' }));
			await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(onProfilePhotoChange).toHaveBeenCalledWith(null));
		});
	});

	describe('editing a photo (#1924)', () => {
		beforeEach(() => {
			auth.phase = 'open';
			vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(
				() => ({ translate() {}, rotate() {}, drawImage() {} }) as unknown as CanvasRenderingContext2D
			);
			vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation((cb, type) => cb(new Blob(['x'], { type })));
		});

		/** Load the open edit dialog's photo at 400 by 300 pixels. */
		async function loadPhoto() {
			const dialog = await screen.findByRole('dialog', { name: 'Edit photo' });
			const img = dialog.querySelector('img')!;
			Object.defineProperty(img, 'naturalWidth', { value: 400 });
			Object.defineProperty(img, 'naturalHeight', { value: 300 });
			await fireEvent.load(img);
			return dialog;
		}

		it('saves a private, cropped copy of a group photo, from the person\'s face, as their profile photo', async () => {
			const onProfilePhotoChange = vi.fn();
			const tag = { left: 10, top: 20, width: 50, height: 60 } as MediaTag;
			list([
				// Not private itself, but owned by another record, which may hide it.
				media({ id: 'm-group', entity_id: 'p-bob', title: 'Reunion', tag }),
				media({ id: 'm-old', title: 'Old', profile_photo: true })
			]);
			const edited = media({ id: 'm-new', title: 'Reunion (edited)', profile_photo: true, private: true });
			vi.mocked(apiModule.api.uploadPersonMedia).mockResolvedValue(edited);
			vi.mocked(apiModule.api.getMedia).mockResolvedValue(media({ id: 'm-old', title: 'Old', version: 2 }));
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Reunion' }));
			await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Edit photo' }));
			const dialog = await loadPhoto();
			expect(within(dialog).getByText('Saved photo: 50 by 60 pixels')).toBeDefined();
			expect((within(dialog).getByRole('textbox', { name: /^Title/ }) as HTMLInputElement).value).toBe('Reunion (edited)');
			expect((within(dialog).getByLabelText('Mark private') as HTMLInputElement).checked).toBe(true);

			await fireEvent.click(within(dialog).getByLabelText("Make it this person's profile photo"));
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save as new photo' }));

			await waitFor(() => expect(onProfilePhotoChange).toHaveBeenCalledWith('m-new'));
			expect(vi.mocked(apiModule.api.uploadPersonMedia).mock.calls[0][5]).toEqual({ private: true, profilePhoto: true });
			expect(apiModule.api.updateMedia).not.toHaveBeenCalled();
			await waitFor(() => expect(apiModule.api.getMedia).toHaveBeenCalledWith('m-old'));
			const [first] = screen.getAllByRole('listitem');
			expect(within(first).getByRole('button', { name: 'View Reunion (edited)' })).toBeDefined();
		});

		it('is not offered for a document or on a family\'s gallery', async () => {
			list([media({ id: 'm-doc', title: 'Will', mime_type: 'application/pdf', filename: 'will.pdf', has_thumbnail: false })]);
			const { unmount } = render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Will' }));
			expect(within(await screen.findByRole('dialog')).queryByRole('button', { name: 'Edit photo' })).toBeNull();
			unmount();

			vi.mocked(apiModule.api.listFamilyMedia).mockResolvedValue({
				items: [media({ entity_type: 'family', entity_id: 'f-1' })],
				total: 1
			});
			render(MediaGallery, { props: { ownerType: 'family', ownerId: 'f-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			expect(within(await screen.findByRole('dialog')).queryByRole('button', { name: 'Edit photo' })).toBeNull();
		});

		it('edits a newly picked photo and saves only the edited one', async () => {
			list([]);
			const edited = media({ id: 'm-new', title: 'Grandma' });
			vi.mocked(apiModule.api.uploadPersonMedia).mockResolvedValue(edited);
			const createObjectURL = vi.fn(() => 'blob:picked');
			const revokeObjectURL = vi.fn();
			vi.stubGlobal('URL', Object.assign(URL, { createObjectURL, revokeObjectURL }));
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			const input = (await screen.findByText('Browse Files')).querySelector('input')!;
			await fireEvent.change(input, { target: { files: [new File(['x'], 'grandma.png', { type: 'image/png' })] } });
			await fireEvent.click(screen.getByRole('button', { name: 'Edit photo' }));
			const dialog = await loadPhoto();
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Save as new photo' }));

			expect(await screen.findByRole('button', { name: 'View Grandma' })).toBeDefined();
			const [, file, title] = vi.mocked(apiModule.api.uploadPersonMedia).mock.calls[0];
			expect(apiModule.api.uploadPersonMedia).toHaveBeenCalledTimes(1);
			expect([file.name, file.type, title]).toEqual(['grandma-edited.png', 'image/png', 'grandma']);
			await waitFor(() => expect(revokeObjectURL).toHaveBeenCalledWith('blob:picked'));
			vi.unstubAllGlobals();
		});

		it('is not offered for a family\'s new photo', async () => {
			vi.mocked(apiModule.api.listFamilyMedia).mockResolvedValue({ items: [], total: 0 });
			render(MediaGallery, { props: { ownerType: 'family', ownerId: 'f-1' } });
			const input = (await screen.findByText('Browse Files')).querySelector('input')!;
			await fireEvent.change(input, { target: { files: [new File(['x'], 'wedding.jpg', { type: 'image/jpeg' })] } });
			expect(screen.getByRole('button', { name: 'Upload' })).toBeDefined();
			expect(screen.queryByRole('button', { name: 'Edit photo' })).toBeNull();
		});
	});

	describe('an item linked to several owners (#1868)', () => {
		beforeEach(() => {
			auth.phase = 'open';
		});

		const links = [
			{ media_id: 'm-1', entity_type: 'person' as const, entity_id: 'p-1', name: 'John Doe' },
			{ media_id: 'm-2', entity_type: 'person' as const, entity_id: 'p-2', name: 'Jane Roe' },
			{ media_id: 'm-3', entity_type: 'family' as const, entity_id: 'f-1', name: 'John Doe & Jane Roe' }
		];

		it('unlinks it from this owner only, naming the owners that keep it', async () => {
			list([media({})]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue(links);
			vi.mocked(apiModule.api.deleteMedia).mockResolvedValue(undefined);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: 'Delete Portrait' }));
			const confirm = await screen.findByRole('alertdialog');
			await within(confirm).findByText('Unlink "Portrait"?');
			expect(within(confirm).getByText(/Jane Roe and John Doe & Jane Roe keep it/)).toBeDefined();
			await fireEvent.click(within(confirm).getByRole('button', { name: 'Unlink' }));

			await waitFor(() => expect(apiModule.api.deleteMedia).toHaveBeenCalledWith('m-1', 1));
			await waitFor(() => expect(screen.queryByRole('button', { name: 'View Portrait' })).toBeNull());
		});

		it('lists the other owners in the lightbox and deletes it everywhere after naming them all', async () => {
			list([media({})]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue(links);
			vi.mocked(apiModule.api.deleteMedia).mockResolvedValue(undefined);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');
			const shown = await within(dialog).findByRole('region', { name: 'Also shown with' });
			expect(within(shown).getByRole('link', { name: 'Jane Roe' }).getAttribute('href')).toBe('/persons/p-2');
			expect(within(shown).getByRole('link', { name: 'John Doe & Jane Roe' }).getAttribute('href')).toBe('/families/f-1');

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete everywhere' }));
			const confirm = await screen.findByRole('alertdialog');
			expect(
				within(confirm).getByText('It will be removed from John Doe, Jane Roe, and John Doe & Jane Roe. This cannot be undone.')
			).toBeDefined();
			list([]);
			await fireEvent.click(within(confirm).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(apiModule.api.deleteMedia).toHaveBeenCalledWith('m-1', 1, { everywhere: true }));
			await waitFor(() => expect(screen.queryByRole('button', { name: 'View Portrait' })).toBeNull());
		});

		it('drops every item of the group deleted everywhere, its own and one the person is tagged in', async () => {
			const tagged = media({ id: 'm-3', title: 'Wedding day', entity_type: 'family', entity_id: 'f-1' });
			list([media({ profile_photo: true }), tagged]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue(links);
			vi.mocked(apiModule.api.deleteMedia).mockResolvedValue(undefined);
			const onProfilePhotoChange = vi.fn();
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Wedding day' }));
			const dialog = await screen.findByRole('dialog');
			await fireEvent.click(await within(dialog).findByRole('button', { name: 'Delete everywhere' }));
			list([]);
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(screen.queryByRole('button', { name: 'View Wedding day' })).toBeNull());
			expect(screen.queryByRole('button', { name: 'View Portrait' })).toBeNull();
			expect(onProfilePhotoChange).toHaveBeenCalledWith(null);
		});

		it('clears the profile photo deleted everywhere even when its item is on a page not loaded', async () => {
			const tagged = media({ id: 'm-3', title: 'Wedding day', entity_type: 'family', entity_id: 'f-1' });
			vi.mocked(apiModule.api.listPersonMedia).mockResolvedValue({ items: [tagged], total: 25 });
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue(links);
			vi.mocked(apiModule.api.deleteMedia).mockResolvedValue(undefined);
			const onProfilePhotoChange = vi.fn();
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1', onProfilePhotoChange, profilePhotoId: 'm-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Wedding day' }));
			const dialog = await screen.findByRole('dialog');
			await fireEvent.click(await within(dialog).findByRole('button', { name: 'Delete everywhere' }));
			list([]);
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(onProfilePhotoChange).toHaveBeenCalledWith(null));
		});

		it('stays on the item while the delete confirmation is open, or on an arrow key in the person search', async () => {
			list([media({}), media({ id: 'm-9', title: 'Wedding day' })]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue(links);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');

			await fireEvent.keyDown(await within(dialog).findByLabelText('Link to another person'), { key: 'ArrowRight' });
			expect(within(dialog).getByRole('heading', { name: 'Portrait' })).toBeDefined();

			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete everywhere' }));
			await screen.findByRole('alertdialog');
			await fireEvent.keyDown(window, { key: 'ArrowRight' });
			expect(within(dialog).getByRole('heading', { name: 'Portrait', hidden: true })).toBeDefined();
		});

		it('links it to another person from the lightbox', async () => {
			list([media({})]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue([links[0]]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');
			expect(await within(dialog).findByLabelText('Link to another person')).toBeDefined();
			expect(within(dialog).queryByRole('button', { name: 'Delete everywhere' })).toBeNull();
		});

		it('offers no linking on a branch', async () => {
			branchState.id = 'b-1';
			list([media({})]);
			vi.mocked(apiModule.api.listMediaLinks).mockResolvedValue([links[0]]);
			render(MediaGallery, { props: { ownerType: 'person', ownerId: 'p-1' } });

			await fireEvent.click(await screen.findByRole('button', { name: 'View Portrait' }));
			const dialog = await screen.findByRole('dialog');
			await waitFor(() => expect(apiModule.api.listMediaLinks).toHaveBeenCalled());
			expect(within(dialog).queryByLabelText('Link to another person')).toBeNull();
		});
	});
});
