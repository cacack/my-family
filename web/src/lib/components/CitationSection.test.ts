import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/svelte';
import CitationSection from './CitationSection.svelte';
import * as apiModule from '#lib/api/client.js';
import { PERSON_FACT_TYPES } from '#lib/utils/evidence.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPersonCitations: vi.fn(),
			searchSources: vi.fn(),
			createCitation: vi.fn(),
			deleteCitation: vi.fn(),
			updateCitation: vi.fn()
		}
	};
});

describe('CitationSection', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({ citations: [], total: 0 });
	});

	// The API rejects any fact type outside domain.FactType, and a person's
	// citation must name a person fact.
	it('offers only person fact types the API accepts, defaulting to birth', async () => {
		render(CitationSection, { props: { personId: 'p-1' } });
		await fireEvent.click(await screen.findByRole('button', { name: 'Add Citation' }));

		const select = screen.getByLabelText('Fact Type') as HTMLSelectElement;
		const values = Array.from(select.options).map((o) => o.value);
		expect(values).toEqual(PERSON_FACT_TYPES);
		expect(values).not.toContain('general');
		expect(values.every((v) => v.startsWith('person_'))).toBe(true);
		expect(select.value).toBe('person_birth');
	});

	// A birth or death cited from the person names the one on the person's
	// record (fact_id = the person's ID); any other fact names no instance (#1319).
	it.each([
		['person_birth', 'p-1'],
		['person_death', 'p-1'],
		['person_occupation', undefined],
		['person_general', undefined]
	])('sends fact_id for %s as %s', async (factType, factID) => {
		vi.mocked(apiModule.api.searchSources).mockResolvedValue({
			sources: [{ id: 's-1', title: 'Parish register' }],
			total: 1
		} as Awaited<ReturnType<typeof apiModule.api.searchSources>>);
		vi.mocked(apiModule.api.createCitation).mockResolvedValue({} as apiModule.Citation);
		render(CitationSection, { props: { personId: 'p-1' } });
		await fireEvent.click(await screen.findByRole('button', { name: 'Add Citation' }));

		await fireEvent.input(screen.getByPlaceholderText('Search for a source...'), { target: { value: 'Parish' } });
		await fireEvent.click(await screen.findByRole('button', { name: /Parish register/ }));
		await fireEvent.change(screen.getByLabelText('Fact Type'), { target: { value: factType } });
		await fireEvent.submit(screen.getByLabelText('Fact Type').closest('form')!);

		expect(apiModule.api.createCitation).toHaveBeenCalledWith(
			expect.objectContaining({ fact_type: factType, fact_owner_id: 'p-1', fact_id: factID })
		);
	});

	it('names a citation of the person as a whole as one (#1581)', async () => {
		vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({
			citations: [
				{
					id: 'c-1',
					source_id: 's-1',
					source_title: 'Parish register',
					fact_type: 'person_general',
					fact_owner_id: 'p-1',
					version: 1
				} as apiModule.Citation
			],
			total: 1
		});
		render(CitationSection, { props: { personId: 'p-1' } });

		expect((await screen.findByText('Person as a Whole')).className).toContain('fact-type');
	});

	// A citation shows when its entry was recorded and its note, the GEDCOM
	// DATA.DATE and NOTE kept as its entry date and analysis (#1853).
	it('shows the entry date and analysis of a citation', async () => {
		vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({
			citations: [
				{
					id: 'c-1',
					source_id: 's-1',
					source_title: 'Parish register',
					fact_type: 'person_birth',
					fact_owner_id: 'p-1',
					entry_date: '3 MAR 1901',
					analysis: 'Recorded a year after the birth.',
					version: 1
				} as apiModule.Citation
			],
			total: 1
		});
		render(CitationSection, { props: { personId: 'p-1' } });

		expect(await screen.findByText('Entry recorded 3 MAR 1901')).toBeDefined();
		expect(screen.getByText('Recorded a year after the birth.')).toBeDefined();
	});

	// A GEDCOM PAGE can span CONT lines; a text input would strip the breaks (#1174).
	it('edits the page in a textarea that keeps line breaks', async () => {
		render(CitationSection, { props: { personId: 'p-1' } });
		await fireEvent.click(await screen.findByRole('button', { name: 'Add Citation' }));

		const page = screen.getByLabelText('Page') as HTMLTextAreaElement;
		expect(page.tagName).toBe('TEXTAREA');
		await fireEvent.input(page, { target: { value: 'Folio 12\nEntry 3' } });
		expect(page.value).toBe('Folio 12\nEntry 3');
	});

	// Only a stale version reads as "updated elsewhere"; a refusal keeps its message (#988).
	describe('a 409 on delete', () => {
		const citation = {
			id: 'c-1',
			source_id: 's-1',
			source_title: 'Parish register',
			fact_type: 'person_birth',
			fact_owner_id: 'p-1',
			version: 1
		} as apiModule.Citation;

		async function deleteIt() {
			vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({ citations: [citation], total: 1 });
			render(CitationSection, { props: { personId: 'p-1' } });
			await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
			const dialog = await screen.findByRole('alertdialog');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		}

		it('shows the server message for a refusal, with no retry', async () => {
			const message = 'The citation is referenced by a proof summary';
			vi.mocked(apiModule.api.deleteCitation).mockRejectedValue({ status: 409, code: 'CONFLICT', message });
			await deleteIt();

			expect(await screen.findByRole('alert')).toHaveProperty('textContent', message);
			expect(screen.queryByRole('button', { name: 'Try Again' })).toBeNull();
		});

		it('shows the stale-version notice and a retry for a version conflict', async () => {
			vi.mocked(apiModule.api.deleteCitation).mockRejectedValue({
				status: 409,
				code: 'VERSION_CONFLICT',
				message: 'version conflict'
			});
			await deleteIt();

			expect((await screen.findByRole('alert')).textContent).toContain(
				'This record was updated by another operation'
			);
			expect(screen.getByRole('button', { name: 'Try Again' })).toBeTruthy();
		});
	});
	describe('the private mark (#1413)', () => {
		const citation = {
			id: 'c-1',
			source_id: 's-1',
			source_title: 'Parish register',
			fact_type: 'person_birth',
			fact_owner_id: 'p-1',
			version: 1
		} as apiModule.Citation;

		function show(...citations: apiModule.Citation[]) {
			vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({ citations, total: citations.length });
			render(CitationSection, { props: { personId: 'p-1' } });
		}

		it('marks a citation private and shows the named badge', async () => {
			vi.mocked(apiModule.api.updateCitation).mockResolvedValue({ ...citation, private: true, version: 2 });
			show(citation);
			expect(await screen.findByText('Parish register')).toBeDefined();
			expect(screen.queryByRole('img', { name: 'Private citation' })).toBeNull();

			await fireEvent.click(screen.getByRole('button', { name: 'Mark private' }));

			expect(apiModule.api.updateCitation).toHaveBeenCalledWith('c-1', { private: true, version: 1 });
			expect(await screen.findByRole('img', { name: 'Private citation' })).toBeDefined();
			expect(screen.getByRole('button', { name: 'Unmark private' })).toBeDefined();
		});

		it('unmarks a private citation', async () => {
			vi.mocked(apiModule.api.updateCitation).mockResolvedValue({ ...citation, private: false, version: 3 });
			show({ ...citation, private: true, version: 2 });

			await fireEvent.click(await screen.findByRole('button', { name: 'Unmark private' }));

			expect(apiModule.api.updateCitation).toHaveBeenCalledWith('c-1', { private: false, version: 2 });
			expect(await screen.findByRole('button', { name: 'Mark private' })).toBeDefined();
			expect(screen.queryByRole('img', { name: 'Private citation' })).toBeNull();
		});

		it('applies the mark to the latest version on Try Again after a stale version', async () => {
			vi.mocked(apiModule.api.updateCitation)
				.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' })
				.mockResolvedValueOnce({ ...citation, private: true, version: 3 });
			show(citation);

			await fireEvent.click(await screen.findByRole('button', { name: 'Mark private' }));
			vi.mocked(apiModule.api.getPersonCitations).mockResolvedValue({
				citations: [{ ...citation, version: 2 }],
				total: 1
			});
			await fireEvent.click(await screen.findByRole('button', { name: 'Try Again' }));

			expect(apiModule.api.updateCitation).toHaveBeenLastCalledWith('c-1', { private: true, version: 2 });
			expect(await screen.findByRole('img', { name: 'Private citation' })).toBeDefined();
		});

		it('shows a refusal', async () => {
			vi.mocked(apiModule.api.updateCitation).mockRejectedValue({ status: 403, message: 'Not allowed' });
			show(citation);

			await fireEvent.click(await screen.findByRole('button', { name: 'Mark private' }));

			expect((await screen.findByRole('alert')).textContent).toBe('Not allowed');
		});
	});
});
