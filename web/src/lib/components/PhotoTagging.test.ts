/**
 * Drawing a box on a face in the photo viewer and linking it to a person (#1845).
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, within, waitFor } from '@testing-library/svelte';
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
			listMediaTags: vi.fn(),
			createMediaTag: vi.fn(),
			updateMediaTag: vi.fn(),
			deleteMediaTag: vi.fn(),
			searchPersons: vi.fn(),
			getMediaContentUrl: (id: string) => `/api/v1/media/${id}/content`
		}
	};
});

const api = vi.mocked(apiModule.api);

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

/** The original photo is 1000 by 800 pixels. */
const NATURAL = { width: 1000, height: 800 };

function tag(overrides: Partial<MediaTag> = {}): MediaTag {
	return {
		id: 't-1',
		media_id: 'm-1',
		person_id: 'ann-id',
		person_name: 'Ann Smith',
		left: 100,
		top: 200,
		width: 150,
		height: 120,
		version: 1,
		created_at: '2026-01-01T00:00:00Z',
		updated_at: '2026-01-01T00:00:00Z',
		...overrides
	};
}

const john = { id: 'john-id', given_name: 'John', surname: 'Smith' };

/** Where the photo is on screen: `scale` screen pixels to one image pixel. */
function placePhoto(dialog: HTMLElement, scale: number) {
	const svg = dialog.querySelector('svg.tag-layer') as SVGSVGElement;
	svg.getBoundingClientRect = () =>
		({ left: 10, top: 20, width: NATURAL.width * scale, height: NATURAL.height * scale }) as DOMRect;
	return svg;
}

function boxOf(rect: Element) {
	return ['x', 'y', 'width', 'height'].map((a) => Number(rect.getAttribute(a)));
}

async function openViewer() {
	render(MediaLightbox, { props: { open: true, media: { ...photo }, allMedia: [photo], onClose: vi.fn() } });
	const dialog = await screen.findByRole('dialog');
	const img = dialog.querySelector('img.media-image') as HTMLImageElement;
	Object.defineProperty(img, 'naturalWidth', { value: NATURAL.width });
	Object.defineProperty(img, 'naturalHeight', { value: NATURAL.height });
	return dialog;
}

async function startTagging(tags: MediaTag[] = []) {
	api.listMediaTags.mockResolvedValue(tags);
	const dialog = await openViewer();
	await fireEvent.click(within(dialog).getByRole('button', { name: 'Tag people' }));
	await waitFor(() => expect(dialog.querySelector('svg.tag-layer')).not.toBeNull());
	return dialog;
}

async function pickPerson(dialog: HTMLElement) {
	api.searchPersons.mockResolvedValue({ items: [john], total: 1 } as never);
	await fireEvent.input(within(dialog).getByRole('combobox', { name: 'Person in this box' }), {
		target: { value: 'John' }
	});
	await fireEvent.click(await within(dialog).findByRole('option', { name: /John Smith/ }, { timeout: 1500 }));
}

describe('tagging people in a photo', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.phase = 'open';
	});

	it('draws a box with the pointer, in image pixels, and saves it with the chosen person', async () => {
		const dialog = await startTagging();
		// Shown at half size: 50 screen pixels are 100 image pixels.
		const svg = placePhoto(dialog, 0.5);

		await fireEvent.pointerDown(svg, { button: 0, clientX: 60, clientY: 70, pointerId: 1 });
		await fireEvent.pointerMove(svg, { clientX: 110, clientY: 130, pointerId: 1 });
		await fireEvent.pointerUp(svg, { clientX: 110, clientY: 130, pointerId: 1 });

		const draft = dialog.querySelector('rect.tag-draft') as SVGRectElement;
		expect(boxOf(draft)).toEqual([100, 100, 100, 120]);
		expect(document.activeElement).toBe(draft);

		await pickPerson(dialog);
		api.createMediaTag.mockResolvedValue(tag({ id: 't-new', person_id: 'john-id', person_name: 'John Smith', left: 100, top: 100, width: 100, height: 120 }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));

		expect(api.createMediaTag).toHaveBeenCalledWith('m-1', {
			left: 100,
			top: 100,
			width: 100,
			height: 120,
			person_id: 'john-id'
		});
		expect(await within(dialog).findByRole('button', { name: 'Edit tag: John Smith' })).toBeDefined();
		expect(dialog.querySelector('rect.tag-draft')).toBeNull();
		expect(boxOf(dialog.querySelector('rect.tag-box')!)).toEqual([100, 100, 100, 120]);
	});

	it('adds and places a box by keyboard, saving it as an unknown face', async () => {
		const dialog = await startTagging();

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Add box' }));
		const draft = dialog.querySelector('rect.tag-draft') as SVGRectElement;
		// A fifth of the photo, in its middle.
		expect(boxOf(draft)).toEqual([400, 320, 200, 160]);
		expect(document.activeElement).toBe(draft);

		// A step is a hundredth of the photo: 10 pixels across, 8 down.
		await fireEvent.keyDown(draft, { key: 'ArrowLeft' });
		await fireEvent.keyDown(draft, { key: 'ArrowDown' });
		await fireEvent.keyDown(draft, { key: 'ArrowRight', shiftKey: true });
		await fireEvent.keyDown(draft, { key: 'ArrowUp', shiftKey: true });
		expect(boxOf(draft)).toEqual([390, 328, 210, 152]);

		api.createMediaTag.mockResolvedValue(tag({ person_id: undefined, person_name: undefined }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));
		expect(api.createMediaTag).toHaveBeenCalledWith('m-1', { left: 390, top: 328, width: 210, height: 152 });
		expect(await within(dialog).findByRole('button', { name: 'Edit tag: Unknown face' })).toBeDefined();
	});

	it('keeps the arrow keys on the box from moving to another photo', async () => {
		const dialog = await startTagging();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Add box' }));
		const draft = dialog.querySelector('rect.tag-draft') as SVGRectElement;

		const event = new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true });
		draft.dispatchEvent(event);
		expect(event.defaultPrevented).toBe(true);
	});

	it('moves and resizes a saved box with the pointer, sending only what changed', async () => {
		const dialog = await startTagging([tag()]);
		const svg = placePhoto(dialog, 1);

		await fireEvent.pointerDown(dialog.querySelector('rect.tag-box')!, { button: 0, clientX: 160, clientY: 270 });
		const draft = dialog.querySelector('rect.tag-draft') as SVGRectElement;
		expect(boxOf(draft)).toEqual([100, 200, 150, 120]);

		// Drag the box 30 right and 10 up.
		await fireEvent.pointerDown(draft, { button: 0, clientX: 160, clientY: 270, pointerId: 1 });
		await fireEvent.pointerMove(svg, { clientX: 190, clientY: 260, pointerId: 1 });
		await fireEvent.pointerUp(svg, { clientX: 190, clientY: 260, pointerId: 1 });
		expect(boxOf(draft)).toEqual([130, 190, 150, 120]);

		// Drag its corner 20 out each way.
		await fireEvent.pointerDown(dialog.querySelector('rect.tag-handle')!, { button: 0, clientX: 290, clientY: 330, pointerId: 1 });
		await fireEvent.pointerMove(svg, { clientX: 310, clientY: 350, pointerId: 1 });
		await fireEvent.pointerUp(svg, { clientX: 310, clientY: 350, pointerId: 1 });
		expect(boxOf(draft)).toEqual([130, 190, 170, 140]);

		api.updateMediaTag.mockResolvedValue(tag({ left: 120, top: 190, width: 170, height: 140, version: 2 }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));
		expect(api.updateMediaTag).toHaveBeenCalledWith('m-1', 't-1', {
			left: 130,
			top: 190,
			width: 170,
			height: 140,
			version: 1
		});
	});

	it('keeps a box inside the photo when dragged past its edge', async () => {
		const dialog = await startTagging([tag()]);
		const svg = placePhoto(dialog, 1);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));
		const draft = dialog.querySelector('rect.tag-draft') as SVGRectElement;

		await fireEvent.pointerDown(draft, { button: 0, clientX: 160, clientY: 270, pointerId: 1 });
		await fireEvent.pointerMove(svg, { clientX: 5000, clientY: -5000, pointerId: 1 });
		expect(boxOf(draft)).toEqual([850, 0, 150, 120]);
	});

	it('changes the person on a box', async () => {
		const dialog = await startTagging([tag()]);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));

		await fireEvent.click(within(dialog).getByRole('button', { name: /^Clear Person in this box/ }));
		await pickPerson(dialog);
		api.updateMediaTag.mockResolvedValue(tag({ person_id: 'john-id', person_name: 'John Smith', version: 2 }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));

		expect(api.updateMediaTag).toHaveBeenCalledWith('m-1', 't-1', { person_id: 'john-id', version: 1 });
		expect(await within(dialog).findByRole('button', { name: 'Edit tag: John Smith' })).toBeDefined();
	});

	it('clears the person on a box, leaving an unknown face', async () => {
		const dialog = await startTagging([tag()]);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));

		await fireEvent.click(within(dialog).getByRole('button', { name: /^Clear Person in this box/ }));
		api.updateMediaTag.mockResolvedValue(tag({ person_id: undefined, person_name: undefined, version: 2 }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));

		expect(api.updateMediaTag).toHaveBeenCalledWith('m-1', 't-1', { person_id: null, version: 1 });
	});

	it('removes a box after asking', async () => {
		const dialog = await startTagging([tag()]);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));
		api.deleteMediaTag.mockResolvedValue(undefined);

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Remove tag' }));
		const confirm = await screen.findByRole('alertdialog');
		await fireEvent.click(within(confirm).getByRole('button', { name: 'Remove' }));

		await waitFor(() => expect(api.deleteMediaTag).toHaveBeenCalledWith('m-1', 't-1', 1));
		await waitFor(() => expect(dialog.querySelector('rect.tag-box')).toBeNull());
		expect(await within(dialog).findByText('No one is tagged in this photo yet.')).toBeDefined();
	});

	it('leaves a saved box unchanged when the viewer is resized', async () => {
		const dialog = await startTagging([tag({ width: undefined, height: undefined })]);
		const rect = dialog.querySelector('rect.tag-box')!;
		// A box with no size runs to the photo's edges.
		expect(boxOf(rect)).toEqual([100, 200, 900, 600]);

		placePhoto(dialog, 0.25);
		window.dispatchEvent(new Event('resize'));
		await Promise.resolve();
		expect(boxOf(dialog.querySelector('rect.tag-box')!)).toEqual([100, 200, 900, 600]);

		// Picked and saved untouched at the new size, nothing is sent.
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));
		expect(api.updateMediaTag).not.toHaveBeenCalled();
		expect(dialog.querySelector('rect.tag-draft')).toBeNull();
	});

	it('maps a drawn box through the size the photo is shown at', async () => {
		const dialog = await startTagging();

		for (const scale of [2, 0.5]) {
			const svg = placePhoto(dialog, scale);
			await fireEvent.pointerDown(svg, { button: 0, clientX: 10 + 100 * scale, clientY: 20 + 100 * scale, pointerId: 1 });
			await fireEvent.pointerMove(svg, { clientX: 10 + 300 * scale, clientY: 20 + 200 * scale, pointerId: 1 });
			await fireEvent.pointerUp(svg, { pointerId: 1 });
			expect(boxOf(dialog.querySelector('rect.tag-draft')!)).toEqual([100, 100, 200, 100]);
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		}
	});

	it('reloads the tags when one was changed elsewhere', async () => {
		const dialog = await startTagging([tag()]);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Edit tag: Ann Smith' }));
		await fireEvent.click(within(dialog).getByRole('button', { name: /^Clear Person in this box/ }));
		api.updateMediaTag.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'conflict' });
		api.listMediaTags.mockResolvedValue([tag({ person_name: 'Ann Jones', version: 2 })]);

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save tag' }));

		expect(await within(dialog).findByRole('alert')).toHaveProperty(
			'textContent',
			'This tag was changed elsewhere and has been reloaded.'
		);
		expect(within(dialog).getByRole('button', { name: 'Edit tag: Ann Jones' })).toBeDefined();
	});

	it('asks before closing over an unsaved box', async () => {
		const dialog = await startTagging();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Add box' }));

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Close lightbox' }));
		expect(await screen.findByRole('alertdialog')).toBeDefined();
	});

	it('stops tagging with Done, hiding the boxes', async () => {
		const dialog = await startTagging([tag()]);
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Done tagging' }));
		expect(dialog.querySelector('svg.tag-layer')).toBeNull();
		expect(within(dialog).getByRole('button', { name: 'Tag people' })).toBeDefined();
	});

	it('shows a reader no drawing controls', async () => {
		auth.phase = 'visitor';
		const dialog = await openViewer();

		expect(within(dialog).queryByRole('button', { name: 'Tag people' })).toBeNull();
		expect(within(dialog).queryByRole('button', { name: 'Add box' })).toBeNull();
		expect(dialog.querySelector('svg.tag-layer')).toBeNull();
		expect(api.listMediaTags).not.toHaveBeenCalled();
	});

	it('offers no tagging on a document', async () => {
		render(MediaLightbox, {
			props: {
				open: true,
				media: { ...photo, mime_type: 'application/pdf' },
				allMedia: [{ ...photo, mime_type: 'application/pdf' }],
				onClose: vi.fn()
			}
		});
		const dialog = await screen.findByRole('dialog');
		expect(within(dialog).queryByRole('button', { name: 'Tag people' })).toBeNull();
	});
});
