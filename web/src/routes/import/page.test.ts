import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import ImportPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';
import type { GedcomImport, ImportResult } from '#lib/api/client.js';

const STARTED = '2026-12-21T10:00:00Z';
/** The date the page shows for a completed import's finished_at, in the local time zone. */
const FINISHED_DATE = new Date('2026-12-21T10:05:00Z').toLocaleDateString('en-US', {
	dateStyle: 'medium'
});

/** An import that completed with result. */
function completedImport(result: ImportResult): GedcomImport {
	return {
		id: 'imp-1',
		state: 'completed',
		filename: 'tree.ged',
		started_at: STARTED,
		finished_at: '2026-12-21T10:05:00Z',
		result
	};
}

/** An import of filename that failed with error. */
function failedImport(filename: string, error: { code: string; message: string }): GedcomImport {
	return { id: 'imp-1', state: 'failed', filename, started_at: STARTED, finished_at: STARTED, error };
}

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

// The real store exposes a read-only view, so the active branch is injected here.
const { branchState, returnToMainline } = vi.hoisted(() => ({
	branchState: { id: null as string | null, branch: null as { name: string } | null },
	returnToMainline: vi.fn()
}));

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({
	activeBranch: branchState,
	returnToMainline
}));

describe('Import page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(null);
		branchState.id = null;
		branchState.branch = null;
	});

	it('offers the GEDCOM upload on the mainline, with no branch notices', () => {
		const { container } = render(ImportPage);
		expect(screen.getByText('Browse Files')).toBeTruthy();
		expect(container.querySelector('input[type="file"]')).toBeTruthy();
		expect(screen.queryByText('Import is unavailable on a research branch')).toBeNull();
	});

	it('holds no export controls', () => {
		render(ImportPage);
		expect(screen.queryByRole('button', { name: /Export/ })).toBeNull();
		expect(screen.queryByRole('link', { name: 'Export' })).toBeNull();
	});

	it.each([
		['editor', '/export'],
		['viewer', undefined]
	] as const)('refuses %s the import, pointing to the export only a role that may use it (ADR-007)', (role, href) => {
		signInAs(role);
		const { container } = render(ImportPage);
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.getByText('Importing GEDCOM needs the owner role')).toBeTruthy();
		expect(screen.queryByRole('link', { name: 'Export' })?.getAttribute('href')).toBe(href);
		expect(apiModule.api.getLatestGedcomImport).not.toHaveBeenCalled();
	});

	it('withdraws the GEDCOM upload on a research branch (#825)', () => {
		branchState.id = 'b-1';
		branchState.branch = { name: 'Smith hypothesis' };
		const { container } = render(ImportPage);

		expect(screen.getByText('Import is unavailable on a research branch')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Switch to mainline' })).toBeTruthy();
		// No way to pick or submit a file.
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.queryByText('Browse Files')).toBeNull();
		expect(screen.queryByRole('button', { name: /Import File/ })).toBeNull();
		expect(apiModule.api.startGedcomImport).not.toHaveBeenCalled();
	});

	function pick(container: HTMLElement, name: string) {
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		return fireEvent.change(input, { target: { files: [new File(['x'], name)] } });
	}

	it('refuses a file that is not GEDCOM', async () => {
		const { container } = render(ImportPage);
		await pick(container, 'photo.jpg');
		expect(screen.getByRole('alert').textContent).toContain('Please select a GEDCOM file');
		expect(screen.queryByRole('button', { name: /Import File/ })).toBeNull();
	});

	it('explains a parse failure instead of showing the parser error', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(
			failedImport('tree.gedcom', {
				code: 'bad_request',
				message: 'failed to parse GEDCOM file: failed to parse GEDCOM: no valid GEDCOM lines could be parsed'
			})
		);
		const { container } = render(ImportPage);
		await pick(container, 'tree.gedcom');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('"tree.gedcom" could not be read as a GEDCOM file');
		expect(alert.textContent).not.toContain('no valid GEDCOM lines');
	});

	it("shows the server's message naming the limit for an oversize file (#2116)", async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({
			status: 413,
			code: 'file_too_large',
			message: 'File too large (max 50 MB)'
		});
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const alert = await screen.findByRole('alert');
		expect(alert.textContent?.trim()).toBe('File too large (max 50 MB)');
	});

	it('follows an import whose start response was lost instead of offering it again', async () => {
		const runningImport: GedcomImport = {
			id: 'imp-1',
			state: 'running',
			filename: 'tree.ged',
			started_at: new Date().toISOString(),
			progress: {
				phase: 'storing',
				done: 1,
				total: 10,
				percent: 9,
				failures: 0,
				steps: [{ name: 'persons', state: 'running', done: 1, total: 10 }]
			}
		};
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue(new TypeError('Failed to fetch'));
		vi.mocked(apiModule.api.getLatestGedcomImport)
			.mockResolvedValueOnce(null) // the page opening
			.mockResolvedValueOnce(null) // before the start
			.mockResolvedValue(runningImport);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		expect(await screen.findByText('Importing "tree.ged"')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /Import File/ })).toBeNull();
	});

	it('does not offer the file again when it cannot tell whether the import started', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue(new TypeError('Failed to fetch'));
		vi.mocked(apiModule.api.getLatestGedcomImport)
			.mockResolvedValueOnce(null) // the page opening
			.mockRejectedValue(new TypeError('Failed to fetch'));
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('not known whether the import started');
	});

	it('shows the media count next to people and families (#1586)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(
			completedImport({
				success: true,
				persons_imported: 3,
				families_imported: 1,
				media_imported: 5,
				not_kept: []
			} as unknown as ImportResult)
		);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const label = await screen.findByText('Media imported');
		expect(label.previousElementSibling?.textContent).toBe('5');
		expect(screen.getByText('People imported').previousElementSibling?.textContent).toBe('3');
		expect(screen.getByText('Families imported').previousElementSibling?.textContent).toBe('1');
	});

	it('shows what the import did not keep with its result (#1861)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(
			completedImport({
				success: true,
				persons_imported: 1,
				families_imported: 0,
				media_imported: 0,
				not_kept: [{ path: 'INDI.CHAN', count: 2 }]
			} as unknown as ImportResult)
		);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		expect(await screen.findByRole('heading', { name: 'Not kept: 2 lines of the file' })).toBeTruthy();
		expect(screen.getByRole('cell', { name: 'INDI.CHAN' })).toBeTruthy();
	});

	it('does not say every line was kept when the import reported errors (#1944)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(
			completedImport({
				success: false,
				persons_imported: 1,
				families_imported: 0,
				media_imported: 0,
				not_kept: [],
				errors: [{ message: 'Failed to import person @I2@ (Jane Doe): invalid date' }]
			} as unknown as ImportResult)
		);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const notice = await screen.findByTestId('import-not-kept');
		expect(notice.textContent).toContain('the import reported errors');
		expect(notice.textContent).not.toContain('Every line of the file was kept.');
	});

	it('does not say every line was kept when the count failed (#1944)', async () => {
		vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(
			completedImport({
				success: true,
				persons_imported: 1,
				families_imported: 0,
				media_imported: 0,
				warnings: [{ message: 'The lines the import did not keep were not counted: boom' }]
			} as unknown as ImportResult)
		);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const notice = await screen.findByTestId('import-not-kept');
		expect(notice.textContent).toContain('were not counted for this file');
		expect(notice.textContent).not.toContain('Every line of the file was kept.');
	});

	describe('an import that outlives the page (#2120)', () => {
		const runningImport: GedcomImport = {
			id: 'imp-1',
			state: 'running',
			filename: 'tree.ged',
			started_at: STARTED,
			progress: {
				phase: 'storing',
				done: 1500,
				total: 6000,
				percent: 24,
				failures: 0,
				steps: [
					{ name: 'reading', state: 'done', done: 900, total: 900 },
					{ name: 'persons', state: 'running', done: 1500, total: 6000 }
				]
			}
		};
		const done = completedImport({
			success: true,
			persons_imported: 3,
			families_imported: 1,
			media_imported: 0,
			not_kept: []
		});

		afterEach(() => {
			vi.useRealTimers();
		});

		it('shows a running import after a reload and follows it until it ends', async () => {
			vi.useFakeTimers();
			vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(runningImport);
			vi.mocked(apiModule.api.getGedcomImport).mockResolvedValue(done);
			render(ImportPage);
			await vi.advanceTimersByTimeAsync(0);

			expect(screen.getByText('Importing "tree.ged"')).toBeTruthy();
			expect(screen.getByRole('progressbar').getAttribute('aria-valuenow')).toBe('24');
			expect(screen.getByText('1,500 of 6,000')).toBeTruthy();
			expect(screen.getByText(/you can leave this page/)).toBeTruthy();

			await vi.advanceTimersByTimeAsync(1000);
			expect(apiModule.api.getGedcomImport).toHaveBeenCalledWith('imp-1');
			expect(screen.getByText('Import Successful!')).toBeTruthy();
			expect(screen.getByText('People imported').previousElementSibling?.textContent).toBe('3');
			expect(screen.queryByText('Importing "tree.ged"')).toBeNull();
		});

		it('sums up an import that finished while the page was closed, its result a click away', async () => {
			vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(done);
			render(ImportPage);

			const summary = await screen.findByTestId('last-import');
			expect(summary.textContent).toContain(
				`Last import: "tree.ged", finished ${FINISHED_DATE}`
			);
			expect(summary.textContent).toContain('3 people, 1 family and 0 media items imported');
			// A new import is still offered.
			expect(screen.getByText('Browse Files')).toBeTruthy();

			await fireEvent.click(screen.getByRole('button', { name: 'View result' }));
			await waitFor(() =>
				expect(document.activeElement?.textContent?.trim()).toBe('Import Successful!')
			);
			expect(screen.getByText(new RegExp(`"tree\\.ged", finished ${FINISHED_DATE}`))).toBeTruthy();

			await fireEvent.click(screen.getByRole('button', { name: 'Import Another' }));
			expect(screen.getByText('Browse Files')).toBeTruthy();
			expect(screen.queryByTestId('last-import')).toBeNull();
		});

		it('says an import the server stopped was interrupted, and what that left', async () => {
			vi.mocked(apiModule.api.getLatestGedcomImport).mockResolvedValue(
				failedImport('big.ged', {
					code: 'import_incomplete',
					message: 'The server stopped before this import finished.'
				})
			);
			render(ImportPage);

			const alert = await screen.findByRole('alert');
			expect(alert.textContent).toContain('The import of "big.ged" was interrupted');
			expect(alert.textContent).toContain('Nothing it stored was kept, so your tree is as it was before it');
			expect(screen.getByText('Browse Files')).toBeTruthy();
		});

		it('starts an import and follows it, even when a check fails', async () => {
			vi.useFakeTimers();
			vi.mocked(apiModule.api.startGedcomImport).mockResolvedValue(runningImport);
			vi.mocked(apiModule.api.getGedcomImport)
				.mockRejectedValueOnce({ message: 'Failed to fetch' })
				.mockResolvedValueOnce(done);
			const { container } = render(ImportPage);
			await vi.advanceTimersByTimeAsync(0);
			await pick(container, 'tree.ged');
			await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));
			await vi.advanceTimersByTimeAsync(0);
			// The pressed button is gone; the running import's heading has focus.
			expect(document.activeElement?.textContent).toBe('Importing "tree.ged"');

			await vi.advanceTimersByTimeAsync(1000);
			expect(screen.getByText(/Could not reach the server/)).toBeTruthy();
			expect(screen.getByText('Importing "tree.ged"')).toBeTruthy();

			await vi.advanceTimersByTimeAsync(1000);
			expect(screen.getByText('Import Successful!')).toBeTruthy();
			expect(document.activeElement?.textContent?.trim()).toBe('Import Successful!');
		});

		it('stops following an import the server no longer knows, showing the latest instead', async () => {
			vi.useFakeTimers();
			vi.mocked(apiModule.api.getLatestGedcomImport)
				.mockResolvedValueOnce(runningImport)
				.mockResolvedValueOnce(null);
			vi.mocked(apiModule.api.getGedcomImport).mockRejectedValue({
				status: 404,
				code: 'NOT_FOUND',
				message: 'Import not found'
			});
			render(ImportPage);
			await vi.advanceTimersByTimeAsync(0);
			expect(screen.getByText('Importing "tree.ged"')).toBeTruthy();

			await vi.advanceTimersByTimeAsync(1000);
			expect(screen.queryByText('Importing "tree.ged"')).toBeNull();
			expect(screen.getByText('Browse Files')).toBeTruthy();
			await vi.advanceTimersByTimeAsync(5000);
			expect(apiModule.api.getGedcomImport).toHaveBeenCalledTimes(1);
		});

		it("shows the server's refusal while another import runs", async () => {
			vi.mocked(apiModule.api.startGedcomImport).mockRejectedValue({
				status: 409,
				code: 'import_running',
				message:
					'An import of "first.ged" is already running. Wait for it to finish, then start this one again.'
			});
			const { container } = render(ImportPage);
			await pick(container, 'tree.ged');
			await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

			const alert = await screen.findByRole('alert');
			expect(alert.textContent).toContain('An import of "first.ged" is already running');
		});
	});
});
