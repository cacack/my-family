import { api, type ApiError, type GedcomImport } from '#lib/api/client.js';

/** How often a running import is asked how it is getting on. */
export const FOLLOW_INTERVAL_MS = 1000;

/** What a screen that shows an import gives importFollower. */
export interface ImportScreen {
	/** The import the screen shows. */
	shown: () => GedcomImport | null;
	/** Show job, or no import, in place of the one shown. */
	show: (job: GedcomImport | null) => void;
	/** Whether a new import is being started, which a late answer must not replace. */
	starting: () => boolean;
	/** The last check on the import failed, or did not; the import goes on regardless. */
	followFailed: (failed: boolean) => void;
	/** The import followed has ended; the screen shows it as it ended. */
	ended: () => void | Promise<void>;
}

/**
 * Follows a running import for screen, asking how it is getting on until it
 * ends (#2120). An answer for an import the screen no longer shows is dropped;
 * an import the server no longer knows, as after a restart that kept no
 * reports, gives way to the latest it knows. Shared by the import page and the
 * onboarding import step (#2123).
 */
export function importFollower(screen: ImportScreen) {
	let timer: ReturnType<typeof setTimeout> | undefined;
	let stopped = false;

	/** Ask how the import id is getting on until it ends. */
	function follow(id: string) {
		clearTimeout(timer);
		timer = setTimeout(async () => {
			const stale = () => stopped || screen.shown()?.id !== id;
			try {
				const latest = await api.getGedcomImport(id);
				if (stale()) return;
				screen.show(latest);
				screen.followFailed(false);
			} catch (e) {
				if (stale()) return;
				if ((e as ApiError).status === 404) {
					screen.followFailed(false);
					await showLatestInstead();
					return;
				}
				screen.followFailed(true);
			}
			if (screen.shown()?.state === 'running') {
				follow(id);
				return;
			}
			await screen.ended();
		}, FOLLOW_INTERVAL_MS);
	}

	/** Show the latest import the server knows of in place of the one shown. */
	async function showLatestInstead() {
		const forgotten = screen.shown()?.id;
		let latest: GedcomImport | null = null;
		try {
			latest = await api.getLatestGedcomImport();
		} catch {
			// The screen works without it: it offers a new import.
		}
		// An import started meanwhile is not replaced.
		if (stopped || screen.starting() || screen.shown()?.id !== forgotten) return;
		screen.show(latest);
		if (latest?.state === 'running') follow(latest.id);
	}

	return {
		follow,
		/** Stop asking about the import followed, as when the screen drops it. */
		cancel: () => clearTimeout(timer),
		/** Stop for good, as when the screen goes. */
		stop: () => {
			stopped = true;
			clearTimeout(timer);
		}
	};
}
