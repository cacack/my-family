import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import AboutPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import type { About, UpdateStatus } from '#lib/api/client.js';
import { getAppConfig } from '#lib/stores/appConfig.svelte.js';
import { auth } from '#lib/stores/access.svelte.js';
import { REPO_URL } from '#lib/about.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return { ...actual, api: { getAbout: vi.fn() } };
});

const api = vi.mocked(apiModule.api);

function owner(update: UpdateStatus, version = '0.26.0'): About {
	return {
		version,
		build: { commit: '639eccbe', build_date: '2026-12-20T12:00:00Z', database: 'sqlite', update }
	};
}

const link = (name: string | RegExp) => screen.getByRole('link', { name }).getAttribute('href');
const updateStatus = () => screen.getByTestId('update-status').textContent?.replace(/\s+/g, ' ').trim();

describe('About page', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		getAppConfig().geocoder_enabled = false;
		auth.phase = 'open';
		auth.previewAs = null;
	});

	afterEach(() => {
		getAppConfig().geocoder_enabled = false;
	});

	it('shows a visitor the license, source, project links and credits, but no version or build', async () => {
		api.getAbout.mockResolvedValue({});
		render(AboutPage);
		expect(await screen.findByText(/free software under the GNU Affero General Public License v3.0/)).toBeDefined();
		expect(document.title).toBe('About | My Family');
		expect(screen.getByRole('heading', { level: 1, name: 'About' })).toBeDefined();
		expect(link('Read the license')).toBe(`${REPO_URL}/blob/main/LICENSE`);
		expect(link('Get the source code')).toBe(REPO_URL);
		expect(link('Repository')).toBe(REPO_URL);
		expect(link('Issues')).toBe(`${REPO_URL}/issues`);
		expect(link('Documentation')).toBe(`${REPO_URL}#readme`);
		expect(link('Wikidata')).toBe('https://www.wikidata.org/');
		expect(screen.queryByRole('heading', { name: 'Version' })).toBeNull();
		expect(screen.queryByRole('heading', { name: 'Build details' })).toBeNull();
		expect(screen.queryByRole('heading', { name: 'Updates' })).toBeNull();
	});

	it('credits OpenStreetMap only when the geocoder is on', async () => {
		api.getAbout.mockResolvedValue({});
		render(AboutPage);
		await screen.findByText(/free software/);
		expect(screen.queryByRole('link', { name: 'OpenStreetMap contributors' })).toBeNull();
		getAppConfig().geocoder_enabled = true;
		expect(await screen.findByRole('link', { name: 'OpenStreetMap contributors' })).toBeDefined();
		expect(link('Nominatim')).toBe('https://nominatim.org/');
	});

	it('shows a signed-in viewer the version and its links, but no build', async () => {
		api.getAbout.mockResolvedValue({ version: '0.26.0' });
		render(AboutPage);
		expect(await screen.findByText('My Family 0.26.0')).toBeDefined();
		expect(link('Release notes')).toBe(`${REPO_URL}/releases/tag/v0.26.0`);
		expect(link('Report a problem')).toBe(
			`${REPO_URL}/issues/new?template=bug_report.yml&environment=my-family%20v0.26.0`
		);
		expect(link('Get the source code')).toBe(`${REPO_URL}/tree/v0.26.0`);
		expect(screen.queryByRole('heading', { name: 'Build details' })).toBeNull();
		expect(screen.queryByTestId('update-status')).toBeNull();
	});

	it('opens every link in a new tab, as the app does for external links', async () => {
		api.getAbout.mockResolvedValue(owner({ state: 'available', latest_version: 'v0.27.0', url: 'https://example.test' }));
		getAppConfig().geocoder_enabled = true;
		render(AboutPage);
		await screen.findByText('v0.27.0 is available');
		const links = screen.getAllByRole('link');
		expect(links.length).toBeGreaterThan(0);
		for (const a of links) {
			expect(a.getAttribute('target')).toBe('_blank');
			expect(a.getAttribute('rel')).toBe('noopener noreferrer');
		}
	});

	it('shows a dev build with the source on main and no release notes', async () => {
		api.getAbout.mockResolvedValue(owner({ state: 'up_to_date' }, 'dev'));
		render(AboutPage);
		expect(await screen.findByText('My Family dev')).toBeDefined();
		expect(screen.queryByRole('link', { name: 'Release notes' })).toBeNull();
		expect(link('Get the source code')).toBe(REPO_URL);
	});

	it('shows a signed-out user the license, source and credits without asking the server', async () => {
		auth.phase = 'signed-out';
		render(AboutPage);
		expect(await screen.findByText(/free software under the GNU Affero General Public License v3.0/)).toBeDefined();
		expect(link('Get the source code')).toBe(REPO_URL);
		// The server's settings cannot be read yet, so the place-lookup credit says when it applies.
		expect(screen.getByText(/Where this server looks up places, it uses/)).toBeDefined();
		expect(link('OpenStreetMap contributors')).toBe('https://www.openstreetmap.org/copyright');
		expect(screen.queryByText('Loading version...')).toBeNull();
		expect(api.getAbout).not.toHaveBeenCalled();
	});

	it('forgets the last viewer when a reload fails', async () => {
		api.getAbout.mockResolvedValueOnce(owner({ state: 'off' })).mockRejectedValueOnce({ status: 500, message: 'boom' });
		render(AboutPage);
		expect(await screen.findByRole('heading', { name: 'Build details' })).toBeDefined();
		auth.previewAs = 'visitor';
		expect(await screen.findByText('Failed to load the version. Please try again.')).toBeDefined();
		expect(screen.queryByRole('heading', { name: 'Build details' })).toBeNull();
	});

	it('keeps only the latest answer when loads overlap', async () => {
		let answerFirst: (a: About) => void = () => {};
		api.getAbout
			.mockReturnValueOnce(new Promise<About>((resolve) => (answerFirst = resolve)))
			.mockResolvedValueOnce({ version: '0.26.0' });
		render(AboutPage);
		auth.previewAs = 'viewer';
		expect(await screen.findByText('My Family 0.26.0')).toBeDefined();
		answerFirst(owner({ state: 'off' }));
		await Promise.resolve();
		await waitFor(() => expect(screen.queryByRole('heading', { name: 'Build details' })).toBeNull());
	});

	it('shows the owner the build details', async () => {
		api.getAbout.mockResolvedValue(owner({ state: 'off' }));
		render(AboutPage);
		expect(await screen.findByText('639eccbe')).toBeDefined();
		expect(screen.getByText('2026-12-20T12:00:00Z')).toBeDefined();
		expect(screen.getByText('sqlite')).toBeDefined();
	});

	const checkedAt = '2026-12-20T12:00:00Z';
	const checked = new Date(checkedAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	it.each<[UpdateStatus, string]>([
		[{ state: 'off' }, 'Update check is off. Set UPDATE_CHECK_ENABLED to turn it on.'],
		[{ state: 'up_to_date', checked_at: checkedAt }, `You're on the latest release, as of ${checked}.`],
		[
			{ state: 'available', latest_version: 'v0.27.0', url: `${REPO_URL}/releases/tag/v0.27.0`, checked_at: checkedAt },
			`v0.27.0 is available (checked ${checked}).`
		],
		[{ state: 'available', latest_version: 'v0.27.0' }, 'v0.27.0 is available.']
	])('shows the owner the update state %o', async (update, text) => {
		api.getAbout.mockResolvedValue(owner(update));
		render(AboutPage);
		await screen.findByTestId('update-status');
		expect(updateStatus()).toBe(text);
		if (update.url) expect(link('v0.27.0 is available')).toBe(update.url);
	});

	it('says when the update check failed, and when it last tried', async () => {
		const checkedAt = '2026-12-20T12:00:00Z';
		api.getAbout.mockResolvedValue(owner({ state: 'failed', checked_at: checkedAt }));
		render(AboutPage);
		await screen.findByTestId('update-status');
		const when = new Date(checkedAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
		expect(updateStatus()).toBe(`Couldn't check for updates (last tried ${when}).`);
	});

	it('copies the build details and confirms it', async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
		api.getAbout.mockResolvedValue(owner({ state: 'off' }));
		render(AboutPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Copy details' }));
		expect(writeText).toHaveBeenCalledWith(
			'my-family v0.26.0\ncommit: 639eccbe\nbuilt: 2026-12-20T12:00:00Z\ndatabase: sqlite'
		);
		expect(await screen.findByRole('button', { name: 'Copied' })).toBeDefined();
		await waitFor(() => expect(screen.getByTestId('announcer').textContent).toContain('Build details copied'));
		vi.unstubAllGlobals();
	});

	it('shows a clipboard failure as an error', async () => {
		vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
		api.getAbout.mockResolvedValue(owner({ state: 'off' }));
		render(AboutPage);
		await fireEvent.click(await screen.findByRole('button', { name: 'Copy details' }));
		expect((await screen.findByRole('alert')).textContent).toMatch(/Could not copy the details/);
		expect(screen.getByRole('button', { name: 'Copy details' })).toBeDefined();
		vi.unstubAllGlobals();
	});

	it('offers a retry when the version fails to load, and keeps the license', async () => {
		api.getAbout.mockRejectedValueOnce({ status: 500, message: 'boom' }).mockResolvedValueOnce({ version: '0.26.0' });
		render(AboutPage);
		expect(await screen.findByText('Failed to load the version. Please try again.')).toBeDefined();
		expect(screen.getByText(/free software/)).toBeDefined();
		await fireEvent.click(screen.getByRole('button', { name: /retry|try again/i }));
		expect(await screen.findByText('My Family 0.26.0')).toBeDefined();
	});
});
