import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import MediaLinks from './MediaLinks.svelte';
import type * as apiModule from '#lib/api/client.js';
import type { Media, MediaLink } from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

const branchState = vi.hoisted(() => ({ id: null as string | null }));
vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: branchState }));

const api = vi.hoisted(() => ({
	searchPersons: vi.fn(),
	listMediaLinks: vi.fn(),
	linkMedia: vi.fn(),
	getMedia: vi.fn(),
	deleteMedia: vi.fn()
}));
vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api };
});

const item: Media = {
	id: 'm-1',
	entity_type: 'person',
	entity_id: 'p-1',
	title: 'City directory',
	mime_type: 'image/jpeg',
	filename: 'doe_city-directory_1923.jpg',
	file_size: 2048,
	has_content: true,
	version: 1,
	created_at: '2026-01-01T00:00:00Z'
};
const own: MediaLink = { media_id: 'm-1', entity_type: 'person', entity_id: 'p-1', name: 'John Doe' };
const jane: MediaLink = { media_id: 'm-2', entity_type: 'person', entity_id: 'p-2', name: 'Jane Roe' };

describe('MediaLinks (#1868)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		auth.phase = 'open';
	});

	it('links the item to a picked person and lists them', async () => {
		api.listMediaLinks.mockResolvedValueOnce([own]).mockResolvedValue([own, jane]);
		api.searchPersons.mockResolvedValue({ items: [{ id: 'p-2', given_name: 'Jane', surname: 'Roe' }], total: 1 });
		api.linkMedia.mockResolvedValue({ ...item, id: 'm-2', entity_id: 'p-2', version: 1 });
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		const onUpdate = vi.fn();
		render(MediaLinks, { media: item, onUpdate });

		const input = await screen.findByRole('combobox', { name: 'Link to another person' });
		await fireEvent.input(input, { target: { value: 'Roe' } });
		await fireEvent.click(await screen.findByRole('option', { name: /Jane Roe/ }, { timeout: 1500 }));

		await waitFor(() => expect(api.linkMedia).toHaveBeenCalledWith('m-1', { entity_type: 'person', entity_id: 'p-2' }));
		const shown = await screen.findByRole('region', { name: 'Also shown with' });
		expect(await within(shown).findByRole('link', { name: 'Jane Roe' })).toBeDefined();
		// The link changed the item's version: the reloaded item, not the copy, goes up.
		expect(api.getMedia).toHaveBeenCalledWith('m-1');
		expect(onUpdate).toHaveBeenCalledWith({ ...item, version: 2 });
	});

	it('reports the item it deleted everywhere and every item deleted', async () => {
		api.listMediaLinks.mockResolvedValue([own, jane]);
		api.deleteMedia.mockResolvedValue(undefined);
		const onDeleted = vi.fn();
		render(MediaLinks, { media: item, onDeleted });

		await fireEvent.click(await screen.findByRole('button', { name: 'Delete everywhere' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

		await waitFor(() => expect(onDeleted).toHaveBeenCalledWith(item, ['m-1', 'm-2']));
		expect(api.deleteMedia).toHaveBeenCalledWith('m-1', 1, { everywhere: true });
	});

	it("drops an item's owners as soon as another item is shown", async () => {
		auth.phase = 'visitor';
		api.listMediaLinks.mockResolvedValueOnce([own, jane]).mockReturnValue(new Promise(() => {}));
		const { rerender } = render(MediaLinks, { media: item });
		expect(await screen.findByRole('link', { name: 'Jane Roe' })).toBeDefined();

		await rerender({ media: { ...item, id: 'm-9', entity_id: 'p-9' } });

		expect(screen.queryByRole('link', { name: 'Jane Roe' })).toBeNull();
	});

	it('shows a failed link', async () => {
		api.listMediaLinks.mockResolvedValue([own]);
		api.searchPersons.mockResolvedValue({ items: [{ id: 'p-2', given_name: 'Jane', surname: 'Roe' }], total: 1 });
		api.linkMedia.mockRejectedValue({ message: 'The owner already shows this media' });
		render(MediaLinks, { media: item });

		const input = await screen.findByRole('combobox', { name: 'Link to another person' });
		await fireEvent.input(input, { target: { value: 'Roe' } });
		await fireEvent.click(await screen.findByRole('option', { name: /Jane Roe/ }, { timeout: 1500 }));

		expect((await screen.findByRole('alert')).textContent).toBe('The owner already shows this media');
	});

	it('shows nothing to a viewer when the item is linked nowhere else', async () => {
		auth.phase = 'visitor';
		api.listMediaLinks.mockResolvedValue([own]);
		render(MediaLinks, { media: item });

		await waitFor(() => expect(api.listMediaLinks).toHaveBeenCalledWith('m-1'));
		expect(screen.queryByRole('region')).toBeNull();
	});
});
