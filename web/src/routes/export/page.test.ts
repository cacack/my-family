import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import ExportPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getExportEstimate: vi.fn(),
			exportPersons: vi.fn()
		}
	};
});

// The real store exposes a read-only view, so the active branch is injected here.
const { branchState } = vi.hoisted(() => ({
	branchState: { id: null as string | null, branch: null as { name: string } | null }
}));

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: branchState }));

describe('Export page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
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

	it('offers an editor every export, with no branch notice on the mainline (ADR-007)', () => {
		signInAs('editor');
		render(ExportPage);
		expect(screen.getByRole('heading', { name: 'Export', level: 1 })).toBeTruthy();
		expect(screen.getByRole('button', { name: /Export GEDCOM/ })).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Export Tree as JSON' })).toBeTruthy();
		expect(screen.queryByTestId('role-notice')).toBeNull();
		expect(screen.queryByText(/Exports always cover the mainline/)).toBeNull();
	});

	it('refuses a viewer, and asks nothing of the server', () => {
		signInAs('viewer');
		render(ExportPage);
		expect(screen.getByText('Exporting the tree needs the editor role or above')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /Export/ })).toBeNull();
		expect(apiModule.api.getExportEstimate).not.toHaveBeenCalled();
	});

	it('labels exports as mainline on a research branch', () => {
		branchState.id = 'b-1';
		render(ExportPage);
		expect(screen.getByText(/Exports always cover the mainline/)).toBeTruthy();
	});

	it('sends CSV fields in the picker order, not the tick order (#1125)', async () => {
		vi.mocked(apiModule.api.exportPersons).mockResolvedValue('id,given_name,surname\n');
		URL.createObjectURL = vi.fn(() => 'blob:x');
		URL.revokeObjectURL = vi.fn();
		vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		render(ExportPage);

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
