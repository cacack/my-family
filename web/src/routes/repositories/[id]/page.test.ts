import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import RepositoryPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getRepository: vi.fn(),
			updateRepository: vi.fn(),
			deleteRepository: vi.fn()
		}
	};
});

vi.mock('$app/state', () => ({
	get page() {
		return { params: { id: 'repo-1' }, url: new URL('http://localhost/repositories/repo-1') };
	}
}));

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

const { branchState } = vi.hoisted(() => ({
	branchState: { id: null as string | null }
}));

vi.mock('#lib/stores/activeBranch.svelte.js', () => ({
	activeBranch: branchState
}));

const SHARED = /Repositories are shared across all branches/;

describe('Repository detail page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		vi.mocked(apiModule.api.getRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'National Archives',
			version: 1
		} as apiModule.RepositoryDetail);
	});

	it('shows no shared-repository notice on the mainline', async () => {
		render(RepositoryPage);
		await waitFor(() => expect(screen.getByRole('heading', { name: 'National Archives' })).toBeTruthy());
		expect(screen.queryByText(SHARED)).toBeNull();
	});

	it('says repositories are shared across branches, in view and edit mode (#825)', async () => {
		branchState.id = 'b-1';
		render(RepositoryPage);
		await waitFor(() => expect(screen.getByRole('heading', { name: 'National Archives' })).toBeTruthy());
		expect(screen.getByText(SHARED)).toBeTruthy();

		await fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
		expect(screen.getByText(SHARED)).toBeTruthy();
	});

	it('sends cleared notes and address so the API clears them', async () => {
		vi.mocked(apiModule.api.getRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'National Archives',
			notes: 'Old notes',
			address: { city: 'Washington' },
			version: 1
		} as apiModule.RepositoryDetail);
		vi.mocked(apiModule.api.updateRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'National Archives',
			version: 2
		} as apiModule.Repository);
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));

		await fireEvent.input(screen.getByLabelText('City'), { target: { value: '' } });
		await fireEvent.input(screen.getByLabelText('Notes'), { target: { value: '' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));

		await waitFor(() => expect(apiModule.api.updateRepository).toHaveBeenCalled());
		const body = vi.mocked(apiModule.api.updateRepository).mock.calls[0][1];
		expect(body).toMatchObject({ notes: '', gedcom_xref: '', address: null });
	});

	it('shows and saves a three-line address, one line each (#1980)', async () => {
		const address = { line1: '1 Archive Road', line2: 'Floor 2', line3: 'Example City' };
		vi.mocked(apiModule.api.getRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'Example Archive',
			address,
			version: 1
		} as apiModule.RepositoryDetail);
		vi.mocked(apiModule.api.updateRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'Example Archive',
			address,
			version: 2
		} as apiModule.Repository);
		render(RepositoryPage);

		for (const [label, value] of [
			['Line 1', '1 Archive Road'],
			['Line 2', 'Floor 2'],
			['Line 3', 'Example City']
		]) {
			const term = await screen.findByText(label);
			expect(term.nextElementSibling?.textContent?.trim()).toBe(value);
		}

		await fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
		expect((screen.getByLabelText('Address Line 3') as HTMLInputElement).value).toBe('Example City');
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));

		await waitFor(() => expect(apiModule.api.updateRepository).toHaveBeenCalled());
		const body = vi.mocked(apiModule.api.updateRepository).mock.calls[0][1];
		expect(body).toMatchObject({ address });
	});

	it('shows every contact and keeps those the form has no input for (#2002)', async () => {
		const address = {
			phone: '555-0100',
			more_phones: ['555-0101'],
			email: 'desk@example.org',
			more_emails: ['maps@example.org'],
			fax: '555-0102',
			more_faxes: ['555-0103'],
			website: 'https://example.org',
			more_websites: ['https://catalog.example.org']
		};
		vi.mocked(apiModule.api.getRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'Example Archive',
			address,
			version: 1
		} as apiModule.RepositoryDetail);
		vi.mocked(apiModule.api.updateRepository).mockResolvedValue({} as apiModule.Repository);
		render(RepositoryPage);

		for (const [label, value] of [
			['Phone', '555-0100\n555-0101'],
			['Email', 'desk@example.org\nmaps@example.org'],
			['Fax', '555-0102\n555-0103'],
			['Website', 'https://example.org\nhttps://catalog.example.org']
		]) {
			const term = await screen.findByText(label);
			expect(term.nextElementSibling?.textContent?.trim()).toBe(value);
		}

		await fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
		await fireEvent.input(screen.getByLabelText(/Name/), { target: { value: 'Renamed Archive' } });
		await fireEvent.input(screen.getByLabelText('Phone'), { target: { value: '555-0199' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));

		await waitFor(() => expect(apiModule.api.updateRepository).toHaveBeenCalled());
		const body = vi.mocked(apiModule.api.updateRepository).mock.calls[0][1];
		expect(body.address).toEqual({ ...address, phone: '555-0199' });
	});
});

describe('Repository detail page: failed actions (#899)', () => {
	const api = apiModule.api;

	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
		vi.mocked(api.getRepository).mockResolvedValue({
			id: 'repo-1',
			name: 'National Archives',
			version: 1
		} as apiModule.RepositoryDetail);
	});

	it('shows a refused delete in the dialog, keeping the repository', async () => {
		vi.mocked(api.deleteRepository).mockRejectedValueOnce({ status: 500, message: 'Database unavailable' });
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		expect((await within(dialog).findByRole('alert')).textContent).toContain('Database unavailable');
		expect(goto).not.toHaveBeenCalled();
	});

	it('says why a stale delete was refused', async () => {
		vi.mocked(api.deleteRepository).mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' });
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		expect((await within(dialog).findByRole('alert')).textContent).toContain('modified by someone else');
	});

	it('shows a delete refused during an import with the server\'s message', async () => {
		vi.mocked(api.deleteRepository).mockRejectedValueOnce({
			status: 409,
			code: 'import_running',
			message: 'An import of "tree.ged" is storing its records'
		});
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		const alert = await within(dialog).findByRole('alert');
		expect(alert.textContent).toContain('is storing its records');
		expect(alert.textContent).not.toContain('modified by someone else');
	});

	it('deletes only once the dialog is confirmed, then says so on the repositories list', async () => {
		vi.mocked(api.deleteRepository).mockResolvedValue(undefined);
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));

		const dialog = await screen.findByRole('alertdialog');
		expect(dialog.textContent).toContain('Delete "National Archives"?');
		expect(api.deleteRepository).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		await waitFor(() =>
			expect(goto).toHaveBeenCalledWith('/repositories', { state: { notice: '"National Archives" was deleted.' } })
		);
	});

	it('announces a save in the live region', async () => {
		vi.mocked(api.updateRepository).mockResolvedValue({} as apiModule.Repository);
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		await waitFor(() => expect(screen.getByTestId('announcer').textContent).toContain('Repository saved'));
	});

	it('says a malformed id is not found, with no Retry (#1096)', async () => {
		vi.mocked(api.getRepository).mockRejectedValueOnce({
			status: 400,
			message: "Invalid format for parameter id: error unmarshaling 'xyz'"
		});
		render(RepositoryPage);

		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('This repository could not be found');
		expect(alert.textContent).not.toContain('unmarshaling');
		expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
	});
});

describe('Repository detail page: save conflict (#939)', () => {
	const api = apiModule.api;
	const stale = { status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' };
	const opened = {
		id: 'repo-1',
		name: 'National Archives',
		address: { city: 'Washington', phone: '555-0100' },
		version: 1
	} as apiModule.RepositoryDetail;

	beforeEach(() => {
		vi.clearAllMocks();
		branchState.id = null;
	});

	async function editCity(value: string) {
		render(RepositoryPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
		await fireEvent.input(screen.getByLabelText('City'), { target: { value } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
	}

	it('compares the edits with the latest version and keeps them in the form', async () => {
		vi.mocked(api.getRepository)
			.mockResolvedValueOnce(opened)
			.mockResolvedValue({ ...opened, address: { city: 'Baltimore', phone: '555-0100' }, version: 2 });
		vi.mocked(api.updateRepository).mockRejectedValueOnce(stale);
		await editCity('College Park');

		expect(await screen.findByRole('rowheader', { name: 'City' })).toBeTruthy();
		expect(screen.getByTestId('mine').textContent).toBe('College Park');
		expect(screen.getByTestId('latest').textContent).toBe('Baltimore');
		expect((screen.getByLabelText('City') as HTMLInputElement).value).toBe('College Park');
		expect(screen.queryByText(/reload and try again/i)).toBeNull();
	});

	it("keeps another writer's changes to the fields the user did not edit", async () => {
		vi.mocked(api.getRepository)
			.mockResolvedValueOnce(opened)
			.mockResolvedValue({
				...opened,
				address: { city: 'Washington', phone: '555-0199' },
				notes: 'Theirs',
				version: 2
			});
		vi.mocked(api.updateRepository).mockRejectedValueOnce(stale).mockResolvedValueOnce({} as apiModule.Repository);
		await editCity('College Park');

		expect(await screen.findByRole('rowheader', { name: 'City' })).toBeTruthy();
		expect(screen.queryByRole('rowheader', { name: 'Phone' })).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'Save my edits' }));

		await waitFor(() => expect(api.updateRepository).toHaveBeenCalledTimes(2));
		expect(vi.mocked(api.updateRepository).mock.calls[1][1]).toMatchObject({
			address: { city: 'College Park', phone: '555-0199' },
			notes: 'Theirs',
			version: 2
		});
	});

	it("keeps another writer's contacts the form has no input for (#2002)", async () => {
		vi.mocked(api.getRepository)
			.mockResolvedValueOnce(opened)
			.mockResolvedValue({
				...opened,
				address: { city: 'Baltimore', phone: '555-0100', more_phones: ['555-0101'] },
				version: 2
			});
		vi.mocked(api.updateRepository).mockRejectedValueOnce(stale).mockResolvedValueOnce({} as apiModule.Repository);
		await editCity('College Park');
		await fireEvent.click(await screen.findByRole('button', { name: 'Save my edits' }));

		await waitFor(() => expect(api.updateRepository).toHaveBeenCalledTimes(2));
		expect(vi.mocked(api.updateRepository).mock.calls[1][1].address).toEqual({
			city: 'College Park',
			phone: '555-0100',
			more_phones: ['555-0101']
		});
	});
});
