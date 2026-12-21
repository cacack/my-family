import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import ImportPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			importGedcomStream: vi.fn(),
			getExportEstimate: vi.fn(),
			exportPersons: vi.fn()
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

describe('Import & Export page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		branchState.branch = null;
		vi.mocked(apiModule.api.getExportEstimate).mockResolvedValue({
			person_count: 0,
			family_count: 0,
			source_count: 0,
			citation_count: 0,
			event_count: 0,
			note_count: 0,
			total_records: 0,
			estimated_bytes: 0,
			is_large_export: false
		} as unknown as Awaited<ReturnType<typeof apiModule.api.getExportEstimate>>);
	});

	it('offers the GEDCOM upload on the mainline, with no branch notices', () => {
		const { container } = render(ImportPage);
		expect(screen.getByText('Browse Files')).toBeTruthy();
		expect(container.querySelector('input[type="file"]')).toBeTruthy();
		expect(screen.queryByText('Import is unavailable on a research branch')).toBeNull();
		expect(screen.queryByText(/Exports always cover the mainline/)).toBeNull();
	});

	it('offers an editor the exports but not the import (ADR-007)', () => {
		signInAs('editor');
		const { container } = render(ImportPage);
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.getByText('Importing GEDCOM needs the owner role')).toBeTruthy();
		expect(screen.getByRole('button', { name: /Export GEDCOM/ })).toBeTruthy();
	});

	it('offers a viewer neither import nor export, and asks nothing of the server', () => {
		signInAs('viewer');
		const { container } = render(ImportPage);
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.getByText('Exporting the tree needs the editor role or above')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /Export GEDCOM/ })).toBeNull();
		expect(apiModule.api.getExportEstimate).not.toHaveBeenCalled();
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
		expect(apiModule.api.importGedcomStream).not.toHaveBeenCalled();
	});

	it('labels exports as mainline on a research branch', () => {
		branchState.id = 'b-1';
		render(ImportPage);
		expect(screen.getByText(/Exports always cover the mainline/)).toBeTruthy();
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
		vi.mocked(apiModule.api.importGedcomStream).mockRejectedValue({
			message: 'failed to parse GEDCOM file: failed to parse GEDCOM: no valid GEDCOM lines could be parsed'
		});
		const { container } = render(ImportPage);
		await pick(container, 'tree.gedcom');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('"tree.gedcom" could not be read as a GEDCOM file');
		expect(alert.textContent).not.toContain('no valid GEDCOM lines');
	});

	it("shows the server's message naming the limit for an oversize file (#2116)", async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockRejectedValue({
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

	it('re-reads the export estimate after a successful import', async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockResolvedValue({
			success: true,
			persons_imported: 1,
			families_imported: 0,
			not_kept: []
		} as unknown as Awaited<ReturnType<typeof apiModule.api.importGedcomStream>>);
		const { container } = render(ImportPage);
		await waitFor(() => expect(apiModule.api.getExportEstimate).toHaveBeenCalledTimes(1));

		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		await waitFor(() => expect(apiModule.api.getExportEstimate).toHaveBeenCalledTimes(2));
	});

	it('shows the media count next to people and families (#1586)', async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockResolvedValue({
			success: true,
			persons_imported: 3,
			families_imported: 1,
			media_imported: 5,
			not_kept: []
		});
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const label = await screen.findByText('Media imported');
		expect(label.previousElementSibling?.textContent).toBe('5');
		expect(screen.getByText('People imported').previousElementSibling?.textContent).toBe('3');
		expect(screen.getByText('Families imported').previousElementSibling?.textContent).toBe('1');
	});

	it('shows what the import did not keep with its result (#1861)', async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockResolvedValue({
			success: true,
			persons_imported: 1,
			families_imported: 0,
			media_imported: 0,
			not_kept: [{ path: 'INDI.CHAN', count: 2 }]
		});
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		expect(await screen.findByRole('heading', { name: 'Not kept: 2 lines of the file' })).toBeTruthy();
		expect(screen.getByRole('cell', { name: 'INDI.CHAN' })).toBeTruthy();
	});

	it('does not say every line was kept when the import reported errors (#1944)', async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockResolvedValue({
			success: false,
			persons_imported: 1,
			families_imported: 0,
			media_imported: 0,
			not_kept: [],
			errors: [{ message: 'Failed to import person @I2@ (Jane Doe): invalid date' }]
		} as unknown as Awaited<ReturnType<typeof apiModule.api.importGedcomStream>>);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const notice = await screen.findByTestId('import-not-kept');
		expect(notice.textContent).toContain('the import reported errors');
		expect(notice.textContent).not.toContain('Every line of the file was kept.');
	});

	it('does not say every line was kept when the count failed (#1944)', async () => {
		vi.mocked(apiModule.api.importGedcomStream).mockResolvedValue({
			success: true,
			persons_imported: 1,
			families_imported: 0,
			media_imported: 0,
			warnings: [{ message: 'The lines the import did not keep were not counted: boom' }]
		} as unknown as Awaited<ReturnType<typeof apiModule.api.importGedcomStream>>);
		const { container } = render(ImportPage);
		await pick(container, 'tree.ged');
		await fireEvent.click(screen.getByRole('button', { name: /Import File/ }));

		const notice = await screen.findByTestId('import-not-kept');
		expect(notice.textContent).toContain('were not counted for this file');
		expect(notice.textContent).not.toContain('Every line of the file was kept.');
	});

	it('sends CSV fields in the picker order, not the tick order (#1125)', async () => {
		vi.mocked(apiModule.api.exportPersons).mockResolvedValue('id,given_name,surname\n');
		URL.createObjectURL = vi.fn(() => 'blob:x');
		URL.revokeObjectURL = vi.fn();
		vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		render(ImportPage);

		await fireEvent.click(screen.getByRole('radio', { name: 'People' }));
		await fireEvent.click(screen.getByRole('radio', { name: 'CSV' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Select None' }));
		for (const name of ['Surname', 'ID', 'Given Name']) {
			await fireEvent.click(screen.getByRole('checkbox', { name }));
		}
		// Untick and retick a field in the middle.
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Given Name' }));
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Given Name' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Export People as CSV' }));

		await waitFor(() =>
			expect(apiModule.api.exportPersons).toHaveBeenCalledWith('csv', ['id', 'given_name', 'surname'])
		);
	});
});
