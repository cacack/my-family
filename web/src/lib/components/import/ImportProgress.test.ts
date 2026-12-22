import { describe, it, expect } from 'vitest';
import { render, screen, within } from '@testing-library/svelte';
import type { GedcomImportProgress } from '#lib/api/client.js';
import ImportProgress from './ImportProgress.svelte';

const reading: GedcomImportProgress = {
	phase: 'reading',
	done: 512 * 1024,
	total: 1024 * 1024,
	percent: 0,
	failures: 0,
	steps: [{ name: 'reading', state: 'running', done: 512 * 1024, total: 1024 * 1024 }]
};

const storing: GedcomImportProgress = {
	phase: 'storing',
	done: 7000,
	total: 10000,
	percent: 69,
	failures: 0,
	steps: [
		{ name: 'reading', state: 'done', done: 5_600_000, total: 5_600_000 },
		{ name: 'persons', state: 'done', done: 5642, total: 5642 },
		{ name: 'families', state: 'running', done: 1358, total: 2000 },
		{ name: 'events', state: 'pending', done: 0, total: 2358 },
		{ name: 'checking', state: 'pending', done: 0, total: -1 }
	]
};

const checking: GedcomImportProgress = {
	...storing,
	phase: 'checking',
	done: 0,
	total: -1,
	percent: undefined,
	steps: storing.steps.map((s) =>
		s.name === 'checking'
			? { ...s, state: 'running' }
			: { ...s, state: 'done', done: s.name === 'reading' ? s.done : s.total }
	)
};

describe('ImportProgress (#2123)', () => {
	it('shows the records stored as a labelled bar with a value', () => {
		render(ImportProgress, { progress: storing });

		const bar = screen.getByRole('progressbar', { name: 'Import progress' });
		expect(bar.getAttribute('aria-valuenow')).toBe('69');
		expect(bar.getAttribute('aria-valuetext')).toBe('69%, storing families');
		expect(screen.getByText('69%')).toBeTruthy();
	});

	it('lists the steps in order, the one running marked, each done one with its count', () => {
		render(ImportProgress, { progress: storing });

		const items = within(screen.getByRole('list', { name: 'Import steps' })).getAllByRole('listitem');
		expect(items.map((li) => li.querySelector('.step-label')?.textContent)).toEqual([
			'Reading the file',
			'People',
			'Families',
			'Events',
			'Checking what was kept'
		]);
		expect(items[1].textContent).toContain('5,642');
		expect(items[1].textContent).toContain('done');
		expect(items[2].getAttribute('aria-current')).toBe('step');
		expect(items[2].textContent).toContain('1,358 of 2,000');
		expect(items[3].textContent).toContain('to do');
	});

	it('announces the step under way politely, not the record count', () => {
		render(ImportProgress, { progress: storing });

		const status = screen.getByRole('status');
		expect(status.getAttribute('aria-live')).toBe('polite');
		expect(status.textContent?.trim()).toBe('Storing families');
	});

	it('shows reading the file with its bytes and 0%', () => {
		render(ImportProgress, { progress: reading });

		expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('0');
		expect(screen.getAllByText('Reading the file').length).toBeGreaterThan(0);
		expect(screen.getByText('512.0 KB of 1.0 MB')).toBeTruthy();
	});

	it('shows the check as indeterminate, without a value or a time', () => {
		render(ImportProgress, {
			progress: { ...checking, storing_seconds_remaining: undefined }
		});

		const bar = screen.getByRole('progressbar');
		expect(bar.getAttribute('aria-valuenow')).toBeNull();
		expect(bar.getAttribute('aria-valuetext')).toBe('Checking what was kept');
		expect(bar.classList.contains('indeterminate')).toBe(true);
		expect(screen.queryByText(/%$/)).toBeNull();
		expect(screen.queryByTestId('import-estimate')).toBeNull();
	});

	it('shows no time until the server gives an estimate', () => {
		render(ImportProgress, { progress: storing });

		expect(screen.queryByTestId('import-estimate')).toBeNull();
	});

	it.each([
		[45, 'Less than a minute left to store the records (estimate)'],
		[61, 'About 2 minutes left to store the records (estimate)'],
		[3600, 'About 1 hour left to store the records (estimate)'],
		[3900, 'About 1 hour 5 minutes left to store the records (estimate)']
	])('labels an estimate of %i seconds as one', (seconds, text) => {
		render(ImportProgress, { progress: { ...storing, storing_seconds_remaining: seconds } });

		expect(screen.getByTestId('import-estimate').textContent?.trim()).toBe(text);
	});

	it('logs the failures so far as a count with the latest message', () => {
		render(ImportProgress, {
			progress: { ...storing, failures: 3, last_failure: 'Failed to import family @F9@: boom' }
		});

		expect(screen.getByTestId('import-failures').textContent?.replace(/\s+/g, ' ').trim()).toBe(
			'3 errors so far. Latest: Failed to import family @F9@: boom'
		);
	});

	it('says the import is finishing once every step is done', () => {
		render(ImportProgress, {
			progress: { ...storing, percent: 99, steps: storing.steps.slice(0, 2) }
		});

		expect(screen.getByRole('status').textContent?.trim()).toBe('Finishing the import');
	});
});
