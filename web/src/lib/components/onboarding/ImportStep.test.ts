import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import ImportStep from './ImportStep.svelte';
import * as apiModule from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			startGedcomImport: vi.fn(),
			getGedcomImport: vi.fn(),
			getLatestGedcomImport: vi.fn()
		}
	};
});

const { branchState, returnToMainline } = vi.hoisted(() => ({
	branchState: { id: null as string | null, branch: null as { name: string } | null },
	returnToMainline: vi.fn()
}));

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({
	activeBranch: branchState,
	returnToMainline
}));

function gedFile(): File {
	return new File(['0 HEAD\n0 TRLR\n'], 'tree.ged', { type: 'text/plain' });
}

const STARTED = '2026-12-21T10:00:00Z';

function completed(): apiModule.GedcomImport {
	return {
		id: 'imp-1',
		state: 'completed',
		filename: 'tree.ged',
		started_at: STARTED,
		finished_at: STARTED,
		result: { success: true, persons_imported: 2, families_imported: 1, media_imported: 4 }
	};
}

const running: apiModule.GedcomImport = {
	id: 'imp-1',
	state: 'running',
	filename: 'tree.ged',
	started_at: STARTED,
	progress: {
		phase: 'storing',
		done: 1,
		total: 3,
		percent: 25,
		failures: 0,
		steps: [
			{ name: 'reading', state: 'done', done: 14, total: 14 },
			{ name: 'persons', state: 'running', done: 1, total: 2 },
			{ name: 'families', state: 'pending', done: 0, total: 1 }
		]
	}
};

describe('Onboarding ImportStep', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		branchState.branch = null;
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(completed());
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('shows the progress of a running import, as the import page does, until it ends (#2123)', async () => {
		vi.useFakeTimers();
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(running);
		vi.mocked(apiModule.api.getGedcomImport).mockResolvedValue(completed());
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));
		await vi.advanceTimersByTimeAsync(0);

		expect(screen.getByText('Importing "tree.ged"')).toBeTruthy();
		expect(screen.getByRole('progressbar', { name: 'Import progress' }).getAttribute('aria-valuenow')).toBe('25');
		expect(screen.getByRole('list', { name: 'Import steps' }).textContent).toContain('1 of 2');
		expect(document.activeElement?.textContent).toBe('Importing "tree.ged"');

		await vi.advanceTimersByTimeAsync(1000);
		expect(apiModule.api.getGedcomImport).toHaveBeenCalledWith('imp-1');
		expect(screen.getByText('Import Successful!')).toBeTruthy();
		expect(document.activeElement?.textContent).toBe('Import Successful!');
	});

	it('says why an import failed', async () => {
		vi.useFakeTimers();
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(running);
		vi.mocked(apiModule.api.getGedcomImport).mockResolvedValue({
			...running,
			state: 'failed',
			progress: undefined,
			error: { code: 'import_incomplete', message: 'stopped' }
		});
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));
		await vi.advanceTimersByTimeAsync(1000);

		expect(screen.getByRole('alert').textContent).toContain('was interrupted');
		// The running view that had focus is gone: the step's heading takes it.
		expect(document.activeElement?.textContent).toBe('Import GEDCOM File');
	});

	async function startImport() {
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));
	}

	it('follows an import that started although its response was lost, not offering the file again (#2120)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({ status: 502, message: 'Bad Gateway' });
		vi.mocked(apiModule.api.getLatestGedcomImport)
			.mockResolvedValueOnce(null) // before the start
			.mockResolvedValue(completed());
		await startImport();

		await waitFor(() => expect(screen.getByText('Import Successful!')).toBeTruthy());
		expect(screen.queryByRole('button', { name: /Import File/ })).toBeNull();
		expect(apiModule.api.startGedcomImport).toHaveBeenCalledTimes(1);
	});

	it('does not take an earlier import of a file with the same name for the one whose response was lost', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({ status: 502, message: 'Bad Gateway' });
		// The latest import, before the start and after it, is an earlier tree.ged.
		vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue({
			...completed(),
			id: 'imp-0',
			started_at: new Date().toISOString()
		});
		await startImport();

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toBe('Bad Gateway');
		expect(screen.queryByText('Import Successful!')).toBeNull();
	});

	it('looks up the file it sent though the file was removed while it uploaded', async () => {
		let reject: (e: unknown) => void = () => {};
		vi.mocked(apiModule.api.startGedcomImport).mockReturnValue(
			new Promise((_, r) => {
				reject = r;
			})
		);
		vi.mocked(apiModule.api.getLatestGedcomImport)
			.mockResolvedValueOnce(null) // before the start
			.mockResolvedValue(completed());
		await startImport();
		await waitFor(() => expect(apiModule.api.startGedcomImport).toHaveBeenCalledTimes(1));
		await fireEvent.click(screen.getByRole('button', { name: 'Remove selected file' }));
		reject({ status: 502, message: 'Bad Gateway' });

		await waitFor(() => expect(screen.getByText('Import Successful!')).toBeTruthy());
	});

	it('does not offer the file as if refused when it cannot tell whether the import started (#2120)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({ message: 'Failed to fetch' });
		vi.mocked(apiModule.api.getLatestGedcomImport).mockRejectedValue({ message: 'Failed to fetch' });
		await startImport();

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('it is not known whether the import started');
	});

	it('shows the error of a lost response when the server started no import', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({ status: 503, message: 'Unavailable' });
		vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(null);
		await startImport();

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toBe('Unavailable');
	});

	it('stops following an import the server forgot and shows the latest it knows (#2120)', async () => {
		vi.useFakeTimers();
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(running);
		vi.mocked(apiModule.api.getGedcomImport).mockRejectedValue({ status: 404, message: 'not found' });
		vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(null);
		await startImport();
		await vi.advanceTimersByTimeAsync(1000);

		// Once before the start, once for the import it shows instead.
		expect(apiModule.api.getLatestGedcomImport).toHaveBeenCalledTimes(2);
		expect(screen.queryByTestId('import-running')).toBeNull();
		expect(screen.queryByText(/Could not reach the server/)).toBeNull();
		await vi.advanceTimersByTimeAsync(5000);
		expect(apiModule.api.getGedcomImport).toHaveBeenCalledTimes(1);
	});

	it('imports a selected file on the mainline', async () => {
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		expect(input).toBeTruthy();
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));
		await waitFor(() => expect(screen.getByText('Import Successful!')).toBeTruthy());
		expect(apiModule.api.startGedcomImport).toHaveBeenCalledTimes(1);
	});

	it('shows the media count next to people and families (#1586)', async () => {
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const label = await screen.findByText('Media imported');
		expect(label.previousElementSibling?.textContent).toBe('4');
		expect(screen.getByText('People imported').previousElementSibling?.textContent).toBe('2');
		expect(screen.getByText('Families imported').previousElementSibling?.textContent).toBe('1');
	});

	it("shows the server's message naming the limit for an oversize file (#2116)", async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({
			status: 413,
			code: 'file_too_large',
			message: 'File too large (max 50 MB)'
		});
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack: vi.fn() }
		});
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [gedFile()] } });
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toBe('File too large (max 50 MB)');
	});

	it('withdraws the upload on a research branch and offers the mainline (#825)', async () => {
		branchState.id = 'b-1';
		const onBack = vi.fn();
		const { container } = render(ImportStep, {
			props: { onComplete: vi.fn(), onBack }
		});

		expect(screen.getByText('Import is unavailable on a research branch')).toBeTruthy();
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.queryByRole('button', { name: /Import File/ })).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'Switch to mainline' }));
		expect(returnToMainline).toHaveBeenCalledTimes(1);
		expect(apiModule.api.startGedcomImport).not.toHaveBeenCalled();

		// The way back out of the step still works.
		await fireEvent.click(screen.getByText(/Back/));
		expect(onBack).toHaveBeenCalledTimes(1);
	});
});
