import { describe, it, expect, beforeEach } from 'vitest';
import type { AfterNavigate } from '$app/navigation';
import { currentVisit, finishPage, originOf, recordNavigation, resetTrail } from './backLink.svelte';

const url = (path: string) => new URL(`http://localhost${path}`);

let current: string;

function record(path: string, rest: object) {
	recordNavigation({ from: { url: url(current) }, to: { url: url(path) }, ...rest } as unknown as AfterNavigate);
	current = path;
}

/** Opens `path` directly; SvelteKit's SPA `enter` navigation has a `from` with no URL. */
function open(path: string) {
	current = path;
	recordNavigation({ from: { url: null }, to: { url: url(path) }, type: 'enter' } as unknown as AfterNavigate);
}

function follow(path: string, { back = false } = {}) {
	const link = document.createElement('a');
	link.toggleAttribute('data-history-back', back);
	record(path, { type: 'link', event: { target: link } });
}

const browserBack = (path: string, delta = -1) => record(path, { type: 'popstate', delta });

/** Follows the Back link the current page shows. */
function pressBack() {
	const href = origin();
	if (!href) throw new Error(`no Back link on ${current}`);
	follow(href, { back: true });
}

const origin = () => originOf(url(current));

describe('where Back goes (#1026, #2147)', () => {
	beforeEach(() => open('/persons'));

	it('is the page the user came from, with its query and hash', () => {
		record('/persons?status=possible&page=2#list', { type: 'goto' });
		follow('/persons/p-1');
		expect(origin()).toBe('/persons?status=possible&page=2#list');
	});

	it('is nowhere on a page opened directly or reloaded', () => {
		follow('/persons/p-1');
		open('/persons/p-1');
		expect(origin()).toBeNull();
	});

	it('is nowhere while the navigation to the page has not finished', () => {
		follow('/persons/p-1');
		expect(originOf(url('/families/f-1'))).toBeNull();
	});

	it('stays the same while moving within a record, or re-rooting a chart', () => {
		follow('/persons/p-1');
		record('/persons/p-1?tab=history', { type: 'goto' });
		browserBack('/persons/p-1');
		expect(origin()).toBe('/persons');

		follow('/pedigree/p-1');
		record('/pedigree/p-2?gens=6', { type: 'goto' });
		expect(origin()).toBe('/persons/p-1');
	});

	it('is the previous record when moving from one to another of the same kind', () => {
		follow('/persons/p-1');
		follow('/persons/p-2');
		expect(origin()).toBe('/persons/p-1');
	});

	it('is the page just left when a link, not Back, leads to an earlier page', () => {
		follow('/persons/p-1');
		follow('/families/f-1');
		follow('/persons/p-1');
		expect(origin()).toBe('/families/f-1');
	});

	it('goes back one page at a time, not to and fro between two', () => {
		follow('/persons/p-1');
		follow('/families/f-1');
		follow('/persons/p-1');
		const seen = [];
		while (origin()) {
			pressBack();
			seen.push(current);
		}
		expect(seen).toEqual(['/families/f-1', '/persons/p-1', '/persons']);
	});

	it("keeps each page's own origin across the browser's Back and Forward", () => {
		follow('/persons/p-1');
		follow('/families/f-1');
		follow('/sources/s-1');
		browserBack('/persons/p-1', -2);
		expect(origin()).toBe('/persons');
		record('/families/f-1', { type: 'popstate', delta: 1 });
		expect(origin()).toBe('/persons/p-1');
	});

	it('is the page left when its link redirects, which SvelteKit reports without an event', () => {
		record('/tree/p-1', { type: 'link' });
		expect(origin()).toBe('/persons');
	});

	it('is nowhere, not the page just left, after the browser goes back past a reload', () => {
		follow('/persons/p-1');
		follow('/families/f-1');
		open('/families/f-1');
		browserBack('/persons/p-1');
		expect(origin()).toBeNull();
	});

	it("is a chart's own origin when the browser goes back to an earlier root of it", () => {
		follow('/pedigree/p-1');
		record('/pedigree/p-2', { type: 'goto' });
		follow('/persons/p-2');
		browserBack('/pedigree/p-1', -2);
		expect(origin()).toBe('/persons');
	});

	it('skips a form once it is saved', () => {
		follow('/persons/add');
		finishPage();
		record('/persons/p-9', { type: 'goto' });
		expect(origin()).toBe('/persons');
	});

	it("is the page's own origin after cancelling a form it opened", () => {
		follow('/persons/p-1');
		follow('/families/add?child=p-1');
		finishPage();
		record('/persons/p-1', { type: 'goto' });
		expect(origin()).toBe('/persons');
	});

	it('is a form left by a link before it was finished', () => {
		follow('/persons/add');
		follow('/persons/quick');
		expect(origin()).toBe('/persons/add');
	});

	it('skips a form whose save ends after the user moved on, and keeps the page they moved to', () => {
		follow('/persons/add');
		const visit = currentVisit();
		follow('/families/f-1');
		finishPage(visit);
		expect(origin()).toBe('/persons');
		record('/persons/p-9', { type: 'goto' });
		expect(origin()).toBe('/families/f-1');
	});

	it('is nowhere when only a form finished late lies between two visits to one page', () => {
		follow('/persons/add');
		const visit = currentVisit();
		follow('/persons');
		finishPage(visit);
		expect(origin()).toBeNull();
	});

	it('never leads to another host', () => {
		open('//attacker.example/sign-in');
		record('/persons/p-1', { type: 'goto' });
		expect(origin()).toBeNull();
	});

	it('is forgotten for a new viewer', () => {
		follow('/persons/p-1');
		resetTrail();
		expect(origin()).toBeNull();
		follow('/families/f-1');
		expect(origin()).toBe('/persons/p-1');
	});
});
