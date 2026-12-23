import { describe, it, expect } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/svelte';
import MainNav from './MainNav.svelte';
import { mainNav, isGroup } from '#lib/navigation.js';
import { signInAs } from '#lib/test/roles.js';

// jsdom applies no media queries, so both the wide row and the narrow menu
// trigger are in the DOM; queries scope to one or the other.
function wideRow(container: HTMLElement): HTMLElement {
	return container.querySelector('.nav-wide') as HTMLElement;
}

async function open(trigger: HTMLElement) {
	// bits-ui opens on pointerdown, not click.
	await fireEvent.pointerDown(trigger, { button: 0, pointerType: 'mouse' });
	return screen.findByRole('menu');
}

describe('MainNav', () => {
	it('shows the top-level links and group menus on one row', () => {
		const { container } = render(MainNav, { pathname: '/' });
		const row = within(wideRow(container));
		expect(row.getByRole('link', { name: 'Family Tree' }).getAttribute('href')).toBe('/tree');
		expect(row.queryByRole('link', { name: 'Import' })).toBeNull();
		for (const group of ['Browse', 'Research', 'History', 'Admin']) {
			expect(row.getByRole('button', { name: group })).toBeDefined();
		}
	});

	it('marks the current top-level link', () => {
		const { container } = render(MainNav, { pathname: '/tree/abc' });
		const tree = within(wideRow(container)).getByRole('link', { name: 'Family Tree' });
		expect(tree.getAttribute('aria-current')).toBe('page');
	});

	it('leads the Browse menu with People and Families', async () => {
		const { container } = render(MainNav, { pathname: '/families/abc/group-sheet' });
		const trigger = within(wideRow(container)).getByRole('button', { name: 'Browse' });
		expect(trigger.className).toContain('bg-[#eff6ff]');
		const menu = await open(trigger);
		const items = within(menu).getAllByRole('menuitem');
		expect(items.slice(0, 2).map((i) => i.textContent?.trim())).toEqual(['People', 'Families']);
		expect(within(menu).getByRole('menuitem', { name: 'Families' }).getAttribute('href')).toBe('/families');
		expect(within(menu).getByRole('menuitem', { name: 'Families' }).getAttribute('aria-current')).toBe('page');
		expect(within(menu).getByRole('menuitem', { name: 'People' }).getAttribute('href')).toBe('/persons');
		expect(within(menu).getByRole('menuitem', { name: 'People' }).getAttribute('aria-current')).toBeNull();
	});

	it('highlights a group when the page is nested under one of its links', () => {
		const { container } = render(MainNav, { pathname: '/evidence/conflicts/abc' });
		const row = within(wideRow(container));
		expect(row.getByRole('button', { name: 'Research' }).className).toContain('bg-[#eff6ff]');
		expect(row.getByRole('button', { name: 'Browse' }).className).not.toContain('bg-[#eff6ff]');
	});

	it('opens a group menu of links, marking the current one', async () => {
		const { container } = render(MainNav, { pathname: '/branches/abc' });
		const menu = await open(within(wideRow(container)).getByRole('button', { name: 'History' }));
		const items = within(menu).getAllByRole('menuitem');
		expect(items.map((i) => i.textContent?.trim())).toEqual(['Change History', 'Branches', 'Snapshots']);
		expect(within(menu).getByRole('menuitem', { name: 'Branches' }).getAttribute('href')).toBe('/branches');
		expect(within(menu).getByRole('menuitem', { name: 'Branches' }).getAttribute('aria-current')).toBe('page');
		expect(within(menu).getByRole('menuitem', { name: 'Snapshots' }).getAttribute('aria-current')).toBeNull();
	});

	it('offers every destination from the narrow-screen menu, grouped', async () => {
		render(MainNav, { pathname: '/sources/abc' });
		const menu = await open(screen.getByRole('button', { name: 'Menu, current section: Research' }));
		for (const heading of ['Browse', 'Research', 'History', 'Admin']) {
			expect(within(menu).getByRole('group', { name: heading })).toBeDefined();
		}
		const labels = within(menu).getAllByRole('menuitem').map((i) => i.textContent?.trim());
		const destinations = mainNav.flatMap((e) => (isGroup(e) ? e.links : [e])).map((l) => l.label);
		expect(labels).toEqual(destinations);
		expect(within(menu).getByRole('menuitem', { name: 'Sources' }).getAttribute('aria-current')).toBe('page');
	});

	it.each([
		['/tree/abc', 'Menu, current section: Family Tree'],
		['/persons/abc', 'Menu, current section: Browse'],
		['/pedigree/abc', 'Menu, current section: Browse'],
		['/', 'Menu']
	])('names the current section on the narrow-screen Menu button at %s', (pathname, name) => {
		render(MainNav, { pathname });
		expect(screen.getByRole('button', { name })).toBeDefined();
	});

	it.each([
		['viewer', false],
		['editor', true]
	] as const)('offers Export under Browse to those who may export: %s (ADR-007)', async (role, offered) => {
		signInAs(role);
		const { container } = render(MainNav, { pathname: '/' });
		const menu = await open(within(wideRow(container)).getByRole('button', { name: 'Browse' }));
		expect(within(menu).queryByRole('menuitem', { name: 'Export' }) !== null).toBe(offered);
	});

	// The setup file starts each test in open mode, where everyone is the owner.
	it.each(['open mode', 'accounts mode'])('offers an owner Settings, Users and Import under Admin in %s', async (mode) => {
		if (mode === 'accounts mode') signInAs('owner');
		const { container } = render(MainNav, { pathname: '/users/audit' });
		const menu = await open(within(wideRow(container)).getByRole('button', { name: 'Admin' }));
		const items = within(menu).getAllByRole('menuitem');
		expect(items.map((i) => i.getAttribute('href'))).toEqual(['/settings', '/users', '/import']);
		expect(within(menu).getByRole('menuitem', { name: 'Users' }).getAttribute('aria-current')).toBe('page');
	});

	it.each(['editor', 'viewer'] as const)('shows an %s no Admin menu', async (role) => {
		signInAs(role);
		const { container } = render(MainNav, { pathname: '/' });
		expect(within(wideRow(container)).queryByRole('button', { name: 'Admin' })).toBeNull();
		const menu = await open(screen.getByRole('button', { name: 'Menu' }));
		expect(within(menu).queryByRole('group', { name: 'Admin' })).toBeNull();
	});
});
