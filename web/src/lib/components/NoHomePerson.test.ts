import { describe, it, expect, afterEach, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import NoHomePerson from './NoHomePerson.svelte';
import { auth } from '#lib/stores/access.svelte.js';

const { invalidateAll } = vi.hoisted(() => ({ invalidateAll: vi.fn() }));
vi.mock('$app/navigation', () => ({ invalidateAll }));

describe('NoHomePerson', () => {
	afterEach(() => {
		auth.phase = 'loading';
	});

	it('names the chart and says how to choose who you are', () => {
		auth.phase = 'open';
		render(NoHomePerson, { title: 'Pedigree Chart' });
		expect(screen.getByRole('heading', { name: 'Pedigree Chart' })).toBeTruthy();
		expect(screen.getByTestId('empty-state').textContent).toContain('This is me');
		expect(screen.getByRole('link', { name: 'Browse people' }).getAttribute('href')).toBe('/persons');
	});

	it('asks a visitor, who has no home person, to pick a person instead', () => {
		auth.phase = 'visitor';
		render(NoHomePerson, { title: 'Pedigree Chart' });
		const text = screen.getByTestId('empty-state').textContent;
		expect(text).not.toContain('This is me');
		expect(text).toContain("any person's page");
		expect(screen.getByRole('link', { name: 'Browse people' }).getAttribute('href')).toBe('/persons');
	});

	it('offers a retry, not a choice, when the home person could not be read', async () => {
		auth.phase = 'open';
		render(NoHomePerson, { title: 'Pedigree Chart', loadFailed: true });
		expect(screen.getByRole('heading', { name: 'Pedigree Chart' })).toBeTruthy();
		expect(screen.getByRole('alert').textContent).toContain('Failed to load the home person. Please try again.');
		expect(screen.queryByTestId('empty-state')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
		expect(invalidateAll).toHaveBeenCalledOnce();
	});
});
