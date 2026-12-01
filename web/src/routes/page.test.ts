import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import DashboardPage from './+page.svelte';
import dashboardSource from './+page.svelte?raw';
import * as apiModule from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			listPersons: vi.fn(),
			listFamilies: vi.fn(),
			getDiscoveryFeed: vi.fn()
		}
	};
});

const { branchState, returnToMainline, onboarding, home, clearHomePerson } = vi.hoisted(() => ({
	branchState: { id: null as string | null, branch: null as { name: string } | null },
	returnToMainline: vi.fn(),
	onboarding: { completed: false },
	home: { person: null as { id: string; given_name: string; surname: string; version: number } | null, loaded: false },
	clearHomePerson: vi.fn()
}));

vi.mock('#lib/stores/homePerson.svelte.js', () => ({ homePerson: home, clearHomePerson }));

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({
	activeBranch: branchState,
	returnToMainline
}));

vi.mock('#lib/stores/onboardingSettings.svelte.js', () => ({
	onboardingState: onboarding,
	setOnboardingCompleted: vi.fn()
}));

function emptyLists() {
	vi.mocked(apiModule.api.listPersons).mockResolvedValue({
		items: [],
		total: 0
	} as unknown as apiModule.PersonList);
	vi.mocked(apiModule.api.listFamilies).mockResolvedValue({
		items: [],
		total: 0
	} as unknown as Awaited<ReturnType<typeof apiModule.api.listFamilies>>);
}

describe('Dashboard', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		branchState.branch = null;
		onboarding.completed = false;
		home.person = null;
		home.loaded = false;
		emptyLists();
		vi.mocked(apiModule.api.getDiscoveryFeed).mockResolvedValue({
			items: [],
			total: 0
		} as unknown as apiModule.DiscoveryFeedResponse);
	});

	it('shows the onboarding wizard for an empty mainline', async () => {
		render(DashboardPage);
		await waitFor(() => expect(screen.getByText('Welcome to My Family')).toBeTruthy());
	});

	it('never shows the onboarding wizard on a research branch, even with no people in view (#825)', async () => {
		branchState.id = 'b-1';
		render(DashboardPage);
		await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
		expect(screen.queryByText('Welcome to My Family')).toBeNull();
	});

	it.each([
		['the mainline', null],
		['a branch', 'b-1']
	])('shows an error, not the onboarding wizard, when loading fails on %s', async (_, branchId) => {
		branchState.id = branchId;
		vi.mocked(apiModule.api.listPersons).mockRejectedValue(new Error('boom'));
		const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
		render(DashboardPage);
		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('Failed to load the dashboard');
		expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
		expect(screen.queryByText('Welcome to My Family')).toBeNull();
		spy.mockRestore();
	});

	it('loads the dashboard on Retry after a failure', async () => {
		onboarding.completed = true;
		vi.mocked(apiModule.api.listPersons).mockRejectedValueOnce(new Error('boom'));
		const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
		render(DashboardPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Retry' }));
		await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
		spy.mockRestore();
	});

	it('says which dashboard figures are mainline while a branch is active', async () => {
		branchState.id = 'b-1';
		render(DashboardPage);
		await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
		const note = screen.getByRole('note');
		expect(note.textContent).toContain('recent people and families follow your branch');
		expect(note.textContent).toContain('research suggestions still come from the mainline');
	});

	it('shows no mainline notice on the mainline', async () => {
		onboarding.completed = true;
		render(DashboardPage);
		await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
		expect(screen.queryByRole('note')).toBeNull();
	});

	/*
	 * The in-sentence import link was set apart by colour alone, under 3:1
	 * against the text around it; axe `link-in-text-block` (#1116). The e2e
	 * store is never empty, so this checks the stylesheet instead.
	 */
	it('underlines the import link in the empty Recent People sentence', async () => {
		emptyLists();
		onboarding.completed = true;
		render(DashboardPage);
		const link = await screen.findByRole('link', { name: 'Import a GEDCOM file' });
		expect(link.closest('p')?.classList.contains('empty')).toBe(true);

		const rule = dashboardSource.match(/\n\t\.empty a \{([^}]*)\}/)?.[1] ?? '';
		expect(rule).toMatch(/text-decoration:\s*underline/);
	});

	describe('You in the tree', () => {
		beforeEach(() => {
			auth.phase = 'open';
		});
		afterEach(() => {
			auth.phase = 'loading';
		});

		function somePeople() {
			vi.mocked(apiModule.api.listPersons).mockResolvedValue({
				items: [],
				total: 3
			} as unknown as apiModule.PersonList);
		}

		it('shows the home person with chart links and a way to clear them', async () => {
			somePeople();
			home.loaded = true;
			home.person = { id: 'me-1', given_name: 'Ada', surname: 'Home', version: 1 };
			render(DashboardPage);

			const card = await screen.findByTestId('home-person-card');
			expect(card.textContent).toContain('Ada');
			expect(screen.getByRole('link', { name: 'Your tree' }).getAttribute('href')).toBe('/tree');
			expect(screen.getByRole('link', { name: 'Your pedigree' }).getAttribute('href')).toBe('/pedigree');
			expect(screen.getByRole('link', { name: 'Your descendants' }).getAttribute('href')).toBe('/descendancy');

			clearHomePerson.mockResolvedValue(undefined);
			await fireEvent.click(screen.getByRole('button', { name: 'Not me' }));
			expect(clearHomePerson).toHaveBeenCalled();
		});

		it('shows a failed clear inline', async () => {
			somePeople();
			home.loaded = true;
			home.person = { id: 'me-1', given_name: 'Ada', surname: 'Home', version: 1 };
			clearHomePerson.mockRejectedValue(new Error('boom'));
			render(DashboardPage);

			await fireEvent.click(await screen.findByRole('button', { name: 'Not me' }));
			expect((await screen.findByRole('alert')).textContent).toContain('Could not clear who you are');
		});

		it('says how to choose who you are when no one is chosen', async () => {
			somePeople();
			home.loaded = true;
			render(DashboardPage);

			const card = await screen.findByTestId('home-person-card');
			expect(card.textContent).toContain('This is me');
			expect(screen.getByRole('link', { name: 'Browse people' }).getAttribute('href')).toBe('/persons');
		});

		it('is hidden from a visitor, who has no home person', async () => {
			somePeople();
			home.loaded = true;
			auth.phase = 'visitor';
			render(DashboardPage);
			await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
			expect(screen.queryByTestId('home-person-card')).toBeNull();
		});

		it('is hidden in an empty tree, and until the home person is known', async () => {
			onboarding.completed = true;
			render(DashboardPage);
			await waitFor(() => expect(screen.getByText('Recent People')).toBeTruthy());
			expect(screen.queryByTestId('home-person-card')).toBeNull();
		});
	});
});
