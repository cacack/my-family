import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import * as apiModule from '#lib/api/client.js';
import ExportButton from './ExportButton.svelte';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { getExportEstimate: vi.fn(), exportGedcom: vi.fn(), previewGedcomExport: vi.fn() } };
});

const estimate: apiModule.ExportEstimate = {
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

describe('ExportButton', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		URL.createObjectURL = vi.fn(() => 'blob:x');
		URL.revokeObjectURL = vi.fn();
	});

	it('waits for each estimate, including the one read after an export, before allowing export (#2105)', async () => {
		let settle: (e: apiModule.ExportEstimate) => void = () => {};
		vi.mocked(apiModule.api.getExportEstimate)
			.mockResolvedValueOnce(estimate)
			.mockReturnValueOnce(new Promise((r) => (settle = r)));
		vi.mocked(apiModule.api.exportGedcom).mockResolvedValue('0 HEAD\n0 TRLR\n');
		render(ExportButton);
		const button = screen.getByRole('button', { name: /Export GEDCOM/ });
		expect((button as HTMLButtonElement).disabled).toBe(true);

		await screen.findByText('4 total records');
		await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));

		await fireEvent.click(button);
		await waitFor(() => expect(apiModule.api.getExportEstimate).toHaveBeenCalledTimes(2));
		const again = screen.getByRole('button', { name: /Export GEDCOM/ }) as HTMLButtonElement;
		expect(again.disabled).toBe(true);

		settle(estimate);
		await waitFor(() => expect(again.disabled).toBe(false));
	});
});
