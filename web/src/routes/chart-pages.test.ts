/**
 * What the chart pages say around the chart: the origin its Back link keeps
 * (#1026), its breadcrumb (#2146), the tab title (#1119) and the keyboard hints (#1123). The behaviour is shared, so
 * one table covers the pages that have it.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import PedigreePage from './pedigree/[id]/+page.svelte';
import DescendancyPage from './descendancy/[id]/+page.svelte';
import TreePage from './tree/[id]/+page.svelte';
import AhnentafelPage from './ahnentafel/[id]/+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { DEFAULT_SHORTCUTS, keyLabel, type ShortcutContext } from '#lib/keyboard/shortcuts.js';
import TrackedPage from '#lib/test/TrackedPage.svelte';
import { appNavigation, back, resetRouter } from '#lib/test/fakeRouter.svelte.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPedigree: vi.fn(),
			getDescendancy: vi.fn(),
			getTree: vi.fn(),
			getAhnentafel: vi.fn()
		}
	};
});

vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

const ROOT = { id: 'p-1', given_name: 'Victoria', surname: 'Hanover', generation: 0 };
const CHILD = { id: 'p-2', given_name: 'Edward', surname: 'Wettin', generation: 1 };

beforeEach(() => {
	vi.clearAllMocks();
	vi.mocked(apiModule.api.getPedigree).mockResolvedValue({
		root: ROOT,
		total_ancestors: 0,
		max_generation: 0
	} as unknown as apiModule.Pedigree);
	vi.mocked(apiModule.api.getDescendancy).mockResolvedValue({
		root: { ...ROOT, children: [CHILD] },
		total_descendants: 1,
		max_generation: 1
	} as unknown as apiModule.Descendancy);
	vi.mocked(apiModule.api.getTree).mockResolvedValue({
		root: { ...ROOT, children: [CHILD] },
		total_ancestors: 0,
		total_descendants: 1
	} as unknown as apiModule.FamilyTree);
	vi.mocked(apiModule.api.getAhnentafel).mockResolvedValue({
		subject: { id: 'p-1', given_name: 'Victoria', surname: 'Hanover' },
		entries: [{ number: 1, generation: 0, id: 'p-1', given_name: 'Victoria', surname: 'Hanover' }],
		generations: 0,
		total_count: 1,
		known_count: 1,
		ancestor_slots: 0,
		known_ancestors: 0
	} as unknown as apiModule.AhnentafelResponse);
});

describe.each([
	{ name: 'tree', Page: TreePage },
	{ name: 'pedigree', Page: PedigreePage },
	{ name: 'descendancy', Page: DescendancyPage },
	{ name: 'ahnentafel', Page: AhnentafelPage }
])('$name Back link (#1026)', ({ name, Page }) => {
	it('keeps the origin when the chart moves on to another person', async () => {
		resetRouter(`/${name}/p-1`, { id: 'p-1' }, { from: '/families/f-9' });
		render(TrackedPage, { props: { Page } });
		await appNavigation.goto(`/${name}/p-2`);
		await appNavigation.goto(`/${name}/p-2?gens=6`, { replace: true });
		back();
		await waitFor(() =>
			expect(screen.getByRole('link', { name: '← Back' }).getAttribute('href')).toBe('/families/f-9')
		);
	});
});

describe.each([
	{ name: 'pedigree', Page: PedigreePage, load: () => vi.mocked(apiModule.api.getPedigree) },
	{ name: 'descendancy', Page: DescendancyPage, load: () => vi.mocked(apiModule.api.getDescendancy) },
	{ name: 'ahnentafel', Page: AhnentafelPage, load: () => vi.mocked(apiModule.api.getAhnentafel) }
])('$name breadcrumb (#2146)', ({ name, Page, load }) => {
	it("drops the last person's level while another person's chart loads", async () => {
		const level = () =>
			within(screen.getByRole('navigation', { name: 'Breadcrumb' })).queryByRole('link', { name: 'Victoria Hanover' });
		resetRouter(`/${name}/p-1`, { id: 'p-1' });
		render(Page);
		await waitFor(() => expect(level()?.getAttribute('href')).toBe('/persons/p-1'));

		load().mockReturnValue(new Promise<never>(() => {}));
		resetRouter(`/${name}/p-2`, { id: 'p-2' });
		await waitFor(() => expect(level()).toBeNull());
	});
});

describe.each([
	{ name: 'tree', Page: TreePage, title: 'Family Tree: Victoria Hanover | My Family' },
	{ name: 'pedigree', Page: PedigreePage, title: 'Pedigree: Victoria Hanover | My Family' },
	{ name: 'descendancy', Page: DescendancyPage, title: 'Descendancy: Victoria Hanover | My Family' }
])('$name tab title (#1119)', ({ name, Page, title }) => {
	it('names the person', async () => {
		resetRouter(`/${name}/p-1`, { id: 'p-1' });
		render(Page);
		await waitFor(() => expect(document.title).toBe(title));
	});
});

describe.each([
	{ name: 'tree', Page: TreePage, chart: /Family tree chart/ },
	{ name: 'pedigree', Page: PedigreePage, chart: /Pedigree chart/ },
	{ name: 'descendancy', Page: DescendancyPage, chart: /Descendancy chart/ }
])('$name keyboard hints (#1123)', ({ name, Page, chart }) => {
	const keys = DEFAULT_SHORTCUTS.filter((s) => s.context === name).flatMap((s) => s.keys);

	it('the aria-label and the hint name every key in the ? dialog group', async () => {
		resetRouter(`/${name}/p-1`, { id: 'p-1' });
		const { container } = render(Page);
		const label = (await screen.findByRole('application', { name: chart })).getAttribute('aria-label') ?? '';
		const hint = container.querySelector('.hint')?.textContent ?? '';
		expect(keys.length).toBeGreaterThan(0);
		for (const key of keys) {
			expect(label).toContain(`${keyLabel(key)}`);
			expect(hint).toContain(`${keyLabel(key)}`);
		}
	});
});

describe('chart shortcut groups (#1123)', () => {
	const group = (context: ShortcutContext) => DEFAULT_SHORTCUTS.filter((s) => s.context === context);

	it('the pedigree offers no key without a working handler (ArrowRight had none)', () => {
		expect(group('pedigree').map((s) => s.action)).not.toContain('navigate-spouse');
		expect(group('pedigree').flatMap((s) => s.keys)).not.toContain('ArrowRight');
	});

	it('the descendancy has a key back to the root', () => {
		expect(group('descendancy').map((s) => s.action)).toContain('navigate-root');
	});

	it('Home returns the descendancy selection to the root', async () => {
		resetRouter('/descendancy/p-1', { id: 'p-1' });
		render(DescendancyPage);
		await screen.findByRole('application', { name: /Descendancy chart/ });
		const status = screen.getByRole('status');

		await fireEvent.keyDown(window, { key: 'ArrowDown' });
		await waitFor(() => expect(status.textContent).toContain('Navigated to child: Edward Wettin'));

		await fireEvent.keyDown(window, { key: 'Home' });
		await waitFor(() => expect(status.textContent).toContain('Navigated to root: Victoria Hanover'));
	});
});
