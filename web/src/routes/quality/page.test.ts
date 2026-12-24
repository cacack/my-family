import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import Page from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { back, currentPath, historyLength, resetRouter } from '#lib/test/fakeRouter.svelte.js';

vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

// Mock the API module
vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getValidationIssues: vi.fn(),
			getPersonsDuplicates: vi.fn(),
			dismissDuplicate: vi.fn(),
			batchDismissDuplicates: vi.fn(),
			listDismissedDuplicates: vi.fn(),
			restoreDuplicate: vi.fn()
		}
	};
});

const mockValidationResponse: apiModule.ValidationIssuesResponse = {
	issues: [
		{
			severity: 'error',
			code: 'missing_name',
			message: 'Person has no name',
			record_id: '11111111-1111-1111-1111-111111111111'
		},
		{
			severity: 'warning',
			code: 'missing_dates',
			message: 'Person has no birth or death date'
		}
	],
	total: 2,
	error_count: 1,
	warning_count: 2,
	info_count: 3
};

const mockDuplicatesResponse: apiModule.DuplicatesResponse = {
	duplicates: [
		{
			person1_id: 'p1-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
			person1_name: 'Jane Doe',
			person2_id: 'p2-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
			person2_name: 'Jane Doh',
			confidence: 0.87,
			match_reasons: ['Same surname', 'Birth year within 1', 'Same birth place']
		},
		{
			person1_id: 'p3-cccccccc-cccc-cccc-cccc-cccccccccccc',
			person1_name: 'John Smith',
			person2_id: 'p4-dddddddd-dddd-dddd-dddd-dddddddddddd',
			person2_name: 'Jon Smith',
			confidence: 0.72,
			match_reasons: ['Same surname']
		}
	],
	total: 2
};

const mockBatchDismissResponse: apiModule.BatchDismissResponse = {
	total: 1,
	successful: 1,
	failed: 0,
	results: [
		{
			person1_id: 'p1-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
			person2_id: 'p2-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
			success: true
		}
	]
};

const mockDismissedResponse: apiModule.DismissedDuplicatesResponse = {
	dismissals: [
		{
			person1_id: 'p5-eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee',
			person1_name: 'Tom Jones',
			person2_id: 'p6-ffffffff-ffff-ffff-ffff-ffffffffffff',
			person2_name: 'Tom Jones',
			reason: 'father and son',
			dismissed_at: '2026-10-12T09:00:00Z'
		}
	],
	total: 1
};

describe('Quality landing page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resetRouter('/quality');
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue(mockValidationResponse);
		vi.mocked(apiModule.api.getPersonsDuplicates).mockResolvedValue(mockDuplicatesResponse);
		vi.mocked(apiModule.api.dismissDuplicate).mockResolvedValue(undefined);
		vi.mocked(apiModule.api.batchDismissDuplicates).mockResolvedValue(mockBatchDismissResponse);
		vi.mocked(apiModule.api.listDismissedDuplicates).mockResolvedValue(mockDismissedResponse);
		vi.mocked(apiModule.api.restoreDuplicate).mockResolvedValue(undefined);
	});

	it('renders every tab trigger', async () => {
		render(Page);
		expect(screen.getByRole('tab', { name: /validation issues/i })).toBeDefined();
		expect(screen.getByRole('tab', { name: /^duplicates/i })).toBeDefined();
		expect(screen.getByRole('tab', { name: /^not duplicates/i })).toBeDefined();
	});

	it('names the record an issue is about and links it by kind (#1108)', async () => {
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue({
			...mockValidationResponse,
			issues: [
				{ ...mockValidationResponse.issues[0], record_type: 'person', record_name: 'Ada Lovelace' },
				{
					severity: 'warning',
					code: 'family_issue',
					message: 'Family has no partners',
					record_id: '22222222-2222-2222-2222-222222222222',
					record_type: 'family',
					record_name: 'Ada Lovelace & William King'
				}
			]
		});
		render(Page);
		const person = await screen.findByRole('link', { name: 'Ada Lovelace' });
		expect(person.getAttribute('href')).toBe('/persons/11111111-1111-1111-1111-111111111111');
		const family = screen.getByRole('link', { name: 'Ada Lovelace & William King' });
		expect(family.getAttribute('href')).toBe('/families/22222222-2222-2222-2222-222222222222');
		expect(document.body.textContent).not.toContain('11111111');
	});

	it('lists name style warnings like any other warning, each with a readable title (#1881)', async () => {
		const person = (n: number) => `${n}${n}${n}${n}${n}${n}${n}${n}-0000-0000-0000-000000000000`;
		// The messages gedcom-go gives each code, as the validation endpoint returns them.
		const styles = [
			['NAME_ALL_CAPS', 'Name style: a given name or surname with a word of two or more letters all in capitals', 'John SMITH'],
			['NAME_SPACING', 'Name style: a leading, trailing or doubled space, or a space just inside the surname slashes', 'Paul Smith'],
			['NAME_QUOTES_OR_PARENS', 'Name style: a double quote or parenthesis in the NAME value', 'John "Jack" Smith'],
			['NAME_UNCERTAIN_MARK', 'Name style: "?", "*", a digit, or "or" between two alternatives in the NAME value', 'Mary Smith or Smyth']
		] as const;
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue({
			issues: styles.map(([code, message, name], i) => ({
				severity: 'warning' as const,
				code,
				message,
				record_id: person(i + 1),
				record_type: 'person' as const,
				record_name: name
			})),
			total: 4,
			error_count: 0,
			warning_count: 4,
			info_count: 0
		});
		render(Page);

		expect(await screen.findByRole('button', { name: 'Warnings (4)' })).toBeDefined();
		for (const [i, [code, message, name]] of styles.entries()) {
			const row = screen.getByText(code).closest('tr')!;
			expect(row.textContent).toContain('Warning');
			expect(row.textContent).toContain(message);
			const link = screen.getByRole('link', { name });
			expect(link.getAttribute('href')).toBe(`/persons/${person(i + 1)}`);
		}
	});

	it('shows no severity counts and a friendly sentence when validation fails to load (#1096)', async () => {
		vi.mocked(apiModule.api.getValidationIssues).mockRejectedValue({ status: 500, message: 'boom' });
		render(Page);

		expect((await screen.findByRole('alert')).textContent).toContain(
			'Failed to load validation issues. Please try again.'
		);
		expect(screen.queryByText('boom')).toBeNull();
		// "All (0)" would read like real data.
		expect(screen.getByRole('button', { name: 'All' })).toBeTruthy();
		expect(screen.queryByText(/\(\d+\)/)).toBeNull();
	});

	it('loads validation issues with no severity filter on mount', async () => {
		render(Page);
		await waitFor(() => {
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: undefined,
				limit: 20,
				offset: 0
			});
		});
	});

	it('blames the severity filter for an empty list only when one is selected', async () => {
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue({
			issues: [],
			total: 0,
			error_count: 0,
			warning_count: 0,
			info_count: 0
		});
		render(Page);
		expect(await screen.findByText('No issues found.')).toBeDefined();
		expect(screen.queryByText(/severity filter/)).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: /^errors/i }));
		expect(await screen.findByText('No issues found at this severity.')).toBeDefined();
	});

	it('refetches with the selected severity when a filter pill is clicked', async () => {
		render(Page);

		// Initial unfiltered load establishes the count baseline.
		await waitFor(() => {
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: undefined,
				limit: 20,
				offset: 0
			});
		});

		const errorsPill = await screen.findByRole('button', { name: /^Errors \(/ });
		await fireEvent.click(errorsPill);

		await waitFor(() => {
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: 'error',
				limit: 20,
				offset: 0
			});
		});

		const warningsPill = await screen.findByRole('button', { name: /^Warnings \(/ });
		await fireEvent.click(warningsPill);

		await waitFor(() => {
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: 'warning',
				limit: 20,
				offset: 0
			});
		});

		const infoPill = await screen.findByRole('button', { name: /^Info \(/ });
		await fireEvent.click(infoPill);

		await waitFor(() => {
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: 'info',
				limit: 20,
				offset: 0
			});
		});
	});

	it('sends a batch dismiss request when a duplicate is selected and "Dismiss selected" is clicked', async () => {
		render(Page);

		// Switch to duplicates tab.
		const duplicatesTab = screen.getByRole('tab', { name: /^duplicates/i });
		await fireEvent.click(duplicatesTab);

		await waitFor(() => {
			expect(apiModule.api.getPersonsDuplicates).toHaveBeenCalled();
		});

		// Wait for the duplicates list to render.
		await screen.findByText('Jane Doe');

		// Click the first per-row checkbox (skip the page-wide select-all).
		const rowCheckbox = await screen.findByRole('checkbox', {
			name: /Select duplicate pair Jane Doe and Jane Doh/i
		});
		await fireEvent.click(rowCheckbox);

		// The bulk-action toolbar appears.
		const dismissButton = await screen.findByRole('button', { name: /^Mark selected not duplicates$/ });
		await fireEvent.click(dismissButton);

		await waitFor(() => {
			expect(apiModule.api.batchDismissDuplicates).toHaveBeenCalledWith({
				dismissals: [
					{
						person1_id: 'p1-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
						person2_id: 'p2-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb'
					}
				]
			});
		});
	});

	it('reports a partly failed batch dismissal and keeps the failed pairs selected', async () => {
		vi.mocked(apiModule.api.batchDismissDuplicates).mockResolvedValue({
			total: 2,
			successful: 1,
			failed: 1,
			results: [
				{
					person1_id: 'p1-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
					person2_id: 'p2-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
					success: true
				},
				{
					person1_id: 'p3-cccccccc-cccc-cccc-cccc-cccccccccccc',
					person2_id: 'p4-dddddddd-dddd-dddd-dddd-dddddddddddd',
					success: false,
					error: 'person not found'
				}
			]
		});
		render(Page);
		await fireEvent.click(screen.getByRole('tab', { name: /^duplicates/i }));
		await screen.findByText('Jane Doe');
		await fireEvent.click(
			await screen.findByRole('checkbox', { name: /Select duplicate pair Jane Doe and Jane Doh/i })
		);
		await fireEvent.click(
			await screen.findByRole('checkbox', {
				name: /Select duplicate pair John Smith and Jon Smith/i
			})
		);
		await fireEvent.click(
			await screen.findByRole('button', { name: /^Mark selected not duplicates$/ })
		);

		await screen.findByText(/1 of 2 pairs could not be marked not duplicates: person not found/);
		expect(screen.getByText('1 selected')).toBeDefined();
		const failed = screen.getByRole('checkbox', {
			name: /Select duplicate pair John Smith and Jon Smith/i
		});
		await waitFor(() => expect(failed.getAttribute('aria-checked')).toBe('true'));
	});

	const manyIssues: apiModule.ValidationIssuesResponse = { ...mockValidationResponse, total: 45 };

	it('restores the tab, page and severity filter from the URL (#946)', async () => {
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue(manyIssues);
		resetRouter('/quality?severity=warning&page=2');
		render(Page);
		await waitFor(() =>
			expect(apiModule.api.getValidationIssues).toHaveBeenCalledWith({
				severity: 'warning',
				limit: 20,
				offset: 20
			})
		);
		await screen.findByText('Page 2 of 3');
		expect(screen.getByRole('button', { name: /^Warnings/ }).getAttribute('aria-pressed')).toBe('true');
	});

	it('pushes page and tab changes, so Back steps through them (#946)', async () => {
		vi.mocked(apiModule.api.getValidationIssues).mockResolvedValue(manyIssues);
		render(Page);
		await screen.findByText('Page 1 of 3');

		await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
		await waitFor(() => expect(currentPath()).toBe('/quality?page=2'));
		await screen.findByText('Page 2 of 3');

		await fireEvent.click(screen.getByRole('tab', { name: /^duplicates/i }));
		await waitFor(() => expect(currentPath()).toBe('/quality?tab=duplicates'));
		expect(historyLength()).toBe(3);
		await screen.findByText('Jane Doe');

		back();
		await screen.findByText('Page 2 of 3');
		expect(screen.getByRole('tab', { name: /validation/i }).getAttribute('aria-selected')).toBe('true');
	});

	it('replaces the URL on a severity change and starts at page 1 (#946)', async () => {
		resetRouter('/quality?page=2');
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: /^Errors/ }));
		await waitFor(() => expect(currentPath()).toBe('/quality?severity=error'));
		expect(historyLength()).toBe(1);

		await fireEvent.click(screen.getByRole('button', { name: /^All/ }));
		await waitFor(() => expect(currentPath()).toBe('/quality'));
	});

	it('moves a page past the end to the last page, replacing the URL (#946)', async () => {
		resetRouter('/quality?tab=duplicates&page=9');
		render(Page);
		await waitFor(() => expect(currentPath()).toBe('/quality?tab=duplicates'));
		expect(historyLength()).toBe(1);
		await waitFor(() =>
			expect(apiModule.api.getPersonsDuplicates).toHaveBeenLastCalledWith({ limit: 20, offset: 0 })
		);
		await screen.findByText('Jane Doe');
	});

	// #1036: "Not a duplicate" is persisted, then the list reloads without it.
	it('marks one pair not a duplicate and reloads the list', async () => {
		resetRouter('/quality?tab=duplicates');
		render(Page);
		await screen.findByText('Jane Doe');
		vi.mocked(apiModule.api.getPersonsDuplicates).mockResolvedValue({
			duplicates: mockDuplicatesResponse.duplicates.slice(1),
			total: 1
		});

		await fireEvent.click(
			screen.getByRole('button', { name: 'Mark Jane Doe and Jane Doh as not a duplicate' })
		);

		await waitFor(() =>
			expect(apiModule.api.dismissDuplicate).toHaveBeenCalledWith(
				'p1-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
				'p2-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb'
			)
		);
		await waitFor(() => expect(screen.queryByText('Jane Doe')).toBeNull());
		expect(screen.getByText('John Smith')).toBeDefined();
	});

	it('lists the pairs marked not a duplicate and restores one', async () => {
		resetRouter('/quality?tab=not-duplicates');
		render(Page);
		await waitFor(() =>
			expect(apiModule.api.listDismissedDuplicates).toHaveBeenCalledWith({ limit: 20, offset: 0 })
		);
		await screen.findByText('father and son');
		expect(screen.getAllByText('Tom Jones')).toHaveLength(2);

		vi.mocked(apiModule.api.listDismissedDuplicates).mockResolvedValue({ dismissals: [], total: 0 });
		await fireEvent.click(
			screen.getByRole('button', { name: 'Restore Tom Jones and Tom Jones as a possible duplicate' })
		);

		await waitFor(() =>
			expect(apiModule.api.restoreDuplicate).toHaveBeenCalledWith(
				'p5-eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee',
				'p6-ffffffff-ffff-ffff-ffff-ffffffffffff'
			)
		);
		await screen.findByText('No pairs are marked not a duplicate.');
	});

	it('shows a failed restore and keeps the pair listed', async () => {
		vi.mocked(apiModule.api.restoreDuplicate).mockRejectedValue({ message: 'Duplicate pair is not dismissed' });
		resetRouter('/quality?tab=not-duplicates');
		render(Page);
		await screen.findByText('father and son');

		await fireEvent.click(
			screen.getByRole('button', { name: 'Restore Tom Jones and Tom Jones as a possible duplicate' })
		);

		await screen.findByText('Duplicate pair is not dismissed');
		expect(screen.getByText('father and son')).toBeDefined();
	});
});
