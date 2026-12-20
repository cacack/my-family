import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import * as apiModule from '#lib/api/client.js';
import ExportVersionSelect from './ExportVersionSelect.svelte';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			previewGedcomExport: vi.fn()
		}
	};
});

describe('ExportVersionSelect', () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it('previews the default (auto) version without a version and shows nothing when there is no loss', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockResolvedValue({
			sourceVersion: '5.5',
			targetVersion: '5.5',
			hasDataLoss: false,
			dataLoss: []
		});

		render(ExportVersionSelect, { props: { value: 'auto' } });

		await waitFor(() => {
			expect(apiModule.api.previewGedcomExport).toHaveBeenCalledWith(undefined, expect.any(AbortSignal));
			expect(screen.queryByText(/Checking for data loss/)).toBeNull();
		});
		expect(screen.queryByRole('alert')).toBeNull();
		expect(screen.queryByText(/Historical events are not included/)).toBeNull();
	});

	it('says the historical events a tree has are not included in GEDCOM', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockResolvedValue({
			sourceVersion: '5.5',
			targetVersion: '5.5',
			hasDataLoss: false,
			dataLoss: [],
			historicalEventsNotExported: { userEntered: 2, hiddenBundled: 1 }
		});

		render(ExportVersionSelect, { props: { value: 'auto' } });

		const notice = await screen.findByRole('note', { name: 'Not included in GEDCOM' });
		expect(notice.textContent).toContain('Historical events are not included in GEDCOM');
		expect(notice.textContent).toContain('2 historical events you entered');
		expect(notice.textContent).toContain('1 hidden mark on a built-in event');
		expect(notice.textContent).toMatch(/backup or the JSON Complete Tree export keeps them/);
	});

	it('lists only the kinds of historical events the tree has', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockResolvedValue({
			sourceVersion: '5.5',
			targetVersion: '5.5',
			hasDataLoss: false,
			dataLoss: [],
			historicalEventsNotExported: { userEntered: 1, hiddenBundled: 0 }
		});

		render(ExportVersionSelect, { props: { value: 'auto' } });

		const notice = await screen.findByRole('note', { name: 'Not included in GEDCOM' });
		expect(notice.textContent).toContain('1 historical event you entered');
		expect(notice.textContent).not.toContain('hidden');
	});

	it('fetches a preview and renders a data-loss warning for a downgrade version', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockResolvedValue({
			sourceVersion: '7.0',
			targetVersion: '5.5.1',
			hasDataLoss: true,
			dataLoss: [
				{ feature: 'EXID tags', reason: 'Tag not supported in GEDCOM 5.5.1', affectedRecords: ['@I1@'] }
			]
		});

		render(ExportVersionSelect, { props: { value: '5.5.1' } });

		await waitFor(() => {
			expect(apiModule.api.previewGedcomExport).toHaveBeenCalledWith('5.5.1', expect.any(AbortSignal));
			expect(screen.getByText('EXID tags')).toBeDefined();
			expect(screen.getByText(/Tag not supported in GEDCOM 5\.5\.1/)).toBeDefined();
		});
	});

	it('shows no warning when the target version loses no data', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockResolvedValue({
			sourceVersion: '7.0',
			targetVersion: '7.0',
			hasDataLoss: false,
			dataLoss: []
		});

		render(ExportVersionSelect, { props: { value: '7.0' } });

		await waitFor(() => {
			expect(apiModule.api.previewGedcomExport).toHaveBeenCalledWith('7.0', expect.any(AbortSignal));
		});
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('surfaces an error (with context) when the preview request fails', async () => {
		vi.mocked(apiModule.api.previewGedcomExport).mockRejectedValue(new Error('Network error'));

		render(ExportVersionSelect, { props: { value: '5.5' } });

		await waitFor(() => {
			expect(screen.getByText('Could not check for data loss: Network error')).toBeDefined();
		});
	});

	it('ignores a superseded (aborted) preview response so it cannot overwrite a newer selection', async () => {
		const deferred = () => {
			let resolve!: (v: apiModule.ExportPreview) => void;
			const promise = new Promise<apiModule.ExportPreview>((r) => (resolve = r));
			return { promise, resolve };
		};
		const first = deferred();
		const second = deferred();
		vi.mocked(apiModule.api.previewGedcomExport)
			.mockReturnValueOnce(first.promise)
			.mockReturnValueOnce(second.promise);

		const { rerender } = render(ExportVersionSelect, { props: { value: '5.5.1' } });
		await waitFor(() =>
			expect(apiModule.api.previewGedcomExport).toHaveBeenCalledWith('5.5.1', expect.any(AbortSignal))
		);

		// Switch selection before the first request resolves — first is aborted.
		await rerender({ value: '7.0' });
		await waitFor(() =>
			expect(apiModule.api.previewGedcomExport).toHaveBeenCalledWith('7.0', expect.any(AbortSignal))
		);

		// The stale 5.5.1 response arrives last, but must not render.
		first.resolve({
			sourceVersion: '7.0',
			targetVersion: '5.5.1',
			hasDataLoss: true,
			dataLoss: [{ feature: 'STALE-FEATURE', reason: 'stale' }]
		});
		second.resolve({ sourceVersion: '7.0', targetVersion: '7.0', hasDataLoss: false, dataLoss: [] });

		await tick();
		await Promise.resolve();
		expect(screen.queryByText('STALE-FEATURE')).toBeNull();
	});
});
