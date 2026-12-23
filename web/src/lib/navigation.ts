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
 */
export type NavLink = { href: string; label: string; match?: string[]; minRole?: Role; signedIn?: boolean };
export type NavGroup = { label: string; links: NavLink[]; minRole?: Role };
export type NavEntry = NavLink | NavGroup;

export const mainNav: NavEntry[] = [
	{ href: '/tree', label: 'Family Tree' },
	{
		label: 'Browse',
		links: [
			// The other chart pages are reached from a person, so they belong to People.
			{ href: '/persons', label: 'People', match: ['/persons', '/pedigree', '/descendancy', '/ahnentafel'] },
			{ href: '/families', label: 'Families' },
			{ href: '/browse/surnames', label: 'By Surname' },
			{ href: '/browse/places', label: 'By Place' },
			{ href: '/browse/cemeteries', label: 'By Cemetery' },
			{ href: '/map', label: 'Map' },
			{ href: '/relationship', label: 'Relationship' }
		]
	},
	{
		label: 'Research',
		links: [
			{ href: '/sources', label: 'Sources' },
			{ href: '/evidence', label: 'Evidence' },
			{ href: '/repositories', label: 'Repositories' },
			{ href: '/browse/citation-templates', label: 'Citation Templates' },
			{ href: '/browse/brick-walls', label: 'Brick Walls' },
			{ href: '/historical-events', label: 'Historical Events' },
			{ href: '/places/join', label: 'Join Places', minRole: 'editor' },
			{ href: '/quality', label: 'Quality' },
			{ href: '/analytics', label: 'Completeness' }
		]
	},
	// A branch's page is its comparison, part of the change log.
	{
		label: 'History',
		links: [
			{ href: '/history', label: 'Change History', signedIn: true },
			{ href: '/branches', label: 'Branches', signedIn: true },
			{ href: '/snapshots', label: 'Snapshots', signedIn: true }
		]
	},
	{
		label: 'Admin',
		minRole: 'owner',
		links: [
			{ href: '/settings', label: 'Settings', minRole: 'owner' },
			{ href: '/users', label: 'Users', minRole: 'owner' }
		]
	},
	// The page also exports, which an editor may do; importing needs the owner.
	{ href: '/import', label: 'Import', minRole: 'editor' }
];

/**
 * The navigation without the links and groups `can` refuses, or the links that
 * need a signed-in user when `visitor`, and without groups left empty.
 */
export function navFor(can: (role: Role) => boolean, visitor = false): NavEntry[] {
	const permitted = (entry: NavEntry) => !entry.minRole || can(entry.minRole);
	const allowed = (link: NavLink) => permitted(link) && !(visitor && link.signedIn);
	return mainNav.flatMap((entry): NavEntry[] => {
		if (!isGroup(entry)) return allowed(entry) ? [entry] : [];
		if (!permitted(entry)) return [];
		const links = entry.links.filter(allowed);
		return links.length ? [{ ...entry, links }] : [];
	});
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

export function isEntryActive(entry: NavEntry, pathname: string): boolean {
	return isGroup(entry)
		? entry.links.some((link) => isLinkActive(link, pathname))
		: isLinkActive(entry, pathname);
}
