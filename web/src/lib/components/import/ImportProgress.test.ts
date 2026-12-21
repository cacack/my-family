import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import ImportProgress from './ImportProgress.svelte';

describe('ImportProgress', () => {
	it('shows reading the file with percent and byte counts', () => {
		render(ImportProgress, {
			progress: { phase: 'reading', done: 512 * 1024, total: 1024 * 1024 }
		});

		const bar = screen.getByRole('progressbar');
		expect(bar.getAttribute('aria-valuenow')).toBe('50');
		expect(screen.getByText('Reading the file')).toBeTruthy();
		expect(screen.getByText('50%')).toBeTruthy();
		expect(screen.getByText(/512\.0 KB of 1\.0 MB read/)).toBeTruthy();
	});

	it('shows an indeterminate bar when the file size is unknown', () => {
		render(ImportProgress, { progress: { phase: 'reading', done: 512, total: -1 } });

		const bar = screen.getByRole('progressbar');
		expect(bar.getAttribute('aria-valuenow')).toBeNull();
		expect(bar.getAttribute('aria-label')).toBe('Reading the file');
		expect(screen.getByText(/512 B read/)).toBeTruthy();
	});

	it('counts the records stored (#2120)', () => {
		render(ImportProgress, { progress: { phase: 'storing', done: 1500, total: 6000 } });

		expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('25');
		expect(screen.getByText('Storing records')).toBeTruthy();
		expect(screen.getByText(/1,500 of 6,000 records stored/)).toBeTruthy();
	});

	it('shows checking what was kept without a count', () => {
		render(ImportProgress, { progress: { phase: 'checking', done: 0, total: -1 } });

		const bar = screen.getByRole('progressbar');
		expect(bar.getAttribute('aria-valuenow')).toBeNull();
		expect(bar.getAttribute('aria-label')).toBe('Checking what was kept');
		expect(screen.queryByText(/Progress:/)).toBeNull();
	});
});
