import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import * as apiModule from '#lib/api/client.js';
import ExportEstimate from './ExportEstimate.svelte';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getExportEstimate: vi.fn()
		}
	};
});

const base: apiModule.ExportEstimate = {
	person_count: 3,
	family_count: 1,
	source_count: 0,
	citation_count: 0,
	event_count: 0,
	note_count: 0,
	total_records: 4,
	estimated_bytes: 2048,
	is_large_export: false
};

describe('ExportEstimate', () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it('says nothing about historical events when the tree has none', async () => {
		vi.mocked(apiModule.api.getExportEstimate).mockResolvedValue(base);

		render(ExportEstimate);

		await screen.findByText('4 total records');
		expect(screen.queryByRole('note', { name: 'Not included in GEDCOM' })).toBeNull();
	});

	it('says the historical events a tree has are not included in GEDCOM', async () => {
		vi.mocked(apiModule.api.getExportEstimate).mockResolvedValue({
			...base,
			historicalEventsNotExported: { userEntered: 2, hiddenBundled: 1 }
		});

		render(ExportEstimate);

		const notice = await screen.findByRole('note', { name: 'Not included in GEDCOM' });
		expect(notice.textContent).toContain('Historical events are not included in GEDCOM');
		expect(notice.textContent).toContain('2 historical events you entered');
		expect(notice.textContent).toContain('1 hidden mark on a built-in event');
		expect(notice.textContent).toMatch(/backup or the JSON Complete Tree export keeps them/);
	});

	it('lists only the kinds of historical events the tree has', async () => {
		vi.mocked(apiModule.api.getExportEstimate).mockResolvedValue({
			...base,
			historicalEventsNotExported: { userEntered: 1, hiddenBundled: 0 }
		});

		render(ExportEstimate);

		const notice = await screen.findByRole('note', { name: 'Not included in GEDCOM' });
		expect(notice.textContent).toContain('1 historical event you entered');
		expect(notice.textContent).not.toContain('hidden');
	});

	it('reports settling only once the estimate has loaded', async () => {
		let resolve: (e: apiModule.ExportEstimate) => void = () => {};
		vi.mocked(apiModule.api.getExportEstimate).mockReturnValue(new Promise((r) => (resolve = r)));
		const onEstimateSettled = vi.fn();

		render(ExportEstimate, { onEstimateSettled });
		await Promise.resolve();
		expect(onEstimateSettled).not.toHaveBeenCalled();

		resolve(base);
		await screen.findByText('4 total records');
		expect(onEstimateSettled).toHaveBeenCalledTimes(1);
	});

	it('settles and says the check failed when the estimate cannot load', async () => {
		vi.mocked(apiModule.api.getExportEstimate).mockRejectedValue(new Error('boom'));
		const onEstimateSettled = vi.fn();

		render(ExportEstimate, { onEstimateSettled });

		await screen.findByText('Unable to estimate the export size or check what GEDCOM leaves out.');
		expect(onEstimateSettled).toHaveBeenCalledTimes(1);
	});

	it('lets export go after a while when the estimate never settles', async () => {
		vi.useFakeTimers();
		try {
			vi.mocked(apiModule.api.getExportEstimate).mockReturnValue(new Promise(() => {}));
			const onEstimateSettled = vi.fn();

			render(ExportEstimate, { onEstimateSettled });
			await vi.advanceTimersByTimeAsync(9_000);
			expect(onEstimateSettled).not.toHaveBeenCalled();

			await vi.advanceTimersByTimeAsync(1_000);
			expect(onEstimateSettled).toHaveBeenCalledTimes(1);
			expect(screen.getByText(/You can export without waiting/)).toBeTruthy();
		} finally {
			vi.useRealTimers();
		}
	});
});
