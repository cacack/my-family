import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import Page from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import type { Media, MediaAwaitingFile } from '#lib/api/client.js';
import { currentPath, historyLength, resetRouter } from '#lib/test/fakeRouter.svelte.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { listMediaAwaitingFile: vi.fn() } };
});

vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

function entry(id: string, owner_name: string, media: Partial<Media> = {}): MediaAwaitingFile {
	return {
		owner_name,
		media: {
			id,
			entity_type: 'person',
			entity_id: `owner-of-${id}`,
			title: `Item ${id}`,
			mime_type: 'image/jpeg',
			filename: '',
			file_size: 0,
			has_content: false,
			version: 1,
			created_at: '2026-01-01T00:00:00Z',
			...media
		}
	};
}

const list = vi.mocked(apiModule.api.listMediaAwaitingFile);

describe('Media Without Files page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resetRouter('/media/awaiting-file');
	});

	it('shows the count and each item with a link to its owner (#1579)', async () => {
		list.mockResolvedValue({
			items: [
				entry('1', 'Ada Waiting', { title: '<b>Portrait</b>', files: [{ path: 'photos/portrait.jpg' }] }),
				entry('2', 'Ben & Ada', { entity_type: 'family' }),
				entry('3', 'Parish register', { entity_type: 'source' }),
				entry('4', '', { entity_type: 'family', title: '', files: [{ path: 'C:\\scans\\deed.jpg' }] })
			],
			total: 4,
			library_timed_out: false
		});
		render(Page);

		expect(await screen.findByText('4 media items without a file')).toBeDefined();
		const rows = within(screen.getByRole('list', { name: 'Media without files' })).getAllByRole('listitem');
		expect(rows.map((row) => row.querySelector('.title')?.textContent)).toEqual(['<b>Portrait</b>', 'Item 2', 'Item 3', 'deed.jpg']);
		expect(rows.map((row) => row.querySelector('.owner')?.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
			'Person: Ada Waiting',
			'Family: Ben & Ada',
			'Source: Parish register',
			'Family: Unnamed family'
		]);
		expect(rows.map((row) => within(row).getByRole('link').getAttribute('href'))).toEqual([
			'/persons/owner-of-1',
			'/families/owner-of-2',
			'/sources/owner-of-3',
			'/families/owner-of-4'
		]);
		expect(within(rows[0]).getByText('photos/portrait.jpg')).toBeDefined();
		expect(screen.queryByTestId('empty-state')).toBeNull();
		expect(screen.queryByRole('note')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Next' })).toBeNull();
	});

	it('says when the media library did not answer in time', async () => {
		list.mockResolvedValue({ items: [entry('1', 'Ada')], total: 1, library_timed_out: true });
		render(Page);
		expect((await screen.findByRole('note')).textContent).toContain('The media folder did not answer in time');
	});

	it('shows an empty state when no item is waiting (#1579)', async () => {
		list.mockResolvedValue({ items: [], total: 0, library_timed_out: false });
		render(Page);
		expect((await screen.findByTestId('empty-state')).textContent).toContain('No media is waiting for a file.');
		expect(screen.queryByText(/without a file$/)).toBeNull();
	});

	it('pages through the URL', async () => {
		list.mockImplementation(async ({ offset }) => ({ items: [entry(`at-${offset}`, 'Ada')], total: 51, library_timed_out: false }));
		render(Page);
		await screen.findByText('Item at-0');
		expect(list).toHaveBeenCalledWith({ limit: 50, offset: 0 });
		expect(screen.getByText('Page 1 of 2')).toBeDefined();

		await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
		await screen.findByText('Item at-50');
		expect(currentPath()).toBe('/media/awaiting-file?page=2');
		expect(historyLength()).toBe(2);
		expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('moves off a page past the last, as when files were attached meanwhile', async () => {
		resetRouter('/media/awaiting-file?page=3');
		list.mockImplementation(async ({ offset }) => ({ items: offset > 0 ? [] : [entry('1', 'Ada')], total: 1, library_timed_out: false }));
		render(Page);
		await screen.findByText('Item 1');
		await waitFor(() => expect(currentPath()).toBe('/media/awaiting-file'));
		expect(screen.getByText('1 media item without a file')).toBeDefined();
	});

	it('offers a retry when the list cannot be read', async () => {
		vi.spyOn(console, 'error').mockImplementation(() => {});
		list.mockRejectedValueOnce(new Error('boom'));
		list.mockResolvedValue({ items: [entry('1', 'Ada')], total: 1, library_timed_out: false });
		render(Page);
		await screen.findByText('Failed to load media without files. Please try again.');
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
		await screen.findByText('Item 1');
	});
});
