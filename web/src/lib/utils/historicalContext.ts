/**
 * Whether the person timeline shows historical events (#1032), as the reader
 * last chose. It is a per-browser convenience, on until turned off; storage
 * that is missing or blocked reads as on and saves nothing.
 */

const STORAGE_KEY = 'timeline-historical-context';

export function readHistoricalContext(): boolean {
	try {
		return localStorage.getItem(STORAGE_KEY) !== 'off';
	} catch {
		return true;
	}
}

export function saveHistoricalContext(on: boolean): void {
	try {
		localStorage.setItem(STORAGE_KEY, on ? 'on' : 'off');
	} catch {
		// Not remembered; the choice still holds on this page.
	}
}
