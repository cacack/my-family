import { describe, it, expect } from 'vitest';
import { render, screen, within } from '@testing-library/svelte';
import ImportNotKept from './ImportNotKept.svelte';

describe('ImportNotKept', () => {
	it('says every line was kept when nothing is listed', () => {
		render(ImportNotKept, { props: { notKept: [] } });
		expect(screen.getByTestId('import-not-kept').textContent).toContain('Every line of the file was kept.');
		expect(screen.queryByRole('table')).toBeNull();
	});

	it('says the lines were not counted when the server did not count them', () => {
		render(ImportNotKept, { props: { notKept: undefined } });
		const text = screen.getByTestId('import-not-kept').textContent;
		expect(text).toContain('were not counted for this file');
		expect(text).not.toContain('Every line of the file was kept.');
		expect(screen.queryByRole('table')).toBeNull();
	});

	it('lists each tag path with its count and the total', () => {
		render(ImportNotKept, {
			props: {
				notKept: [
					{ path: 'INDI.CHAN', count: 1200 },
					{ path: 'INDI.SEX.SOUR.PAGE', count: 1 }
				]
			}
		});
		expect(screen.getByRole('heading', { name: 'Not kept: 1,201 lines of the file' })).toBeTruthy();
		const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1);
		const cells = rows.map((r) => within(r).getAllByRole('cell').map((c) => c.textContent?.trim()));
		expect(cells).toEqual([
			['INDI.CHAN', '1,200'],
			['INDI.SEX.SOUR.PAGE', '1']
		]);
	});

	it('says line, not lines, for one', () => {
		render(ImportNotKept, { props: { notKept: [{ path: 'SOUR._X', count: 1 }] } });
		expect(screen.getByRole('heading', { name: 'Not kept: 1 line of the file' })).toBeTruthy();
	});
});
