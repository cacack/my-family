import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import { createRawSnippet, flushSync } from 'svelte';
import Layout from './+layout.svelte';
import { auth } from '#lib/stores/auth.svelte.js';
import { invalidateAll } from '$app/navigation';
import { loadHomePerson, resetHomePerson } from '#lib/stores/homePerson.svelte.js';
import { api, type Account, type SearchResult } from '#lib/api/client.js';

vi.mock('$app/navigation', () => ({ goto: vi.fn(), invalidateAll: vi.fn(), afterNavigate: vi.fn() }));
vi.mock('$app/state', () => ({ page: { url: new URL('http://localhost/'), route: { id: '/' } } }));

// The real auth state, so the layout reacts when a test changes who is viewing;
// only the server calls are stubbed.
vi.mock('#lib/stores/auth.svelte.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/stores/auth.svelte.js')>()),
	loadAuth: vi.fn(),
	recheckSession: vi.fn()
}));

vi.mock('#lib/stores/homePerson.svelte.js', () => ({
	homePerson: { person: null, loaded: false },
	loadHomePerson: vi.fn(),
	resetHomePerson: vi.fn()
}));

vi.mock('#lib/stores/appConfig.svelte.js', () => ({
	loadAppConfig: vi.fn(),
	getAppConfig: () => ({ demo_mode: false })
}));

vi.mock('#lib/stores/activeBranch.svelte.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/stores/activeBranch.svelte.js')>()),
	revalidateActiveBranch: vi.fn()
}));

const account = (id: string) => ({ id, username: id, role: 'owner' }) as unknown as Account;

/** A page that counts how often it is mounted. */
let mounts = 0;
const children = createRawSnippet(() => ({
	render: () => '<p>page</p>',
	setup: () => {
		mounts++;
	}
}));

describe('root layout: a new viewer', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mounts = 0;
		auth.phase = 'signed-in';
		auth.account = account('a-1');
		auth.visitorsWelcome = true;
		auth.previewAs = null;
	});

	it.each([
		['already signed in', 'signed-in', account('a-1')],
		['in open mode', 'open', null],
		['as a visitor', 'visitor', null]
	] as const)('does not re-run the route loads when the app starts %s (#1594)', (_, phase, who) => {
		auth.phase = 'loading';
		auth.account = null;
		render(Layout, { children });
		flushSync();
		expect(loadHomePerson).not.toHaveBeenCalled();

		auth.account = who;
		auth.phase = phase;
		flushSync();

		expect(mounts).toBe(1);
		expect(loadHomePerson).toHaveBeenCalledTimes(1);
		expect(invalidateAll).not.toHaveBeenCalled();
	});

	// The route loads ran before anyone was signed in, or while the server was unreachable.
	it.each(['signed-out', 'setup', 'error'] as const)(
		're-runs the route loads once when the app starts at %s and a viewer follows',
		(phase) => {
			auth.phase = 'loading';
			auth.account = null;
			render(Layout, { children });
			flushSync();
			auth.phase = phase;
			flushSync();
			expect(invalidateAll).not.toHaveBeenCalled();

			auth.account = account('a-1');
			auth.phase = 'signed-in';
			flushSync();

			expect(loadHomePerson).toHaveBeenCalledTimes(1);
			expect(invalidateAll).toHaveBeenCalledTimes(1);
		}
	);

	it('refetches when a different account takes over', () => {
		render(Layout, { children });
		flushSync();

		auth.account = account('a-2');
		flushSync();

		expect(mounts).toBe(2);
		expect(resetHomePerson).toHaveBeenCalledTimes(2);
		expect(loadHomePerson).toHaveBeenCalledTimes(2);
		expect(invalidateAll).toHaveBeenCalledTimes(1);
	});

	it('forgets the home person, refetches, and rebuilds the page', () => {
		render(Layout, { children });
		flushSync();
		expect(mounts).toBe(1);
		expect(resetHomePerson).toHaveBeenCalledTimes(1);
		expect(loadHomePerson).toHaveBeenCalledTimes(1);
		expect(invalidateAll).not.toHaveBeenCalled();

		// Signing out while visitors are let in keeps the app on screen.
		auth.phase = 'visitor';
		auth.account = null;
		flushSync();

		expect(mounts).toBe(2);
		expect(resetHomePerson).toHaveBeenCalledTimes(2);
		expect(loadHomePerson).toHaveBeenCalledTimes(2);
		expect(invalidateAll).toHaveBeenCalledTimes(1);
		// Reset runs before the load, so no page shows the last viewer's choice.
		expect(vi.mocked(resetHomePerson).mock.invocationCallOrder[1]).toBeLessThan(
			vi.mocked(loadHomePerson).mock.invocationCallOrder[1]
		);
	});

	it('keeps the page when the same account is refreshed', () => {
		render(Layout, { children });
		flushSync();

		auth.account = account('a-1'); // e.g. recheckSession or a profile edit
		flushSync();

		expect(mounts).toBe(1);
		expect(loadHomePerson).toHaveBeenCalledTimes(1);
		expect(invalidateAll).not.toHaveBeenCalled();
	});

	it('rebuilds the page when the owner starts or stops a preview, under its banner (#1413)', () => {
		render(Layout, { children });
		flushSync();

		auth.previewAs = 'visitor';
		flushSync();
		expect(mounts).toBe(2);
		expect(loadHomePerson).toHaveBeenCalledTimes(2);
		expect(invalidateAll).toHaveBeenCalledTimes(1);
		expect(screen.getByText(/as a visitor who is not signed in does/)).toBeDefined();

		auth.previewAs = null;
		flushSync();
		expect(mounts).toBe(3);
		expect(invalidateAll).toHaveBeenCalledTimes(2);
		expect(screen.queryByText(/as a visitor who is not signed in does/)).toBeNull();
	});
});

// The header search box sits outside the page's key block, so it is rebuilt
// for a new viewer on its own (#1675).
describe('root layout: header search and a new viewer', () => {
	const living = { id: 'p-1', given_name: 'Alice', surname: 'Living' } as SearchResult;

	beforeEach(() => {
		vi.clearAllMocks();
		auth.phase = 'signed-in';
		auth.account = account('a-1');
		auth.visitorsWelcome = true;
		auth.previewAs = null;
		vi.spyOn(api, 'searchPersons').mockResolvedValue({ items: [living], total: 1 });
	});

	/** Search the header box and wait for the result to show, then leave the box. */
	async function searchAndBlur() {
		const input = screen.getByRole('combobox');
		await fireEvent.input(input, { target: { value: 'Living' } });
		await fireEvent.keyDown(input, { key: 'Enter' });
		await waitFor(() => expect(screen.getByText('Alice Living')).toBeDefined());
		await fireEvent.blur(input);
		await waitFor(() => expect(screen.queryByText('Alice Living')).toBeNull());
	}

	it('drops the signed-in results when a visitor takes over', async () => {
		render(Layout, { children });
		flushSync();
		await searchAndBlur();

		auth.phase = 'visitor';
		auth.account = null;
		flushSync();

		const input = screen.getByRole('combobox') as HTMLInputElement;
		await fireEvent.focus(input);
		expect(input.value).toBe('');
		expect(screen.queryByText('Alice Living')).toBeNull();
		expect(api.searchPersons).toHaveBeenCalledTimes(1);
	});

	it('drops the results when the owner starts a visitor preview', async () => {
		render(Layout, { children });
		flushSync();
		await searchAndBlur();

		auth.previewAs = 'visitor';
		flushSync();

		const input = screen.getByRole('combobox') as HTMLInputElement;
		await fireEvent.focus(input);
		expect(input.value).toBe('');
		expect(screen.queryByText('Alice Living')).toBeNull();
	});

	it('keeps the results for the same viewer, so refocusing reopens them (#1022)', async () => {
		render(Layout, { children });
		flushSync();
		await searchAndBlur();

		auth.account = account('a-1'); // e.g. recheckSession or a profile edit
		flushSync();

		await fireEvent.focus(screen.getByRole('combobox'));
		expect(screen.getByText('Alice Living')).toBeDefined();
		expect(api.searchPersons).toHaveBeenCalledTimes(1);
	});
});
