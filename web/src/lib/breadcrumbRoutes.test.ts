/**
 * Every page shows a breadcrumb trail (#2146), through the shared headers.
 *
 * A route's page must render `PageHeader`, `ActionBar` or `NoHomePerson` (which
 * is a `PageHeader`), since those show the trail; a hand-built `Breadcrumb` or
 * none at all fails. It also checks that a nav destination's crumb (`title`,
 * else its label) is the h1 its page gives `PageHeader`. The Playwright sweep
 * in e2e/page-conventions.spec.ts checks the trails as rendered.
 */
import { describe, expect, it } from 'vitest';
import { isGroup, mainNav } from './navigation';

const pages = import.meta.glob('/src/routes/**/+page.svelte', {
	query: '?raw',
	import: 'default',
	eager: true
}) as Record<string, string>;

// The home page has no trail; the link pages stand outside the app shell.
const WITHOUT_TRAIL = new Set(['/', '/join', '/reset-password']);

const routes = Object.entries(pages).map(
	([path, source]) =>
		[path.replace('/src/routes', '').replace(/\/\+page\.svelte$/, '') || '/', source] as const
);

describe('breadcrumb trail', () => {
	it('finds the routes', () => {
		expect(routes.length).toBeGreaterThan(40);
		for (const route of WITHOUT_TRAIL) expect(routes.map(([r]) => r)).toContain(route);
	});

	it.each(routes.filter(([route]) => !WITHOUT_TRAIL.has(route)))(
		'%s shows it through a shared header',
		(_, source) => {
			expect(source).toMatch(/<(PageHeader|ActionBar|NoHomePerson)\s/);
			expect(source).not.toMatch(/<Breadcrumb\b/);
		}
	);

	const links = mainNav.flatMap((e) => (isGroup(e) ? e.links : [e]));
	it.each(links.map((l) => [l.href, l.title ?? l.label]))("%s is titled '%s'", (href, title) => {
		const source = routes.find(([route]) => route === href)?.[1];
		expect(source).toMatch(new RegExp(`<(PageHeader|NoHomePerson)\\s+title="${title}"`));
	});
});
