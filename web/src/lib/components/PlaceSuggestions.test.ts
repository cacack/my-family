import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import PlaceSuggestions from './PlaceSuggestions.svelte';
import * as apiModule from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			listPlaceSuggestions: vi.fn(),
			aliasPlace: vi.fn(),
			dismissPlaceSuggestion: vi.fn()
		}
	};
});

const { branchState } = vi.hoisted(() => ({ branchState: { id: null as string | null } }));
vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: branchState }));

const kolnPair: apiModule.PlaceSuggestion = {
	place: { id: 'p-koln-accent', key: 'köln,germany', name: 'Köln, Germany', count: 1, version: 2 },
	target: { id: 'p-koln', key: 'koln,germany', name: 'Koln, Germany', count: 3, version: 0 },
	reasons: ['accents'],
	count: 4
};
const yorkPair: apiModule.PlaceSuggestion = {
	place: { id: 'p-york-wide', key: 'new  york,ny', name: 'New  York, NY', count: 1, version: 0 },
	target: { id: 'p-york', key: 'new york,ny', name: 'New York, NY', count: 2, version: 0 },
	reasons: ['compatibility', 'spaces'],
	count: 3
};

describe('PlaceSuggestions', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		vi.mocked(apiModule.api.listPlaceSuggestions).mockResolvedValue({ items: [kolnPair, yorkPair], total: 2 });
		vi.mocked(apiModule.api.aliasPlace).mockResolvedValue({
			id: kolnPair.place.id,
			key: kolnPair.place.key,
			name: kolnPair.place.name,
			count: 1,
			version: 3,
			resolves_to: kolnPair.target.id
		});
		vi.mocked(apiModule.api.dismissPlaceSuggestion).mockResolvedValue(undefined);
	});

	it('lists each pair with its reasons for an editor', async () => {
		signInAs('editor');
		render(PlaceSuggestions);
		const items = await screen.findAllByTestId('place-suggestion');
		expect(items).toHaveLength(2);
		expect(items[0].textContent).toContain('Köln, Germany');
		expect(items[0].textContent).toContain('Koln, Germany');
		expect(items[0].textContent).toContain('Differ only in accents');
		expect(items[1].textContent).toContain('Differ only in special characters and spacing');
		expect(screen.getByRole('button', { name: 'Join Köln, Germany to Koln, Germany' })).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Not the same: Köln, Germany and Koln, Germany' })).toBeTruthy();
	});

	it('accepts a pair by joining the place to its target at the version read', async () => {
		signInAs('editor');
		const onchange = vi.fn();
		render(PlaceSuggestions, { onchange });
		vi.mocked(apiModule.api.listPlaceSuggestions).mockResolvedValue({ items: [yorkPair], total: 1 });
		await fireEvent.click(await screen.findByRole('button', { name: 'Join Köln, Germany to Koln, Germany' }));
		await waitFor(() => expect(screen.getByRole('status').textContent).toContain('now belong to Koln, Germany'));
		expect(apiModule.api.aliasPlace).toHaveBeenCalledWith('p-koln-accent', 'p-koln', 2);
		expect(apiModule.api.dismissPlaceSuggestion).not.toHaveBeenCalled();
		expect(screen.getAllByTestId('place-suggestion')).toHaveLength(1);
		expect(onchange).toHaveBeenCalledOnce();
	});

	it('dismisses a pair', async () => {
		signInAs('editor');
		render(PlaceSuggestions);
		vi.mocked(apiModule.api.listPlaceSuggestions).mockResolvedValue({ items: [kolnPair], total: 1 });
		await fireEvent.click(await screen.findByRole('button', { name: 'Not the same: New York, NY and New York, NY' }));
		await waitFor(() => expect(screen.getByRole('status').textContent).toContain('will not be suggested again'));
		expect(apiModule.api.dismissPlaceSuggestion).toHaveBeenCalledWith('p-york-wide', 'p-york');
		expect(apiModule.api.aliasPlace).not.toHaveBeenCalled();
		expect(screen.getAllByTestId('place-suggestion')).toHaveLength(1);
	});

	it('shows a failed change and keeps the pair', async () => {
		signInAs('editor');
		vi.mocked(apiModule.api.aliasPlace).mockRejectedValue({ message: 'Version conflict' });
		render(PlaceSuggestions);
		await fireEvent.click(await screen.findByRole('button', { name: 'Join Köln, Germany to Koln, Germany' }));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Version conflict'));
		expect(screen.getAllByTestId('place-suggestion')).toHaveLength(2);
	});

	it('shows an empty state when there are none', async () => {
		signInAs('editor');
		vi.mocked(apiModule.api.listPlaceSuggestions).mockResolvedValue({ items: [], total: 0 });
		render(PlaceSuggestions);
		const empty = await screen.findByTestId('empty-state');
		expect(empty.textContent).toContain('No places look like the same place.');
		expect(screen.queryByRole('button', { name: /^Join/ })).toBeNull();
	});

	it('offers a retry when the list fails to load', async () => {
		signInAs('editor');
		vi.mocked(apiModule.api.listPlaceSuggestions).mockRejectedValueOnce(new Error('down'));
		render(PlaceSuggestions);
		await fireEvent.click(await screen.findByRole('button', { name: /retry/i }));
		expect(await screen.findAllByTestId('place-suggestion')).toHaveLength(2);
	});

	it('is not shown to a viewer or on a research branch', () => {
		signInAs('viewer');
		const { container } = render(PlaceSuggestions);
		expect(container.textContent?.trim()).toBe('');
		signInAs('editor');
		branchState.id = 'b-1';
		const onBranch = render(PlaceSuggestions);
		expect(onBranch.container.textContent?.trim()).toBe('');
		expect(apiModule.api.listPlaceSuggestions).not.toHaveBeenCalled();
	});
});
