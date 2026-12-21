import { describe, it, expect } from 'vitest';
import { REPO_URL, buildText, releaseUrl, reportUrl, sourceUrl } from './about';

describe('about links', () => {
	it('pins the source and release notes to a release, adding the tag prefix once', () => {
		for (const version of ['0.26.0', 'v0.26.0']) {
			expect(sourceUrl(version)).toBe(`${REPO_URL}/tree/v0.26.0`);
			expect(releaseUrl(version)).toBe(`${REPO_URL}/releases/tag/v0.26.0`);
		}
	});

	it.each([undefined, '', 'dev', 'snapshot', '0.26.1-SNAPSHOT-639eccb', '0.26.0-rc.1'])('links %s to the repository, with no release notes', (version) => {
		expect(sourceUrl(version)).toBe(REPO_URL);
		expect(releaseUrl(version)).toBeUndefined();
	});

	it('fills the version into a bug report', () => {
		expect(reportUrl('0.26.0')).toBe(
			`${REPO_URL}/issues/new?template=bug_report.yml&environment=my-family%20v0.26.0`
		);
		expect(reportUrl('dev')).toBe(`${REPO_URL}/issues/new?template=bug_report.yml&environment=my-family%20dev`);
	});

	it('leaves the environment out when the version is unknown', () => {
		expect(reportUrl()).toBe(`${REPO_URL}/issues/new?template=bug_report.yml`);
	});
});

describe('buildText', () => {
	it('lists the version and build details', () => {
		expect(
			buildText({
				version: '0.26.0',
				build: {
					commit: '639eccbe',
					build_date: '2026-12-20T12:00:00Z',
					database: 'sqlite',
					update: { state: 'off' }
				}
			})
		).toBe('my-family v0.26.0\ncommit: 639eccbe\nbuilt: 2026-12-20T12:00:00Z\ndatabase: sqlite');
	});

	it('names a dev build as dev', () => {
		expect(buildText({ version: 'dev' })).toBe('my-family dev');
	});
});
