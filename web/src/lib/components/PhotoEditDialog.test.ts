import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import PhotoEditDialog from './PhotoEditDialog.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media } from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { uploadPersonMedia: vi.fn() } };
});

const saved = {
	id: 'm-new',
	entity_type: 'person',
	entity_id: 'p-1',
	title: 'Portrait (edited)',
	mime_type: 'image/jpeg',
	filename: 'portrait-edited.jpg',
	file_size: 10,
	has_content: true,
	has_thumbnail: true,
	version: 1,
	created_at: '2026-01-01T00:00:00Z'
} as Media;

/** The context calls the save drew with. */
let drawn: unknown[][];

beforeEach(() => {
	vi.clearAllMocks();
	drawn = [];
	// jsdom has no canvas: record the drawing, and hand back a small blob.
	vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(
		() =>
			({
				translate: (...a: unknown[]) => drawn.push(['translate', ...a]),
				rotate: (...a: unknown[]) => drawn.push(['rotate', ...a]),
				drawImage: () => drawn.push(['drawImage'])
			}) as unknown as CanvasRenderingContext2D
	);
	vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation(function (cb, type) {
		cb(new Blob(['edited'], { type }));
	});
});

afterEach(() => {
	vi.restoreAllMocks();
});

function renderDialog(props: Partial<Parameters<typeof PhotoEditDialog>[1]> = {}) {
	const onSaved = vi.fn();
	render(PhotoEditDialog, {
		props: {
			open: true,
			src: '/api/v1/media/m-1/content',
			mimeType: 'image/jpeg',
			filename: 'portrait.jpg',
			personId: 'p-1',
			title: 'Portrait (edited)',
			onSaved,
			...props
		}
	});
	return onSaved;
}

/** Load the photo at 400 by 300 pixels. */
async function load() {
	const img = (await screen.findByRole('dialog')).querySelector('img')!;
	Object.defineProperty(img, 'naturalWidth', { value: 400 });
	Object.defineProperty(img, 'naturalHeight', { value: 300 });
	await fireEvent.load(img);
}

function sizeNote() {
	return screen.getByText(/^Saved photo:/).textContent;
}

describe('PhotoEditDialog (#1924)', () => {
	it('starts with the whole photo, rotates in quarter turns and crops square, live', async () => {
		renderDialog();
		await load();
		expect(sizeNote()).toBe('Saved photo: 400 by 300 pixels');

		await fireEvent.click(screen.getByRole('button', { name: 'Rotate right' }));
		expect(sizeNote()).toBe('Saved photo: 300 by 400 pixels');
		const img = screen.getByRole('img', { name: 'Portrait (edited)' });
		expect(img.style.transform).toContain('rotate(90deg)');

		await fireEvent.click(screen.getByRole('button', { name: 'Square crop' }));
		expect(sizeNote()).toBe('Saved photo: 300 by 300 pixels');
		expect(screen.getByRole('button', { name: 'Square crop' }).getAttribute('aria-pressed')).toBe('true');

		await fireEvent.click(screen.getByRole('button', { name: 'Rotate left' }));
		expect(img.style.transform).toContain('rotate(0deg)');
		expect(sizeNote()).toBe('Saved photo: 300 by 300 pixels');

		await fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
		expect(sizeNote()).toBe('Saved photo: 400 by 300 pixels');
	});

	it('moves the crop with the arrow keys and resizes it with Shift', async () => {
		renderDialog({ startBox: { left: 100, top: 50, width: 80, height: 60 } });
		await load();
		const box = screen.getByRole('application');
		expect(box.getAttribute('aria-label')).toMatch(/^Crop at 100, 50, 80 by 60 pixels/);

		await fireEvent.keyDown(box, { key: 'ArrowRight' });
		expect(box.getAttribute('aria-label')).toMatch(/^Crop at 104, 50, 80 by 60 pixels/);
		await fireEvent.keyDown(box, { key: 'ArrowDown', shiftKey: true });
		expect(box.getAttribute('aria-label')).toMatch(/^Crop at 104, 50, 80 by 63 pixels/);
	});

	it('saves the edit as a new photo of the person, marked as asked', async () => {
		vi.mocked(apiModule.api.uploadPersonMedia).mockResolvedValue(saved);
		const onSaved = renderDialog({ private: true });
		await load();
		await fireEvent.click(screen.getByRole('button', { name: 'Rotate right' }));
		await fireEvent.click(screen.getByLabelText("Make it this person's profile photo"));
		expect((screen.getByLabelText('Mark private') as HTMLInputElement).checked).toBe(true);

		await fireEvent.click(screen.getByRole('button', { name: 'Save as new photo' }));

		await waitFor(() => expect(onSaved).toHaveBeenCalledWith(saved));
		const [person, file, title, description, type, options] = vi.mocked(apiModule.api.uploadPersonMedia).mock.calls[0];
		expect([person, title, description, type]).toEqual(['p-1', 'Portrait (edited)', undefined, 'photo']);
		expect(options).toEqual({ private: true, profilePhoto: true });
		expect(file.name).toBe('portrait-edited.jpg');
		expect(file.type).toBe('image/jpeg');
		expect(drawn).toContainEqual(['rotate', Math.PI / 2]);
		expect(drawn.at(-1)).toEqual(['drawImage']);
	});

	it('keeps the dialog open with the error when the save fails', async () => {
		vi.mocked(apiModule.api.uploadPersonMedia).mockRejectedValue({ message: 'File too large (max 10 MB)' });
		const onSaved = renderDialog();
		await load();
		await fireEvent.click(screen.getByRole('button', { name: 'Save as new photo' }));

		expect((await screen.findByRole('alert')).textContent).toBe('File too large (max 10 MB)');
		expect(onSaved).not.toHaveBeenCalled();
		expect(screen.getByRole('dialog')).toBeDefined();
	});

	it('cannot be closed while saving', async () => {
		let finish!: (media: Media) => void;
		vi.mocked(apiModule.api.uploadPersonMedia).mockReturnValue(new Promise((resolve) => (finish = resolve)));
		const onSaved = renderDialog();
		await load();
		expect(screen.getByRole('button', { name: 'Close' })).toBeDefined();

		await fireEvent.click(screen.getByRole('button', { name: 'Save as new photo' }));
		await waitFor(() => expect(screen.queryByRole('button', { name: 'Close' })).toBeNull());
		expect((screen.getByRole('button', { name: 'Cancel' }) as HTMLButtonElement).disabled).toBe(true);

		finish(saved);
		await waitFor(() => expect(onSaved).toHaveBeenCalledWith(saved));
	});

	it('needs a title', async () => {
		renderDialog({ title: '' });
		await load();
		expect((screen.getByRole('button', { name: 'Save as new photo' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('counts the title in characters, as the backend does (#1905)', async () => {
		renderDialog({ title: '😀'.repeat(500) });
		await load();
		const save = screen.getByRole('button', { name: 'Save as new photo' }) as HTMLButtonElement;
		expect(save.disabled).toBe(false);
		expect(screen.queryByRole('alert')).toBeNull();

		await fireEvent.input(screen.getByLabelText(/^Title/), { target: { value: '😀'.repeat(501) } });
		expect(save.disabled).toBe(true);
		expect(screen.getByRole('alert').textContent).toBe('Title is 501 characters; the limit is 500.');
	});
});
