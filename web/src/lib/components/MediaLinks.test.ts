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
	getPerson: vi.fn(),
	searchSources: vi.fn(),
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
const doeRoe: MediaLink = { media_id: 'm-3', entity_type: 'family', entity_id: 'f-1', name: 'John Doe & Jane Roe' };
const roePoe: MediaLink = { media_id: 'm-5', entity_type: 'family', entity_id: 'f-2', name: 'Jane Roe & Sam Poe' };
const census: MediaLink = { media_id: 'm-4', entity_type: 'source', entity_id: 's-1', name: '1920 Census' };
const bible: MediaLink = { media_id: 'm-6', entity_type: 'source', entity_id: 's-2', name: 'Doe Family Bible' };
const janeResult = { items: [{ id: 'p-2', given_name: 'Jane', surname: 'Roe' }], total: 1 };
const janeDetail = {
	id: 'p-2',
	given_name: 'Jane',
	surname: 'Roe',
	version: 1,
	families_as_partner: [
		{ id: 'f-1', partner1_name: 'John Doe', partner2_name: 'Jane Roe' },
		{ id: 'f-2', partner1_name: 'Jane Roe', partner2_name: 'Sam Poe' }
	],
	family_as_child: { id: 'f-3', partner1_name: 'Abe Roe', partner2_name: 'Ida Roe' }
};

/** Switches the control to families and picks Jane Roe as the member. */
async function pickJaneForFamily() {
	await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'family' } });
	const input = await screen.findByRole('combobox', { name: 'Find the family by a member' });
	await fireEvent.input(input, { target: { value: 'Roe' } });
	await fireEvent.click(await screen.findByRole('option', { name: /Jane Roe/ }, { timeout: 1500 }));
}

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

	it('links the item to a family found through a member, hiding families it shows in', async () => {
		api.listMediaLinks.mockResolvedValueOnce([own, doeRoe]).mockResolvedValue([own, doeRoe, roePoe]);
		api.searchPersons.mockResolvedValue(janeResult);
		api.getPerson.mockResolvedValue(janeDetail);
		api.linkMedia.mockResolvedValue({ ...item, id: 'm-5', entity_type: 'family', entity_id: 'f-2' });
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		render(MediaLinks, { media: item });

		await pickJaneForFamily();

		const choices = await screen.findByRole('list', { name: 'Families of Jane Roe' });
		expect(api.getPerson).toHaveBeenCalledWith('p-2');
		// The family the item already shows in is not offered again.
		expect(within(choices).queryByRole('button', { name: 'John Doe & Jane Roe' })).toBeNull();
		expect(within(choices).getByRole('button', { name: 'Abe Roe & Ida Roe' })).toBeDefined();
		await fireEvent.click(within(choices).getByRole('button', { name: 'Jane Roe & Sam Poe' }));

		await waitFor(() => expect(api.linkMedia).toHaveBeenCalledWith('m-1', { entity_type: 'family', entity_id: 'f-2' }));
		const shown = await screen.findByRole('region', { name: 'Also shown with' });
		const link = await within(shown).findByRole('link', { name: 'Jane Roe & Sam Poe' });
		expect(link.getAttribute('href')).toBe('/families/f-2');
		// The picker clears for the next link.
		expect(screen.queryByRole('list', { name: 'Families of Jane Roe' })).toBeNull();
	});

	it('says when the item already shows with every family of the member', async () => {
		api.listMediaLinks.mockResolvedValue([own, doeRoe]);
		api.searchPersons.mockResolvedValue(janeResult);
		api.getPerson.mockResolvedValue({ ...janeDetail, families_as_partner: [janeDetail.families_as_partner[0]], family_as_child: undefined });
		render(MediaLinks, { media: item });

		await pickJaneForFamily();

		expect(await screen.findByText('This item already shows with each family of Jane Roe.')).toBeDefined();
	});

	it('links the item to a searched source, hiding sources it shows in', async () => {
		api.listMediaLinks.mockResolvedValueOnce([own, census]).mockResolvedValue([own, census, bible]);
		api.searchSources.mockResolvedValue({
			sources: [
				{ id: 's-1', title: '1920 Census', version: 1 },
				{ id: 's-2', title: 'Doe Family Bible', version: 1 }
			],
			total: 2,
			query: 'Doe'
		});
		api.linkMedia.mockResolvedValue({ ...item, id: 'm-6', entity_type: 'source', entity_id: 's-2' });
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Doe' } });

		const choices = await screen.findByRole('list', { name: 'Sources to link' }, { timeout: 1500 });
		expect(api.searchSources).toHaveBeenCalledWith('Doe', 20);
		// The source the item already shows in is not offered again.
		expect(within(choices).queryByRole('button', { name: '1920 Census' })).toBeNull();
		await fireEvent.click(within(choices).getByRole('button', { name: 'Doe Family Bible' }));

		await waitFor(() => expect(api.linkMedia).toHaveBeenCalledWith('m-1', { entity_type: 'source', entity_id: 's-2' }));
		const shown = await screen.findByRole('region', { name: 'Also shown with' });
		const link = await within(shown).findByRole('link', { name: 'Doe Family Bible' });
		expect(link.getAttribute('href')).toBe('/sources/s-2');
		expect(screen.queryByRole('list', { name: 'Sources to link' })).toBeNull();
	});

	it('reaches every source sharing a title through More sources', async () => {
		api.listMediaLinks.mockResolvedValue([own]);
		const censuses = (n: number) =>
			Array.from({ length: n }, (_, i) => ({ id: `s-${i + 1}`, title: 'Census', call_number: `C${i + 1}`, version: 1 }));
		api.searchSources.mockImplementation(async (q: string, limit: number) => ({
			sources: censuses(Math.min(limit, 25)),
			total: Math.min(limit, 25),
			query: q
		}));
		api.linkMedia.mockResolvedValue({ ...item, id: 'm-9', entity_type: 'source', entity_id: 's-25' });
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Census' } });
		const choices = await screen.findByRole('list', { name: 'Sources to link' }, { timeout: 1500 });
		expect(within(choices).getAllByRole('button')).toHaveLength(8);

		// The first reply holds 20 of 25; the second press shows past them, so it asks for more.
		for (const shown of [16, 24, 25]) {
			await fireEvent.click(screen.getByRole('button', { name: 'More sources' }));
			await waitFor(() =>
				expect(within(screen.getByRole('list', { name: 'Sources to link' })).getAllByRole('button')).toHaveLength(shown)
			);
		}
		expect(api.searchSources).toHaveBeenLastCalledWith('Census', 40);
		expect(screen.queryByRole('button', { name: 'More sources' })).toBeNull();
		const list = screen.getByRole('list', { name: 'Sources to link' });
		await fireEvent.click(within(list).getAllByRole('button', { name: 'Census' })[24]);
		await waitFor(() => expect(api.linkMedia).toHaveBeenCalledWith('m-1', { entity_type: 'source', entity_id: 's-25' }));
	});

	it("keeps another item's owners out when a link finishes after the lightbox moves on", async () => {
		let finish: (value: Media) => void = () => {};
		api.listMediaLinks.mockImplementation(async (id: string) => (id === 'm-1' ? [own] : [{ ...own, media_id: 'm-9' }, jane]));
		api.searchSources.mockResolvedValue({ sources: [{ id: 's-2', title: 'Doe Family Bible', version: 1 }], total: 1, query: 'Doe' });
		api.linkMedia.mockReturnValue(new Promise<Media>((resolve) => (finish = resolve)));
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		const { rerender } = render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Doe' } });
		const choices = await screen.findByRole('list', { name: 'Sources to link' }, { timeout: 1500 });
		await fireEvent.click(within(choices).getByRole('button', { name: 'Doe Family Bible' }));

		await rerender({ media: { ...item, id: 'm-9', entity_id: 'p-9' } });
		expect(await screen.findByRole('link', { name: 'Jane Roe' })).toBeDefined();
		api.listMediaLinks.mockClear();
		finish({ ...item, id: 'm-6', entity_type: 'source', entity_id: 's-2' });

		await waitFor(() => expect((screen.getByRole('combobox', { name: 'Link to a' }) as HTMLSelectElement).disabled).toBe(false));
		expect(api.listMediaLinks).not.toHaveBeenCalledWith('m-1');
		expect(screen.getByRole('link', { name: 'Jane Roe' })).toBeDefined();
	});

	it('says when a source search finds nothing', async () => {
		api.listMediaLinks.mockResolvedValue([own]);
		api.searchSources.mockResolvedValue({ sources: [], total: 0, query: 'Zzz' });
		render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Zzz' } });

		expect(await screen.findByText('No sources found.', {}, { timeout: 1500 })).toBeDefined();
	});

	it('says when the item already shows with every source found', async () => {
		api.listMediaLinks.mockResolvedValue([own, census]);
		api.searchSources.mockResolvedValue({
			sources: [{ id: 's-1', title: '1920 Census', version: 1 }],
			total: 1,
			query: 'Cen'
		});
		render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Cen' } });

		expect(
			await screen.findByText('This item already shows with each source found.', {}, { timeout: 1500 })
		).toBeDefined();
	});

	it('shows a failed source search', async () => {
		api.listMediaLinks.mockResolvedValue([own]);
		api.searchSources.mockRejectedValue({ message: 'Server unavailable' });
		render(MediaLinks, { media: item });

		await fireEvent.change(await screen.findByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
		await fireEvent.input(await screen.findByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'Doe' } });

		expect((await screen.findByRole('alert', {}, { timeout: 1500 })).textContent).toContain('Server unavailable');
		expect(screen.queryByText('No sources found.')).toBeNull();
	});

	it('does not search sources for a query under two characters', async () => {
		vi.useFakeTimers();
		try {
			api.listMediaLinks.mockResolvedValue([own]);
			render(MediaLinks, { media: item });

			await fireEvent.change(screen.getByRole('combobox', { name: 'Link to a' }), { target: { value: 'source' } });
			await fireEvent.input(screen.getByRole('searchbox', { name: 'Link to a source' }), { target: { value: 'D' } });
			await vi.advanceTimersByTimeAsync(400);

			expect(api.searchSources).not.toHaveBeenCalled();
		} finally {
			vi.useRealTimers();
		}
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

	it('reloads a stale item and asks again instead of deleting it with the new version', async () => {
		api.listMediaLinks.mockResolvedValue([own, jane]);
		api.deleteMedia.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Version conflict' });
		api.deleteMedia.mockResolvedValue(undefined);
		api.getMedia.mockResolvedValue({ ...item, version: 2 });
		const onUpdate = vi.fn();
		const onDeleted = vi.fn();
		const { rerender } = render(MediaLinks, { media: item, onUpdate, onDeleted });

		await fireEvent.click(await screen.findByRole('button', { name: 'Delete everywhere' }));
		const confirm = await screen.findByRole('alertdialog');
		await fireEvent.click(within(confirm).getByRole('button', { name: 'Delete' }));

		expect(await within(confirm).findByText(/changed elsewhere and has been reloaded/)).toBeDefined();
		expect(onUpdate).toHaveBeenCalledWith({ ...item, version: 2 });
		expect(api.deleteMedia).toHaveBeenCalledTimes(1);
		expect(onDeleted).not.toHaveBeenCalled();

		// Confirming again deletes the reloaded version.
		await rerender({ media: { ...item, version: 2 }, onUpdate, onDeleted });
		await fireEvent.click(within(confirm).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(api.deleteMedia).toHaveBeenLastCalledWith('m-1', 2, { everywhere: true }));
		await waitFor(() => expect(onDeleted).toHaveBeenCalled());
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
