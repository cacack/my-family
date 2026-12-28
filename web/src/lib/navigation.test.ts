import { describe, it, expect } from 'vitest';
import type { Role } from '#lib/stores/access.svelte.js';
import { mainNav, navFor, isGroup, isEntryActive, isLinkActive, trailFor, type Crumb, type NavEntry } from './navigation';

function entry(label: string): NavEntry {
	const found = mainNav.find((e) => e.label === label);
	if (!found) throw new Error(`no nav entry ${label}`);
	return found;
}

/** Every page in the app, mapped to the top-level entry it belongs to. */
const sections: [string, string][] = [
	['/persons', 'Browse'],
	['/persons/add', 'Browse'],
	['/persons/abc', 'Browse'],
	['/tree', 'Family Tree'],
	['/tree/abc', 'Family Tree'],
	['/pedigree/abc', 'Browse'],
	['/descendancy/abc', 'Browse'],
	['/ahnentafel/abc', 'Browse'],
	['/families', 'Browse'],
	['/families/abc', 'Browse'],
	['/families/abc/group-sheet', 'Browse'],
	['/browse/surnames/Smith', 'Browse'],
	['/browse/places/Ohio', 'Browse'],
	['/browse/cemeteries/Oak%20Hill', 'Browse'],
	['/map', 'Browse'],
	['/places/unmapped', 'Browse'],
	['/places/join', 'Research'],
	['/relationship', 'Browse'],
	['/export', 'Browse'],
	['/sources/abc', 'Research'],
	['/evidence/conflicts/abc', 'Research'],
	['/repositories/abc', 'Research'],
	['/browse/citation-templates', 'Research'],
	['/browse/brick-walls', 'Research'],
	['/media/awaiting-file', 'Research'],
	['/quality/merge/a/b', 'Research'],
	['/analytics', 'Research'],
	['/history', 'History'],
	['/branches/abc/research', 'History'],
	['/snapshots/compare', 'History'],
	['/settings', 'Admin'],
	['/users', 'Admin'],
	['/users/audit', 'Admin'],
	['/import', 'Admin']
];

describe('main navigation', () => {
	it('leads with the tree, then the decided groups and their links', () => {
		expect(mainNav.map((e) => (isGroup(e) ? [e.label, e.links.map((l) => l.label)] : [e.label, e.href]))).toEqual([
			['Family Tree', '/tree'],
			['Browse', ['People', 'Families', 'By Surname', 'By Place', 'By Cemetery', 'Map', 'Relationship', 'Export']],
			[
				'Research',
				[
					'Sources',
					'Evidence',
					'Repositories',
					'Citation Templates',
					'Brick Walls',
					'Historical Events',
					'Join Places',
					'Media Without Files',
					'Quality',
					'Completeness'
				]
			],
			['History', ['Change History', 'Branches', 'Snapshots']],
			['Admin', ['Settings', 'Users', 'Import']]
		]);
	});

	it('keeps Admin and each of its links to the owner', () => {
		const admin = entry('Admin');
		if (!isGroup(admin)) throw new Error('Admin is a group');
		expect([admin, ...admin.links].every((e) => e.minRole === 'owner')).toBe(true);
	});

	it.each(sections)('%s highlights exactly %s', (pathname, label) => {
		const active = mainNav.filter((e) => isEntryActive(e, pathname)).map((e) => e.label);
		expect(active).toEqual([label]);
	});

	it.each(['/', '/search', '/account', '/about'])('%s highlights nothing', (pathname) => {
		expect(mainNav.filter((e) => isEntryActive(e, pathname))).toEqual([]);
	});

	it('matches whole path segments only', () => {
		expect(isLinkActive({ href: '/map', label: 'Map' }, '/mapping')).toBe(false);
	});

	it('marks only the current link inside an active group', () => {
		const research = entry('Research');
		if (!isGroup(research)) throw new Error('Research is a group');
		const active = research.links.filter((l) => isLinkActive(l, '/sources/abc'));
		expect(active.map((l) => l.label)).toEqual(['Sources']);

		const browse = entry('Browse');
		if (!isGroup(browse)) throw new Error('Browse is a group');
		expect(
			browse.links.filter((l) => isLinkActive(l, '/pedigree/abc')).map((l) => l.label)
		).toEqual(['People']);
	});

	it('keeps the top level short enough to fit on one row', () => {
		expect(mainNav.length).toBeLessThanOrEqual(6);
	});

	it('offers each destination once', () => {
		const hrefs = mainNav.flatMap((e) => (isGroup(e) ? e.links : [e])).map((l) => l.href);
		expect(new Set(hrefs).size).toBe(hrefs.length);
	});
});

describe('navFor', () => {
	const hrefs = (entries: NavEntry[]) => entries.flatMap((e) => (isGroup(e) ? e.links : [e])).map((l) => l.href);

	it('offers an editor Export last in Browse, and a viewer neither it nor Import', () => {
		const browse = navFor((role) => role !== 'owner').find((e) => e.label === 'Browse');
		if (!browse || !isGroup(browse)) throw new Error('Browse is a group');
		expect(browse.links.at(-1)?.href).toBe('/export');

		const viewer = hrefs(navFor((role) => role === 'viewer'));
		for (const href of ['/export', '/import']) expect(viewer).not.toContain(href);
	});

	it.each([
		['an editor', (role: Role) => role !== 'owner', false],
		['a viewer', (role: Role) => role === 'viewer', false],
		['a visitor', (role: Role) => role === 'viewer', true]
	])('shows %s no Admin entry and no empty menu', (_, can, visitor) => {
		const entries = navFor(can, visitor);
		expect(entries.map((e) => e.label)).not.toContain('Admin');
		for (const href of ['/settings', '/users', '/import']) expect(hrefs(entries)).not.toContain(href);
		for (const e of entries) if (isGroup(e)) expect(e.links.length, e.label).toBeGreaterThan(0);
	});

	it('keeps every destination for the owner', () => {
		expect(navFor(() => true)).toEqual(mainNav);
	});

	it('hides the change log from a visitor, dropping the empty History group', () => {
		const visitor = navFor((role) => role === 'viewer', true);
		for (const href of ['/history', '/branches', '/snapshots']) expect(hrefs(visitor)).not.toContain(href);
		expect(visitor.map((e) => (isGroup(e) ? e.label : e.href))).not.toContain('History');
		expect(hrefs(visitor)).toContain('/persons');
		expect(hrefs(navFor((role) => role === 'viewer'))).toContain('/history');
	});
});

describe('trailFor', () => {
	const owner = { can: () => true, visitor: false };
	const text = (trail: Crumb[]) => trail.map((c) => (c.href ? `${c.label} (${c.href})` : c.label)).join(' > ');

	it.each([
		['/persons', 'People', 'Browse > People'],
		['/persons/p-1', 'Victoria Hanover', 'Browse > People (/persons) > Victoria Hanover'],
		['/persons/add', 'Add Person', 'Browse > People (/persons) > Add Person'],
		['/browse/surnames/Smith', 'People with surname "Smith"', 'Browse > Browse by Surname (/browse/surnames) > People with surname "Smith"'],
		['/pedigree', 'Pedigree Chart', 'Browse > People (/persons) > Pedigree Chart'],
		['/places/unmapped', 'Places Without Coordinates', 'Browse > Family Map (/map) > Places Without Coordinates'],
		['/users/audit', 'Audit Log', 'Admin > Users (/users) > Audit Log'],
		// The tree has no menu, and /tree leads to /tree/[id], so both are one level.
		['/tree', 'Family Tree', 'Family Tree'],
		['/tree/p-1', 'Family Tree', 'Family Tree'],
		// Pages outside the nav have nothing above them.
		['/search', 'Advanced Search', 'Advanced Search'],
		['/', 'My Family', '']
	])('%s: %s', (pathname, title, expected) => {
		expect(text(trailFor(pathname, title, owner))).toBe(expected);
	});

	it('puts the records in between after the destination', () => {
		const parents = [{ href: '/persons/p-1', label: 'Victoria Hanover' }];
		expect(text(trailFor('/pedigree/p-1', 'Pedigree Chart', { ...owner, parents }))).toBe(
			'Browse > People (/persons) > Victoria Hanover (/persons/p-1) > Pedigree Chart'
		);
	});

	it('does not link a destination the user cannot open', () => {
		const visitor = { can: (role: Role) => role === 'viewer', visitor: true };
		expect(text(trailFor('/snapshots/compare', 'Snapshot comparison', visitor))).toBe(
			'History > Research Snapshots > Snapshot comparison'
		);
		expect(text(trailFor('/users/audit', 'Audit Log', visitor))).toBe('Admin > Users > Audit Log');
	});
});
