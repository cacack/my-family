import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { importFollower, FOLLOW_INTERVAL_MS } from './importFollower.js';
import * as apiModule from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: { getGedcomImport: vi.fn(), getLatestGedcomImport: vi.fn() }
	};
});

type GedcomImport = apiModule.GedcomImport;
const api = apiModule.api as unknown as {
	getGedcomImport: ReturnType<typeof vi.fn>;
	getLatestGedcomImport: ReturnType<typeof vi.fn>;
};

const STARTED = '2026-12-21T10:00:00Z';
function imp(id: string, state: GedcomImport['state']): GedcomImport {
	return { id, state, filename: 'tree.ged', started_at: STARTED };
}

/** A screen that shows one import, as the import page and the onboarding step do. */
function fakeScreen(job: GedcomImport | null) {
	const screen = {
		job,
		starting: false,
		failed: false,
		ended: vi.fn()
	};
	const follower = importFollower({
		shown: () => screen.job,
		show: (latest) => (screen.job = latest),
		starting: () => screen.starting,
		followFailed: (failed) => (screen.failed = failed),
		ended: screen.ended
	});
	return { screen, follower };
}

async function tickFollow() {
	await vi.advanceTimersByTimeAsync(FOLLOW_INTERVAL_MS);
}

describe('importFollower', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.clearAllMocks();
	});
	afterEach(() => {
		vi.useRealTimers();
	});

	it('asks until the import ends, then says it ended', async () => {
		const { screen, follower } = fakeScreen(imp('a', 'running'));
		api.getGedcomImport.mockResolvedValueOnce(imp('a', 'running'));
		api.getGedcomImport.mockResolvedValueOnce(imp('a', 'completed'));
		follower.follow('a');
		await tickFollow();
		expect(screen.ended).not.toHaveBeenCalled();
		await tickFollow();
		expect(screen.job?.state).toBe('completed');
		expect(screen.ended).toHaveBeenCalledOnce();
		await tickFollow();
		expect(api.getGedcomImport).toHaveBeenCalledTimes(2);
	});

	it('reports a failed check and goes on asking', async () => {
		const { screen, follower } = fakeScreen(imp('a', 'running'));
		api.getGedcomImport.mockRejectedValueOnce({ status: 503 });
		api.getGedcomImport.mockResolvedValueOnce(imp('a', 'running'));
		follower.follow('a');
		await tickFollow();
		expect(screen.failed).toBe(true);
		await tickFollow();
		expect(screen.failed).toBe(false);
		expect(api.getGedcomImport).toHaveBeenCalledTimes(2);
	});

	it('drops an answer for an import the screen no longer shows', async () => {
		const { screen, follower } = fakeScreen(imp('a', 'running'));
		api.getGedcomImport.mockImplementation(async () => {
			screen.job = imp('b', 'running');
			return imp('a', 'completed');
		});
		follower.follow('a');
		await tickFollow();
		expect(screen.job?.id).toBe('b');
		expect(screen.ended).not.toHaveBeenCalled();
	});

	it('shows the latest import, and follows it, when the server no longer knows this one', async () => {
		const { screen, follower } = fakeScreen(imp('a', 'running'));
		api.getGedcomImport.mockRejectedValueOnce({ status: 404 });
		api.getLatestGedcomImport.mockResolvedValueOnce(imp('b', 'running'));
		api.getGedcomImport.mockResolvedValueOnce(imp('b', 'completed'));
		follower.follow('a');
		await tickFollow();
		expect(screen.job?.id).toBe('b');
		await tickFollow();
		expect(api.getGedcomImport).toHaveBeenLastCalledWith('b');
		expect(screen.ended).toHaveBeenCalledOnce();
	});

	it('does not replace an import started meanwhile with the latest', async () => {
		const { screen, follower } = fakeScreen(imp('a', 'running'));
		api.getGedcomImport.mockRejectedValueOnce({ status: 404 });
		api.getLatestGedcomImport.mockImplementation(async () => {
			screen.starting = true;
			return imp('old', 'completed');
		});
		follower.follow('a');
		await tickFollow();
		expect(screen.job?.id).toBe('a');
	});

	it('asks no more once cancelled or stopped', async () => {
		const { follower } = fakeScreen(imp('a', 'running'));
		follower.follow('a');
		follower.cancel();
		await tickFollow();
		follower.follow('a');
		follower.stop();
		await tickFollow();
		expect(api.getGedcomImport).not.toHaveBeenCalled();
	});
});
