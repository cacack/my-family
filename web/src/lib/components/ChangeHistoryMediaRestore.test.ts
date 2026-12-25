import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import ChangeHistory from './ChangeHistory.svelte';
import * as apiModule from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';
import { resetRouter } from '#lib/test/fakeRouter.svelte.js';

const branchState = vi.hoisted(() => ({ id: null as string | null }));
vi.mock('#lib/stores/activeBranch.svelte.js', () => ({ activeBranch: branchState }));
vi.mock('$app/state', async () => (await import('#lib/test/fakeRouter.svelte.js')).appState);
vi.mock('$app/navigation', async () => (await import('#lib/test/fakeRouter.svelte.js')).appNavigation);

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: { getGlobalHistory: vi.fn(), getMediaRestorePoints: vi.fn(), rollbackMedia: vi.fn() }
	};
});

const MEDIA_ID = '22222222-2222-2222-2222-222222222222';

function log(...entries: Partial<apiModule.ChangeEntry>[]) {
	return {
		items: entries.map((overrides) => ({
			id: crypto.randomUUID(),
			timestamp: '2026-01-15T10:30:00Z',
			entity_type: 'media' as const,
			entity_id: MEDIA_ID,
			entity_name: 'City directory',
			action: 'deleted' as const,
			...overrides
		})),
		total: entries.length,
		limit: 20,
		offset: 0,
		has_more: false
	};
}

/** A media item a person merge dropped has no page: the change log offers its restore (#2081). */
describe('ChangeHistory media restore', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		resetRouter('/history');
		auth.phase = 'open';
		branchState.id = null;
		vi.mocked(apiModule.api.getGlobalHistory).mockResolvedValue(log({}));
	});

	afterEach(() => {
		auth.phase = 'loading';
	});

	it('restores a merge-dropped item and reads on to the restore', async () => {
		const point = { timestamp: '2026-01-15T10:30:00Z' };
		vi.mocked(apiModule.api.getMediaRestorePoints).mockResolvedValue({
			items: [
				{ ...point, version: 2, action: 'deleted', summary: 'deleted', is_restorable: false },
				{ ...point, version: 1, action: 'created', summary: 'created', is_restorable: true }
			],
			total: 2,
			has_more: false
		});
		vi.mocked(apiModule.api.rollbackMedia).mockResolvedValue({
			entity_id: MEDIA_ID,
			entity_type: 'Media',
			new_version: 3,
			changes: {},
			message: 'Media rolled back successfully'
		});
		render(ChangeHistory);

		const open = await screen.findByRole('button', { name: 'Restore points for City directory' });
		expect(open.getAttribute('aria-expanded')).toBe('false');
		await fireEvent.click(open);
		expect(open.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.click(await screen.findByRole('button', { name: 'Restore to this version' }));
		expect((await screen.findByRole('alertdialog')).textContent).toContain('version 2 to version 1');

		vi.mocked(apiModule.api.getGlobalHistory).mockResolvedValue(log({ action: 'restored' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Confirm Rollback' }));

		expect(await screen.findByText('restored')).toBeDefined();
		expect(apiModule.api.rollbackMedia).toHaveBeenCalledWith(MEDIA_ID, 1);
		expect(screen.getByText('Media rolled back successfully')).toBeDefined();
		// The entry it was made from stays, and has the focus.
		expect(screen.getByText('deleted')).toBeDefined();
		expect(document.activeElement).toBe(open);
	});

	it('keeps restore points opened while a restore was running', async () => {
		vi.mocked(apiModule.api.getGlobalHistory).mockResolvedValue({
			...log({}, { entity_id: '33333333-3333-3333-3333-333333333333', entity_name: 'Census page' }),
			has_more: true
		});
		vi.mocked(apiModule.api.getMediaRestorePoints).mockResolvedValue({
			items: [
				{ timestamp: '2026-01-15T10:30:00Z', version: 2, action: 'deleted', summary: 'deleted', is_restorable: false },
				{ timestamp: '2026-01-15T10:30:00Z', version: 1, action: 'created', summary: 'created', is_restorable: true }
			],
			total: 2,
			has_more: false
		});
		let finish: (response: apiModule.RollbackResponse) => void = () => {};
		vi.mocked(apiModule.api.rollbackMedia).mockReturnValue(new Promise((resolve) => (finish = resolve)));
		render(ChangeHistory);

		await fireEvent.click(await screen.findByRole('button', { name: 'Restore points for City directory' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Restore to this version' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Confirm Rollback' }));
		const other = screen.getByRole('button', { name: 'Restore points for Census page', hidden: true });
		await fireEvent.click(other);
		finish({ entity_id: MEDIA_ID, entity_type: 'Media', new_version: 3, changes: {}, message: 'Media rolled back successfully' });

		expect(await screen.findByText('Media rolled back successfully')).toBeDefined();
		expect(other.getAttribute('aria-expanded')).toBe('true');
	});

	it('offers it to the owner only, on the mainline only, and for media only', async () => {
		const restorePoints = () => screen.queryByRole('button', { name: /^Restore points/ });
		auth.phase = 'visitor';
		const visitor = render(ChangeHistory);
		await screen.findByText('City directory');
		expect(restorePoints()).toBeNull();
		visitor.unmount();

		auth.phase = 'open';
		branchState.id = 'b1';
		const onBranch = render(ChangeHistory);
		await screen.findByText('City directory');
		expect(restorePoints()).toBeNull();
		onBranch.unmount();

		branchState.id = null;
		vi.mocked(apiModule.api.getGlobalHistory).mockResolvedValue(log({ entity_type: 'person' }));
		render(ChangeHistory);
		await screen.findByText('City directory');
		expect(restorePoints()).toBeNull();
	});
});
