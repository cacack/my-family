import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import Page from './+page.svelte';
import * as apiModule from '#lib/api/client.js';

// Mock the API module
vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getEvidenceConflict: vi.fn(),
			getEvidenceAnalysis: vi.fn(),
			resolveEvidenceConflict: vi.fn()
		}
	};
});

// Mock the page store
vi.mock('$app/state', () => ({
	get page() {
		return { params: { id: 'ec-1' }, url: new URL('http://localhost/evidence/conflicts/ec-1') };
	}
}));

// Mock navigation
vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

const mockOpenConflict: apiModule.EvidenceConflictResponse = {
	id: 'ec-1',
	fact_type: 'person_death',
	subject_id: 'p-1-abcd-efgh',
	analysis_ids: ['ea-1', 'ea-2'],
	description: 'Death date disputed between two sources',
	status: 'open',
	version: 1,
	created_at: '2024-03-15T10:00:00Z'
};

const mockResolvedConflict: apiModule.EvidenceConflictResponse = {
	...mockOpenConflict,
	status: 'resolved',
	resolution: 'The 1920 death certificate is the primary source.',
	version: 2
};

const mockLinkedAnalysis1: apiModule.EvidenceAnalysisResponse = {
	id: 'ea-1',
	fact_type: 'person_death',
	subject_id: 'p-1-abcd-efgh',
	conclusion: 'Died 1920 per death certificate',
	research_status: 'certain',
	citation_ids: ['c-1'],
	version: 1
};

const mockLinkedAnalysis2: apiModule.EvidenceAnalysisResponse = {
	id: 'ea-2',
	fact_type: 'person_death',
	subject_id: 'p-1-abcd-efgh',
	conclusion: 'Died 1918 per newspaper',
	research_status: 'possible',
	version: 1
};

describe('Conflict Detail Page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(apiModule.api.getEvidenceConflict).mockResolvedValue(mockOpenConflict);
		vi.mocked(apiModule.api.getEvidenceAnalysis).mockImplementation((id: string) => {
			if (id === 'ea-1') return Promise.resolve(mockLinkedAnalysis1);
			if (id === 'ea-2') return Promise.resolve(mockLinkedAnalysis2);
			return Promise.reject(new Error('Not found'));
		});
	});

	it('renders loading state initially', () => {
		vi.mocked(apiModule.api.getEvidenceConflict).mockReturnValue(new Promise(() => {}));
		render(Page);
		expect(screen.getByText('Loading...')).toBeDefined();
	});

	it('loads and displays conflict description', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Evidence Conflict' })).toBeDefined();
			expect(screen.getByText('Death date disputed between two sources')).toBeDefined();
		});
	});

	it('displays Open status badge for open conflicts', async () => {
		render(Page);
		await waitFor(() => {
			// "Open" appears in the header badge and in the details section
			expect(screen.getAllByText('Open').length).toBeGreaterThanOrEqual(1);
		});
	});

	it('shows resolution form for open conflicts', async () => {
		render(Page);
		await waitFor(() => {
			// "Resolve Conflict" appears as section heading and button text
			expect(screen.getAllByText('Resolve Conflict').length).toBeGreaterThanOrEqual(1);
			expect(screen.getByLabelText('Resolution text')).toBeDefined();
		});
	});

	it('displays linked analyses', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByText('Died 1920 per death certificate')).toBeDefined();
			expect(screen.getByText('Died 1918 per newspaper')).toBeDefined();
		});
	});

	it('renders a friendly error state with Retry on a load failure (#1096)', async () => {
		vi.mocked(apiModule.api.getEvidenceConflict).mockRejectedValue(new Error('Not found'));
		render(Page);
		await waitFor(() => {
			expect(screen.getByText('Failed to load the conflict. Please try again.')).toBeDefined();
			expect(screen.getByText('Retry')).toBeDefined();
		});
	});

	it('has back link to evidence page', async () => {
		const { container } = render(Page);
		await waitFor(() => {
			const backLink = container.querySelector('a[href="/evidence"]');
			expect(backLink).not.toBeNull();
		});
	});

	it('requests conflict using route param id', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Evidence Conflict' })).toBeDefined();
		});
		expect(apiModule.api.getEvidenceConflict).toHaveBeenCalledWith('ec-1');
	});

	it('fetches linked analyses using analysis_ids', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByText('Died 1920 per death certificate')).toBeDefined();
		});
		expect(apiModule.api.getEvidenceAnalysis).toHaveBeenCalledWith('ea-1');
		expect(apiModule.api.getEvidenceAnalysis).toHaveBeenCalledWith('ea-2');
	});
});

describe('Conflict Detail Page - Resolved', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(apiModule.api.getEvidenceConflict).mockResolvedValue(mockResolvedConflict);
		vi.mocked(apiModule.api.getEvidenceAnalysis).mockImplementation((id: string) => {
			if (id === 'ea-1') return Promise.resolve(mockLinkedAnalysis1);
			if (id === 'ea-2') return Promise.resolve(mockLinkedAnalysis2);
			return Promise.reject(new Error('Not found'));
		});
	});

	it('displays Resolved status badge', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getAllByText('Resolved').length).toBeGreaterThanOrEqual(1);
		});
	});

	it('shows resolution text', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByText('The 1920 death certificate is the primary source.')).toBeDefined();
		});
	});

	it('hides resolution form for resolved conflicts', async () => {
		render(Page);
		await waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Evidence Conflict' })).toBeDefined();
		});
		expect(screen.queryByText('Resolve Conflict')).toBeNull();
	});
});

describe('Conflict Detail Page - save conflict (#939)', () => {
	const stale = { status: 409, code: 'VERSION_CONFLICT', message: 'Conflict' };

	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(apiModule.api.getEvidenceAnalysis).mockRejectedValue(new Error('Not found'));
	});

	async function resolveWith(value: string) {
		render(Page);
		await fireEvent.input(await screen.findByLabelText('Resolution text'), { target: { value } });
		await fireEvent.click(screen.getByRole('button', { name: 'Resolve Conflict' }));
	}

	it('shows a resolution saved elsewhere instead of offering to overwrite it', async () => {
		vi.mocked(apiModule.api.getEvidenceConflict)
			.mockResolvedValueOnce(mockOpenConflict)
			.mockResolvedValue(mockResolvedConflict);
		vi.mocked(apiModule.api.resolveEvidenceConflict).mockRejectedValueOnce(stale);
		await resolveWith('The newspaper is wrong.');

		expect(await screen.findByText(/someone else resolved this conflict/i)).toBeTruthy();
		expect(screen.getByText(mockResolvedConflict.resolution!)).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Save my edits' })).toBeNull();
		expect(screen.queryByLabelText('Resolution text')).toBeNull();
		expect(apiModule.api.resolveEvidenceConflict).toHaveBeenCalledTimes(1);
	});

	it('compares the resolution with the latest version and keeps it in the form', async () => {
		const latest = { ...mockOpenConflict, resolution: 'A draft elsewhere', version: 2 };
		vi.mocked(apiModule.api.getEvidenceConflict)
			.mockResolvedValueOnce(mockOpenConflict)
			.mockResolvedValue(latest);
		vi.mocked(apiModule.api.resolveEvidenceConflict).mockRejectedValueOnce(stale);
		await resolveWith('The newspaper is wrong.');

		expect(await screen.findByRole('rowheader', { name: 'Resolution' })).toBeTruthy();
		expect(screen.getByTestId('mine').textContent).toBe('The newspaper is wrong.');
		expect(screen.getByTestId('latest').textContent).toBe('A draft elsewhere');
		expect((screen.getByLabelText('Resolution text') as HTMLTextAreaElement).value).toBe(
			'The newspaper is wrong.'
		);
		expect(screen.queryByText(/reload and try again/i)).toBeNull();
	});

	it("keeps another writer's changes to the fields the user did not edit", async () => {
		const latest = { ...mockOpenConflict, description: 'Death year disputed', version: 2 };
		vi.mocked(apiModule.api.getEvidenceConflict).mockResolvedValueOnce(mockOpenConflict).mockResolvedValue(latest);
		vi.mocked(apiModule.api.resolveEvidenceConflict).mockRejectedValueOnce(stale).mockResolvedValueOnce({
			...latest,
			status: 'resolved',
			resolution: 'The newspaper is wrong.',
			version: 3
		});
		await resolveWith('The newspaper is wrong.');

		await fireEvent.click(await screen.findByRole('button', { name: 'Save my edits' }));

		await waitFor(() => expect(apiModule.api.resolveEvidenceConflict).toHaveBeenCalledTimes(2));
		expect(vi.mocked(apiModule.api.resolveEvidenceConflict).mock.calls[1][1]).toEqual({
			resolution: 'The newspaper is wrong.',
			version: 2
		});
		expect(await screen.findByText('Death year disputed')).toBeTruthy();
	});
});
