/**
 * The Back link on every route (#2147): a page below the main navigation links
 * back to the full URL the user came from, and to nowhere when it was opened
 * directly. The routes come from the files, so a new page is covered too.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import type { Component } from 'svelte';
import TrackedPage from '#lib/test/TrackedPage.svelte';
import { appNavigation, resetRouter } from '#lib/test/fakeRouter.svelte.js';
import { isNavDestination } from '#lib/navigation.js';

vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

const ORIGIN = '/persons?status=possible&page=2';

const modules = import.meta.glob<{ default: Component }>('./**/+page.svelte');
const pages = Object.entries(modules)
	.map(([file, load]) => ({ route: file.replace(/^\.|\/\+page\.svelte$/g, '') || '/', load }))
	// The sign-in pages stand outside the app shell, with no trail.
	.filter(({ route }) => !['/join', '/reset-password'].includes(route))
	.map(({ route, load }) => {
		const params: Record<string, string> = {};
		const path = route.replace(/\[(\w+)\]/g, (_, name) => (params[name] = `${name}-1`));
		return { route, path, params, load };
	});
const below = pages.filter(({ path }) => !isNavDestination(path));
const inNav = pages.filter(({ path }) => isNavDestination(path));

const backLinks = () => screen.queryAllByRole('link', { name: '← Back' }).map((a) => a.getAttribute('href'));

async function show({ path, params, load }: (typeof pages)[number], from?: string) {
	const { default: Page } = await load();
	resetRouter(path, params, { from });
	render(TrackedPage, { props: { Page } });
}

beforeEach(() => {
	// Every record fails to load, so a header is seen both while loading and after it.
	vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 500 })));
	vi.spyOn(console, 'error').mockImplementation(() => {});
});

afterEach(() => {
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

const settled = () => new Promise((resolve) => setTimeout(resolve, 20));

describe('Back link', () => {
	it('covers pages of both kinds', () => {
		expect(below.map((p) => p.route)).toEqual(
			expect.arrayContaining(['/persons/[id]', '/evidence/conflicts/[id]', '/persons/add', '/search', '/tree/[id]'])
		);
		expect(inNav.map((p) => p.route)).toEqual(expect.arrayContaining(['/', '/persons', '/tree', '/import']));
	});

	it.each(below)('$route returns to where the user came from', async (entry) => {
		await show(entry, ORIGIN);
		await waitFor(() => expect(backLinks()).toEqual([ORIGIN]));
		// Moving within the page (a tab, an option) keeps the origin.
		await appNavigation.goto(`${entry.path}?tab=history`);
		await settled();
		expect(backLinks()).toEqual([ORIGIN]);
	});

	it.each(below)('$route opened directly has none', async (entry) => {
		await show(entry);
		await settled();
		expect(document.querySelector('[data-history-back]')).toBeNull();
	});

	it.each(inNav)('$route is in the main navigation and has none', async (entry) => {
		await show(entry, ORIGIN);
		await settled();
		expect(document.querySelector('[data-history-back]')).toBeNull();
	});
});
