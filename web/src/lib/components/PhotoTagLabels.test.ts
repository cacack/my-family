/**
 * Who is in a photo, shown in the photo viewer to anyone who may see it (#1846).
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

function tag(overrides: Partial<MediaTag>): MediaTag {
	return {
		id: 't-1',
		media_id: 'm-1',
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

const ann = tag({ id: 't-ann', person_id: 'ann-id', person_name: 'Ann Smith' });
// A living person a visitor may not see in full: her ID, redacted, no name (ADR-015 §2).
const lena = tag({ id: 't-lena', person_id: 'lena-id', redacted: true, left: 500, top: 0, width: undefined, height: 400 });
const stranger = tag({ id: 't-unknown', left: 0, top: 0, width: 50, height: 50 });

/** Open the viewer on a 1000 by 800 photo tagged with `tags`, once its size is known. */
async function openViewer(tags: MediaTag[], onClose = vi.fn()) {
	api.listMediaTags.mockResolvedValue(tags);
	render(MediaLightbox, { props: { open: true, media: { ...photo }, allMedia: [photo], onClose } });
	const dialog = await screen.findByRole('dialog');
	const img = dialog.querySelector('img.media-image') as HTMLImageElement;
	Object.defineProperty(img, 'naturalWidth', { value: 1000 });
	Object.defineProperty(img, 'naturalHeight', { value: 800 });
	await waitFor(() => expect(api.listMediaTags).toHaveBeenCalledWith('m-1'));
	await fireEvent.load(img);
	return dialog;
}

function boxOf(dialog: HTMLElement, id: string) {
	const el = dialog.querySelector(`[data-tag-id="${id}"]`) as HTMLElement | null;
	return el && [el.style.left, el.style.top, el.style.width, el.style.height];
}

describe('showing who is in a photo', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.phase = 'visitor';
	});

	it("names each box, linking to the person's page, placed on the photo", async () => {
		const onClose = vi.fn();
		const dialog = await openViewer([ann], onClose);

		const people = await within(dialog).findByRole('list', { name: 'People in this photo' });
		const link = within(people).getByRole('link', { name: 'Ann Smith' });
		expect(link.getAttribute('href')).toBe('/persons/ann-id');
		expect(boxOf(dialog, 't-ann')).toEqual(['10%', '25%', '15%', '15%']);

		// Following the name leaves the photo for the person's page.
		await fireEvent.click(link);
		expect(onClose).toHaveBeenCalled();
	});

	it('shows no name for a person the viewer may not see, nor for an unknown face', async () => {
		const dialog = await openViewer([ann, lena, stranger]);

		const people = await within(dialog).findByRole('list', { name: 'People in this photo' });
		expect(within(people).getAllByRole('link').map((a) => a.textContent)).toEqual(['Ann Smith']);
		expect(within(people).getByText('Hidden person')).toBeDefined();
		expect(within(people).getByText('Unknown face')).toBeDefined();
		expect(people.textContent).not.toContain('Lena');
		expect(people.querySelector('a[href="/persons/lena-id"]')).toBeNull();
		// A box with no width runs to the photo's right edge.
		expect(boxOf(dialog, 't-lena')).toEqual(['50%', '0%', '50%', '50%']);
	});

	it('hides and shows the names', async () => {
		const dialog = await openViewer([ann]);
		await within(dialog).findByRole('link', { name: 'Ann Smith' });

		const hide = within(dialog).getByRole('button', { name: 'Hide names' });
		expect(hide.getAttribute('aria-pressed')).toBe('true');
		await fireEvent.click(hide);
		expect(within(dialog).queryByRole('list', { name: 'People in this photo' })).toBeNull();

		const show = within(dialog).getByRole('button', { name: 'Show names' });
		expect(show.getAttribute('aria-pressed')).toBe('false');
		await fireEvent.click(show);
		expect(within(dialog).getByRole('link', { name: 'Ann Smith' })).toBeDefined();
	});

	it('offers no names control on a photo with no one tagged', async () => {
		const dialog = await openViewer([]);

		expect(within(dialog).queryByRole('button', { name: /names$/ })).toBeNull();
		expect(within(dialog).queryByRole('list', { name: 'People in this photo' })).toBeNull();
	});

	it('shows the names to an editor until tagging starts, then the boxes being edited', async () => {
		auth.phase = 'open';
		const dialog = await openViewer([ann]);
		await within(dialog).findByRole('link', { name: 'Ann Smith' });

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Tag people' }));

		await waitFor(() => expect(dialog.querySelector('svg.tag-layer')).not.toBeNull());
		expect(within(dialog).queryByRole('link', { name: 'Ann Smith' })).toBeNull();
		expect(within(dialog).queryByRole('button', { name: 'Hide names' })).toBeNull();
	});
});
