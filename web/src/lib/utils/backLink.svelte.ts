/**
 * Where the Back link goes: the in-app page the user came from (#1026, #2147).
 *
 * The root layout records every navigation in a trail of the pages that led
 * here, and `BackLink` links to the one before the current page. The trail
 * lives in memory, so a page opened directly or reloaded has no Back. It is
 * kept here rather than per page, so a header that mounts after its record has
 * loaded still knows the origin.
 */
import { afterNavigate, type AfterNavigate } from '$app/navigation';

/** The pages that led here, oldest first, ending with the current one. */
let trail: URL[] = $state.raw([]);

/** Pages where `[id]` only picks the chart's root, so another id is the same page. */
const CHART = /^\/(tree|pedigree|descendancy|ahnentafel)\/[^/]+$/;

/** Whether two URLs show one page: the same record in another tab, or a chart re-rooted. */
function isSamePage(a: Pick<URL, 'pathname'>, b: Pick<URL, 'pathname'>): boolean {
	if (a.pathname === b.pathname) return true;
	const chart = CHART.exec(a.pathname)?.[1];
	return chart !== undefined && chart === CHART.exec(b.pathname)?.[1];
}

/** Whether the user went back, through the Back link or the browser's button. */
function wentBack(navigation: AfterNavigate): boolean {
	if (navigation.type === 'popstate') return navigation.delta < 0;
	if (navigation.type !== 'link') return false;
	const { target } = navigation.event;
	return target instanceof Element && target.closest('a.back-link') !== null;
}

/** Adds a finished navigation to the trail. Exported for its tests; the app calls `trackOrigin`. */
export function recordNavigation(navigation: AfterNavigate): void {
	const to = navigation.to?.url;
	if (!to) return;
	// In SPA mode an `enter` navigation has a `from` with a null URL, so test the URL, not `from`.
	const from = navigation.from?.url;
	if (!from) {
		trail = [to];
		return;
	}
	const current = trail.at(-1);
	const before = current && isSamePage(current, from) ? trail.slice(0, -1) : [];
	if (isSamePage(from, to)) {
		trail = [...before, to];
		return;
	}
	// Going back returns to the page's own place in the trail. Otherwise two
	// pages would name each other as their origin, and Back would never get past them.
	if (wentBack(navigation)) {
		const place = before.findLastIndex((url) => url.pathname === to.pathname);
		if (place >= 0) {
			trail = [...before.slice(0, place), to];
			return;
		}
	}
	trail = [...before, from, to];
}

/** Keeps the trail up to date. The root layout calls it once, while it initializes. */
export function trackOrigin(): void {
	afterNavigate(recordNavigation);
}

/**
 * The full in-app URL the user reached the page at `url` from, or null when it
 * was opened directly. Null too while the trail still ends at the previous
 * page, as it does until the navigation to this one has finished.
 */
export function originOf(url: Pick<URL, 'pathname'>): string | null {
	const current = trail.at(-1);
	const origin = trail.at(-2);
	if (!current || !origin || !isSamePage(current, url)) return null;
	return `${origin.pathname}${origin.search}${origin.hash}`;
}
