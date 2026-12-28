/**
 * The main navigation, grouped by what the user is trying to do. The header
 * renders it as inline links and menus on wide screens and as one sectioned
 * menu on narrow ones, so both always offer the same destinations.
 */

import type { Role } from '#lib/stores/access.svelte.js';

/**
 * `match` lists the path prefixes that count as being in a link's section.
 * `minRole` hides the link, or a whole group, from a role below it (ADR-007).
 * `signedIn` hides a link from a visitor, whom the server refuses the change log (ADR-008 §4).
 * `title` is the page's h1 where it differs from the label; breadcrumbs show it.
 * `singlePage` marks a section whose every page is the destination itself, so
 * its breadcrumb has no level below the link.
 */
export type NavLink = {
	href: string;
	label: string;
	title?: string;
	match?: string[];
	minRole?: Role;
	signedIn?: boolean;
	singlePage?: boolean;
};
export type NavGroup = { label: string; links: NavLink[]; minRole?: Role };
export type NavEntry = NavLink | NavGroup;

export const mainNav: NavEntry[] = [
	// /tree opens the home person's tree, /tree/[id].
	{ href: '/tree', label: 'Family Tree', singlePage: true },
	{
		label: 'Browse',
		links: [
			// The other chart pages are reached from a person, so they belong to People.
			{ href: '/persons', label: 'People', match: ['/persons', '/pedigree', '/descendancy', '/ahnentafel'] },
			{ href: '/families', label: 'Families' },
			{ href: '/browse/surnames', label: 'By Surname', title: 'Browse by Surname' },
			{ href: '/browse/places', label: 'By Place', title: 'Browse by Place' },
			{ href: '/browse/cemeteries', label: 'By Cemetery', title: 'Browse by Cemetery' },
			// The unmapped places are reached from the map.
			{ href: '/map', label: 'Map', title: 'Family Map', match: ['/map', '/places/unmapped'] },
			{ href: '/relationship', label: 'Relationship', title: 'Relationship Calculator' },
			{ href: '/export', label: 'Export', minRole: 'editor' }
		]
	},
	{
		label: 'Research',
		links: [
			{ href: '/sources', label: 'Sources' },
			{ href: '/evidence', label: 'Evidence', title: 'Evidence Analysis' },
			{ href: '/repositories', label: 'Repositories' },
			{ href: '/browse/citation-templates', label: 'Citation Templates' },
			{ href: '/browse/brick-walls', label: 'Brick Walls' },
			{ href: '/historical-events', label: 'Historical Events' },
			{ href: '/places/join', label: 'Join Places', minRole: 'editor' },
			{ href: '/media/awaiting-file', label: 'Media Without Files' },
			{ href: '/quality', label: 'Quality' },
			{ href: '/analytics', label: 'Completeness' }
		]
	},
	// A branch's page is its comparison, part of the change log.
	{
		label: 'History',
		links: [
			{ href: '/history', label: 'Change History', signedIn: true },
			{ href: '/branches', label: 'Branches', title: 'Research Branches', signedIn: true },
			{ href: '/snapshots', label: 'Snapshots', title: 'Research Snapshots', signedIn: true }
		]
	},
	{
		label: 'Admin',
		minRole: 'owner',
		links: [
			{ href: '/settings', label: 'Settings', minRole: 'owner' },
			{ href: '/users', label: 'Users', minRole: 'owner' },
			{ href: '/import', label: 'Import', minRole: 'owner' }
		]
	}
];

/**
 * The navigation without the links and groups `can` refuses, or the links that
 * need a signed-in user when `visitor`, and without groups left empty.
 */
export function navFor(can: (role: Role) => boolean, visitor = false): NavEntry[] {
	return mainNav.flatMap((entry): NavEntry[] => {
		if (!isGroup(entry)) return isLinkAllowed(entry, can, visitor) ? [entry] : [];
		if (entry.minRole && !can(entry.minRole)) return [];
		const links = entry.links.filter((link) => isLinkAllowed(link, can, visitor));
		return links.length ? [{ ...entry, links }] : [];
	});
}

function isLinkAllowed(link: NavLink, can: (role: Role) => boolean, visitor: boolean): boolean {
	return (!link.minRole || can(link.minRole)) && !(visitor && link.signedIn);
}

export function isGroup(entry: NavEntry): entry is NavGroup {
	return 'links' in entry;
}

/** Matches whole path segments, so /persons/123 is under People but /personsx is not. */
export function isLinkActive(link: NavLink, pathname: string): boolean {
	return (link.match ?? [link.href]).some(
		(prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`)
	);
}

/** Whether the page at `pathname` is itself in the main navigation (or is home), rather than below it. */
export function isNavDestination(pathname: string): boolean {
	return (
		pathname === '/' ||
		mainNav.some((entry) => (isGroup(entry) ? entry.links : [entry]).some((link) => link.href === pathname))
	);
}

export function isEntryActive(entry: NavEntry, pathname: string): boolean {
	return isGroup(entry)
		? entry.links.some((link) => isLinkActive(link, pathname))
		: isLinkActive(entry, pathname);
}

/** One level of a breadcrumb trail; without `href` it is plain text. */
export type Crumb = { label: string; href?: string };

/**
 * The breadcrumb trail of the page at `pathname`, whose h1 is `title`: its nav
 * menu (plain text, since a menu is not a page), its nav destination, any
 * `parents` (records in between, such as a chart's person) and the page
 * itself. A page outside the nav, such as /search, is its own only level, and
 * the home page has no trail. A destination the user can't open is plain text.
 */
export function trailFor(
	pathname: string,
	title: string,
	{ parents = [], can, visitor }: { parents?: Crumb[]; can: (role: Role) => boolean; visitor: boolean }
): Crumb[] {
	if (pathname === '/') return [];
	const trail: Crumb[] = [];
	const entry = mainNav.find((e) => isEntryActive(e, pathname));
	if (entry) {
		if (isGroup(entry)) trail.push({ label: entry.label });
		const link = isGroup(entry) ? entry.links.find((l) => isLinkActive(l, pathname)) : entry;
		if (link && link.href !== pathname && !link.singlePage) {
			trail.push({
				label: link.title ?? link.label,
				href: isLinkAllowed(link, can, visitor) ? link.href : undefined
			});
		}
	}
	return [...trail, ...parents, { label: title }];
}
