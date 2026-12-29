import { describe, it, expect, vi, beforeEach } from 'vitest';
import { isRedirect } from '@sveltejs/kit';
import * as apiModule from '#lib/api/client.js';
import { loadHomeChart, loadTreeEntry } from './homeChart.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { getHomePerson: vi.fn(), listPersons: vi.fn() } };
});

describe('loadHomeChart', () => {
	beforeEach(() => vi.clearAllMocks());

	it.each(['tree', 'pedigree', 'descendancy', 'ahnentafel'] as const)(
		'starts the %s from the home person',
		async (chart) => {
			vi.mocked(apiModule.api.getHomePerson).mockResolvedValue({
				person: { id: 'me-1' } as apiModule.Person
			});
			const thrown = await loadHomeChart(chart).catch((e: unknown) => e);
			expect(isRedirect(thrown)).toBe(true);
			expect(thrown).toMatchObject({ status: 307, location: `/${chart}/me-1` });
		}
	);

	it('renders the route when no home person is set', async () => {
		vi.mocked(apiModule.api.getHomePerson).mockResolvedValue({});
		await expect(loadHomeChart('pedigree')).resolves.toEqual({ loadFailed: false });
	});

	it('says the load failed when the setting cannot be read', async () => {
		vi.mocked(apiModule.api.getHomePerson).mockRejectedValue(new Error('offline'));
		await expect(loadHomeChart('pedigree')).resolves.toEqual({ loadFailed: true });
	});
});

describe('loadTreeEntry', () => {
	beforeEach(() => vi.clearAllMocks());

	it('starts /tree from the home person when one is set', async () => {
		vi.mocked(apiModule.api.getHomePerson).mockResolvedValue({
			person: { id: 'me-1' } as apiModule.Person
		});
		const thrown = await loadTreeEntry().catch((e: unknown) => e);
		expect(isRedirect(thrown)).toBe(true);
		expect(thrown).toMatchObject({ status: 307, location: '/tree/me-1' });
		expect(apiModule.api.listPersons).not.toHaveBeenCalled();
	});

	it('falls back to the top (earliest-born) person in the tree when no home person is set', async () => {
		vi.mocked(apiModule.api.getHomePerson).mockResolvedValue({});
		vi.mocked(apiModule.api.listPersons).mockResolvedValue({
			items: [{ id: 'top-ancestor-1' } as apiModule.Person],
			total: 10,
			limit: 1,
			offset: 0
		});
		const thrown = await loadTreeEntry().catch((e: unknown) => e);
		expect(apiModule.api.listPersons).toHaveBeenCalledWith({
			limit: 1,
			sort: 'birth_date',
			order: 'asc'
		});
		expect(isRedirect(thrown)).toBe(true);
		expect(thrown).toMatchObject({ status: 307, location: '/tree/top-ancestor-1' });
	});

	it('renders the empty tree state only when the database has no people', async () => {
		vi.mocked(apiModule.api.getHomePerson).mockResolvedValue({});
		vi.mocked(apiModule.api.listPersons).mockResolvedValue({
			items: [],
			total: 0,
			limit: 1,
			offset: 0
		});
		await expect(loadTreeEntry()).resolves.toEqual({});
	});
});
