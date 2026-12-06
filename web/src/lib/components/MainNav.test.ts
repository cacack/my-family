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
		expect(row.getByRole('link', { name: 'Families' }).getAttribute('href')).toBe('/families');
		expect(row.getByRole('link', { name: 'Import' })).toBeDefined();
		for (const group of ['People', 'Browse', 'Research', 'History']) {
			expect(row.getByRole('button', { name: group })).toBeDefined();
		}
	});

	it('marks the current top-level link', () => {
		const { container } = render(MainNav, { pathname: '/families/abc/group-sheet' });
		const families = within(wideRow(container)).getByRole('link', { name: 'Families' });
		expect(families.getAttribute('aria-current')).toBe('page');
	});

	it('offers Family Tree and People in the People menu', async () => {
		const { container } = render(MainNav, { pathname: '/tree/abc' });
		const trigger = within(wideRow(container)).getByRole('button', { name: 'People' });
		expect(trigger.className).toContain('bg-[#eff6ff]');
		const menu = await open(trigger);
		const items = within(menu).getAllByRole('menuitem');
		expect(items.map((i) => i.textContent?.trim())).toEqual(['Family Tree', 'People']);
		expect(within(menu).getByRole('menuitem', { name: 'Family Tree' }).getAttribute('href')).toBe('/tree');
		expect(within(menu).getByRole('menuitem', { name: 'Family Tree' }).getAttribute('aria-current')).toBe('page');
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
		for (const heading of ['People', 'Browse', 'Research', 'History']) {
			expect(within(menu).getByRole('group', { name: heading })).toBeDefined();
		}
		const labels = within(menu).getAllByRole('menuitem').map((i) => i.textContent?.trim());
		const destinations = mainNav.flatMap((e) => (isGroup(e) ? e.links : [e])).map((l) => l.label);
		expect(labels).toEqual(destinations);
		expect(within(menu).getByRole('menuitem', { name: 'Sources' }).getAttribute('aria-current')).toBe('page');
	});

	it.each([
		['/tree/abc', 'Menu, current section: People'],
		['/persons/abc', 'Menu, current section: People'],
		['/pedigree/abc', 'Menu, current section: People'],
		['/', 'Menu']
	])('names the current section on the narrow-screen Menu button at %s', (pathname, name) => {
		render(MainNav, { pathname });
		expect(screen.getByRole('button', { name })).toBeDefined();
	});

	it('leaves Import out for a viewer, who can neither import nor export (ADR-007)', () => {
		signInAs('viewer');
		const { container } = render(MainNav, { pathname: '/' });
		const row = within(wideRow(container));
		expect(row.queryByRole('link', { name: 'Import' })).toBeNull();
		expect(row.getByRole('button', { name: 'People' })).toBeDefined();
	});
});
