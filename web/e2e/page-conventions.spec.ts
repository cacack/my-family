/**
 * Page conventions guard (#1114): the page container widths, the h1 style,
 * the breadcrumb trail and the back link in docs/CONVENTIONS.md ("Page
 * container", "Page heading", "Breadcrumbs", "Back links") hold on every route.
 *
 * At 1280px every list page's h1 starts at one x, so moving between two of
 * them does not shift the heading, and every detail page's h1 starts at one x.
 * Known exception (#1114, open): a record page (person, family, source,
 * repository, evidence) and the family group sheet set their h1 inside a card, so the h1
 * sits the card's padding (and avatar or icon) further in. Those pages are listed in
 * RECORD_PATHS; only their heading block (the breadcrumb) is held to the
 * detail x, and their h1 must still sit right of it, inside the card.
 * Every h1 has one computed size and weight. A page below the main nav has a
 * `Back` link to the page the user followed a link from, and no page has one
 * when opened directly (#2147). Every page but the home page shows one breadcrumb trail
 * (#2146) that ends with the page's own h1, and each crumb that links reads its
 * destination's h1. Pages are classified by path below, so a page that picks
 * a third width fails here.
 */
import { expect, test, type Page } from '@playwright/test';
import { isNavDestination } from '../src/lib/navigation';
import { DETAIL_ROUTES, STATIC_ROUTES } from './routes';
import { readSeed, type SeedData } from './seed';

// Routes the whole-app guards do not visit yet, but whose headings differed.
const EXTRA_ROUTES: ((s: SeedData) => string)[] = [
	(s) => `/quality/merge/${s.switcher.person.id}/${s.merge.person.id}`,
	(s) => `/branches/${s.switcher.branchId}/research`,
	(s) => `/repositories/${s.detail.repositoryId}`,
	(s) => `/evidence/analyses/${s.detail.analysisId}`,
	(s) => `/evidence/research-logs/${s.detail.researchLogId}`,
	(s) => `/evidence/proof-summaries/${s.detail.proofSummaryId}`,
	() => '/evidence/analyses/new',
	() => '/evidence/research-logs/new',
	() => '/evidence/proof-summaries/new',
	() => '/places/join',
	() => '/settings'
];

type Width = 'list' | 'detail' | 'chart';

// One record or a form; anything else not a chart is a list-width page.
const DETAIL_PATHS = [
	/^\/persons\/[^/]+$/,
	/^\/families\/[^/]+(\/group-sheet)?$/,
	/^\/(sources|repositories)\/[^/]+$/,
	/^\/branches\/[^/]+\/research$/,
	/^\/evidence\/[^/]+\/[^/]+$/,
	/^\/(import|export|relationship|account|about|settings)$/
];
const CHART_PATHS = /^\/(pedigree|descendancy)\/|^\/tree(\/|$)/;
// Detail pages whose h1 sits inside a card (the record card, the evidence
// form, the group sheet's report card): the open part of #1114.
const RECORD_PATHS = [
	/^\/persons\/(?!add$|quick$)[^/]+$/,
	/^\/families\/(?!add$)[^/]+(\/group-sheet)?$/,
	/^\/(sources|repositories)\/[^/]+$/,
	/^\/evidence\/[^/]+\/[^/]+$/
];

function isRecord(route: string): boolean {
	const path = route.split('?')[0];
	return RECORD_PATHS.some((p) => p.test(path));
}

function widthOf(route: string): Width {
	const path = route.split('?')[0];
	if (CHART_PATHS.test(path)) return 'chart';
	return DETAIL_PATHS.some((p) => p.test(path)) ? 'detail' : 'list';
}

// Each route is visited once to measure and once more from another page.
const PER_ROUTE_MS = 10_000;

interface Heading {
	route: string;
	width: Width;
	left: number;
	/** Where the heading block starts: the breadcrumb trail, else the h1. */
	start: number;
	font: string;
	/** The back links on the page, as their text. */
	backs: string[];
	title: string;
	/** Each breadcrumb trail on the page, as its levels. */
	trails: { href: string | null; label: string; current: string | null }[][];
}

async function measure(page: Page, route: string): Promise<Heading> {
	await page.goto(route);
	await page.waitForLoadState('networkidle');
	const h1 = page.locator('main h1');
	await expect(h1, `${route}: one h1`).toHaveCount(1);
	const m = await h1.evaluate((el) => {
		const style = getComputedStyle(el);
		const trail = document.querySelector('main nav[aria-label="Breadcrumb"]');
		const left = Math.round(el.getBoundingClientRect().left);
		return {
			left,
			start: trail ? Math.round(trail.getBoundingClientRect().left) : left,
			title: (el.textContent ?? '').trim(),
			trails: [...document.querySelectorAll('main nav[aria-label="Breadcrumb"]')].map((nav) =>
				[...nav.querySelectorAll('li :is(a, span)')].map((level) => ({
					href: level.getAttribute('href'),
					label: (level.textContent ?? '').trim(),
					current: level.getAttribute('aria-current')
				}))
			),
			font: `${style.fontSize}/${style.fontWeight}`,
			backs: [...document.querySelectorAll('main [data-history-back]')].map((a) => (a.textContent ?? '').trim())
		};
	});
	return { route, width: widthOf(route), ...m };
}

/** Follows an in-app link to `route` from the current page, as a client-side navigation. */
async function followLink(page: Page, route: string) {
	await page.locator('main h1').waitFor();
	await page.evaluate((href) => {
		const link = document.createElement('a');
		link.href = href;
		document.querySelector('main')!.append(link);
		link.click();
	}, route);
}

/** The values seen, each with the routes that had it - one entry when they all agree. */
function grouped(headings: Heading[], key: (h: Heading) => string | number) {
	const groups: Record<string, string[]> = {};
	for (const h of headings) (groups[String(key(h))] ??= []).push(h.route);
	return groups;
}

test.describe('at 1280px', () => {
	test.use({ viewport: { width: 1280, height: 900 } });

	test('headings line up, match in style, and breadcrumbs name and back links return to their page', async ({
		page
	}) => {
		const seed = readSeed();
		const routes = [
			...STATIC_ROUTES,
			...DETAIL_ROUTES.map((build) => build(seed)),
			...EXTRA_ROUTES.map((build) => build(seed))
		];
		test.setTimeout(routes.length * PER_ROUTE_MS);

		const headings: Heading[] = [];
		for (const route of routes) headings.push(await measure(page, route));

		const listX = grouped(
			headings.filter((h) => h.width === 'list'),
			(h) => h.left
		);
		expect(Object.keys(listX), `list pages' h1 left x: ${JSON.stringify(listX)}`).toHaveLength(1);
		const detail = headings.filter((h) => h.width === 'detail');
		const detailX = grouped(
			detail.filter((h) => !isRecord(h.route)),
			(h) => h.left
		);
		expect(
			Object.keys(detailX),
			`detail pages' h1 left x: ${JSON.stringify(detailX)}`
		).toHaveLength(1);
		const x = Number(Object.keys(detailX)[0]);
		const records = detail.filter((h) => isRecord(h.route));
		expect(records.length, 'record pages measured').toBeGreaterThan(0);
		for (const { route, start, left } of records) {
			expect(start, `${route}: heading block left x`).toBe(x);
			expect(left, `${route}: h1 inside the record card`).toBeGreaterThan(x);
		}
		const fonts = grouped(headings, (h) => h.font);
		expect(Object.keys(fonts), `h1 font size/weight: ${JSON.stringify(fonts)}`).toHaveLength(1);

		const crumbs = new Map<string, string>();
		for (const { route, title, trails } of headings) {
			expect(trails, `${route}: breadcrumb trails`).toHaveLength(route === '/' ? 0 : 1);
			for (const trail of trails) {
				expect(trail.at(-1), `${route}: last crumb`).toEqual({ href: null, label: title, current: 'page' });
				expect(trail.filter((c) => c.current), `${route}: current crumbs`).toHaveLength(1);
				const labels = trail.map((c) => c.label);
				expect(labels, `${route}: a level repeats the name of another`).toEqual([...new Set(labels)]);
				for (const { href, label } of trail) if (href) crumbs.set(`${href} ${label}`, href);
			}
		}
		expect(crumbs.size, 'crumbs that link').toBeGreaterThan(0);
		for (const [key, href] of crumbs) {
			const label = key.slice(href.length + 1);
			await page.goto(href);
			await page.waitForLoadState('networkidle');
			await expect(page.locator('main h1'), `breadcrumb "${label}" to ${href}`).toHaveText(label);
		}

		// Opened directly, no page has a back link. Followed from another page,
		// every page below the main nav has one, and it leads to that page's full URL.
		for (const { route, backs } of headings) expect(backs, `${route}: opened directly`).toEqual([]);
		const origin = '/persons?sort=birth_date';
		for (const { route, title } of headings) {
			if (isNavDestination(route)) continue;
			await page.goto(origin);
			await followLink(page, route);
			await expect(page.locator('main h1'), route).toHaveText(title);
			const back = page.locator('main [data-history-back]');
			await expect(back, `${route}: back link`).toHaveText('← Back');
			await expect(back, `${route}: back link`).toHaveAttribute('href', origin);
		}
	});
});
