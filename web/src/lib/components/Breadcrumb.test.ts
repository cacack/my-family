import { describe, it, expect, beforeEach, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { tick } from 'svelte';
import { appNavigation, resetRouter } from '#lib/test/fakeRouter.svelte.js';
import { auth } from '#lib/stores/access.svelte.js';
import Breadcrumb from './Breadcrumb.svelte';

vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

const HIDDEN = 'hidden-level';
const nav = () => screen.getByRole('navigation', { name: 'Breadcrumb' });
const reveal = () => screen.queryByRole('button', { name: 'Show hidden levels' });
const level = (text: string) => within(nav()).getByText(text).closest('li')!;

describe('Breadcrumb', () => {
	beforeEach(() => resetRouter('/persons/p-1'));

	it('lists the levels in order, with the current page last and marked', () => {
		render(Breadcrumb, { props: { title: 'Victoria Hanover' } });

		const list = within(nav()).getByRole('list');
		expect(list.tagName).toBe('OL');
		// A menu is not a page, so only the destination is a link.
		expect(within(nav()).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
			['People', '/persons']
		]);
		expect(level('Browse').querySelector('a')).toBeNull();
		const current = nav().querySelectorAll('[aria-current]');
		expect(current).toHaveLength(1);
		expect(current[0].getAttribute('aria-current')).toBe('page');
		expect(current[0].textContent).toBe('Victoria Hanover');
		expect(list.lastElementChild?.contains(current[0])).toBe(true);
	});

	it('renders nothing on the home page', () => {
		resetRouter('/');
		render(Breadcrumb, { props: { title: 'My Family' } });
		expect(screen.queryByRole('navigation')).toBeNull();
	});

	it('shows a destination a visitor cannot open as text', () => {
		auth.phase = 'visitor';
		resetRouter('/snapshots/compare');
		render(Breadcrumb, { props: { title: 'Snapshot comparison' } });
		expect(level('Research Snapshots')).toBeDefined();
		expect(within(nav()).queryByRole('link')).toBeNull();
	});

	it('has no control to reveal levels when there are only two', () => {
		resetRouter('/persons');
		render(Breadcrumb, { props: { title: 'People' } });
		expect(reveal()).toBeNull();
		expect(nav().querySelector(`.${HIDDEN}`)).toBeNull();
	});

	it('reveals the middle levels and moves focus to the first', async () => {
		resetRouter('/pedigree/p-1');
		render(Breadcrumb, {
			props: { title: 'Pedigree Chart', parents: [{ href: '/persons/p-1', label: 'Victoria Hanover' }] }
		});
		const hidden = () => [...nav().querySelectorAll(`.${HIDDEN}`)].map((li) => li.textContent?.trim());
		expect(hidden()).toEqual(['People', 'Victoria Hanover']);

		await fireEvent.click(reveal()!);

		expect(hidden()).toEqual([]);
		expect(reveal()).toBeNull();
		expect(document.activeElement).toBe(within(nav()).getByRole('link', { name: 'People' }));
	});

	it('keeps focus in the trail when the first revealed level is plain text', async () => {
		auth.phase = 'visitor';
		resetRouter('/snapshots/compare');
		render(Breadcrumb, { props: { title: 'Snapshot comparison' } });
		await fireEvent.click(reveal()!);
		expect(document.activeElement).toBe(level('Research Snapshots'));
	});

	it('collapses again on another page', async () => {
		render(Breadcrumb, { props: { title: 'Victoria Hanover' } });
		await fireEvent.click(reveal()!);
		expect(reveal()).toBeNull();

		await appNavigation.goto('/persons/p-2');
		await tick();
		expect(reveal()).not.toBeNull();
	});
});
