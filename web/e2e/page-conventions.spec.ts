/**
 * Page conventions guard (#1114): the page container widths, the h1 style,
 * the breadcrumb trail and the back-link labels in docs/CONVENTIONS.md ("Page
 * container", "Page heading", "Breadcrumbs", "Back links") hold on every route.
 *
 * At 1280px every list page's h1 starts at one x, so moving between two of
 * them does not shift the heading, and every detail page's h1 starts at one x.
 * Known exception (#1114, open): a record page (person, family, source,
 * repository, evidence) and the family group sheet set their h1 inside a card, so the h1
 * sits the card's padding (and avatar or icon) further in. Those pages are listed in
 * RECORD_PATHS; only their heading block (the back link) is held to the
 * detail x, and their h1 must still sit right of it, inside the card.
 * Every h1 has one computed size and weight, and every back link reads its
 * destination's h1. Every page but the home page shows one breadcrumb trail
 * (#2146) that ends with the page's own h1, and each crumb that links reads its
 * destination's h1. Pages are classified by path below, so a page that picks
 * a third width fails here.
 */
import { expect, test, type Page } from '@playwright/test';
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

// Each route is visited once to measure and once more through its back link.
const PER_ROUTE_MS = 10_000;

interface Heading {
	route: string;
	width: Width;
	left: number;
	/** Where the heading block starts: the back link, else the h1. */
	start: number;
	font: string;
	back: { href: string; label: string } | null;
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
		const back = document.querySelector<HTMLAnchorElement>('main .back-link');
		const left = Math.round(el.getBoundingClientRect().left);
		return {
			left,
			start: back ? Math.round(back.getBoundingClientRect().left) : left,
			title: (el.textContent ?? '').trim(),
			trails: [...document.querySelectorAll('main nav[aria-label="Breadcrumb"]')].map((nav) =>
				[...nav.querySelectorAll('li :is(a, span)')].map((level) => ({
					href: level.getAttribute('href'),
					label: (level.textContent ?? '').trim(),
					current: level.getAttribute('aria-current')
				}))
			),
			font: `${style.fontSize}/${style.fontWeight}`,
			back: back
				? {
						href: back.getAttribute('href') ?? '',
						label: (back.textContent ?? '').replace(/^\s*←\s*/, '').trim()
					}
				: null
		};
	});
	return { route, width: widthOf(route), ...m };
}

/** The values seen, each with the routes that had it - one entry when they all agree. */
function grouped(headings: Heading[], key: (h: Heading) => string | number) {
	const groups: Record<string, string[]> = {};
	for (const h of headings) (groups[String(key(h))] ??= []).push(h.route);
	return groups;
}

test.describe('at 1280px', () => {
	test.use({ viewport: { width: 1280, height: 900 } });

	test('headings line up, match in style, and breadcrumbs and back links name their destination', async ({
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

		// A Back link to the user's origin is the one label that names no page.
		const named = headings.filter((h) => h.back && h.back.label !== 'Back');
		expect(named.length, 'pages with a named back link').toBeGreaterThan(0);
		for (const { route, back } of named) {
			await page.goto(back!.href);
			await page.waitForLoadState('networkidle');
			await expect(page.locator('main h1'), `${route}: back link "${back!.label}"`).toHaveText(
				back!.label
			);
		}
	});
});
