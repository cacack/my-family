/**
 * A GEDCOM import runs on the server apart from the page that started it
 * (#2120). The component tests pin how the import page shows each state; this
 * spec shows the wiring against the real binary: an import started from the
 * page completes, and a reload shows the import that ended while the page was
 * gone, its result a click away.
 */
import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

const SURNAME = 'Outlivesrequest';
const gedcom = `0 HEAD\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ada /${SURNAME}/\n0 TRLR\n`;

test('an import started from the page is reported again after a reload', async ({ page }) => {
	await page.goto('/import');
	await page.locator('input[type="file"]').setInputFiles({
		name: 'outlives.ged',
		mimeType: 'text/plain',
		buffer: Buffer.from(gedcom)
	});
	await page.getByRole('button', { name: 'Import File' }).click();

	await expect(page.getByRole('heading', { name: 'Import Successful!' })).toBeVisible();
	await expect(page.getByText(/"outlives\.ged", finished/)).toBeVisible();

	await page.reload();
	const summary = page.getByTestId('last-import');
	await expect(summary).toContainText('Last import: "outlives.ged"');
	await expect(summary).toContainText('1 person, 0 families and 0 media items imported');
	await expect(page.getByText('Browse Files')).toBeVisible();

	await summary.getByRole('button', { name: 'View result' }).click();
	await expect(page.getByRole('heading', { name: 'Import Successful!' })).toBeVisible();

	await page.goto(`/search?q=${SURNAME}`);
	await expect(page.getByText(`Ada ${SURNAME}`).first()).toBeVisible();
});

/**
 * A running import's progress (#2123). The suite's imports finish in a moment,
 * so the server's report of one mid-way is stubbed: the page is real, and so
 * is how it renders and announces that report, which axe checks.
 */
test('a running import shows its progress accessibly', async ({ page }) => {
	const running = {
		id: '00000000-0000-4000-8000-000000002123',
		state: 'running',
		filename: 'large.ged',
		started_at: new Date().toISOString(),
		progress: {
			phase: 'storing',
			done: 7000,
			total: 10000,
			percent: 69,
			failures: 2,
			last_failure: 'Failed to import family @F9@: no partners',
			storing_seconds_remaining: 150,
			steps: [
				{ name: 'reading', state: 'done', done: 5_600_000, total: 5_600_000 },
				{ name: 'persons', state: 'done', done: 5642, total: 5642 },
				{ name: 'families', state: 'running', done: 1358, total: 2000 },
				{ name: 'events', state: 'pending', done: 0, total: 2358 },
				{ name: 'checking', state: 'pending', done: 0, total: -1 }
			]
		}
	};
	await page.route(/\/api\/v1\/gedcom\/imports\/(latest|00000000-)/, (route) =>
		route.fulfill({ json: running })
	);

	await page.goto('/import');
	const bar = page.getByRole('progressbar', { name: 'Import progress' });
	await expect(bar).toHaveAttribute('aria-valuenow', '69');
	await expect(page.getByRole('status').filter({ hasText: 'Storing families' })).toBeAttached();
	const steps = page.getByRole('list', { name: 'Import steps' }).getByRole('listitem');
	await expect(steps).toHaveCount(5);
	await expect(steps.nth(1)).toContainText('People');
	await expect(steps.nth(1)).toContainText('5,642');
	await expect(steps.nth(2)).toHaveAttribute('aria-current', 'step');
	await expect(page.getByTestId('import-estimate')).toHaveText(
		'About 3 minutes left to store the records (estimate)'
	);
	await expect(page.getByTestId('import-failures')).toContainText('2 errors so far');

	const { violations } = await new AxeBuilder({ page }).analyze();
	const blocking = violations
		.filter((v) => v.impact === 'serious' || v.impact === 'critical')
		.flatMap((v) => v.nodes.map((n) => `[${v.id}] ${n.target.join(' ')}`));
	expect(blocking).toEqual([]);
});

/**
 * Onboarding's import step starts the same background import and follows it
 * until it ends (#2123); Continue then carries its person count to the
 * wizard's last step. The seeded store is not empty, so the dashboard's lists
 * are stubbed empty to bring up the wizard; the import itself is real.
 */
test('an import started from onboarding completes and continues to the last step', async ({
	page
}) => {
	await page.route(/\/api\/v1\/(persons|families)\?/, (route) =>
		route.fulfill({ json: { items: [], total: 0 } })
	);
	const onboardingGedcom = `0 HEAD\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ada /Onboarded/\n0 @I2@ INDI\n1 NAME Bea /Onboarded/\n0 TRLR\n`;

	await page.goto('/');
	await page.getByRole('button', { name: /Import GEDCOM/ }).click();
	await page.locator('input[type="file"]').setInputFiles({
		name: 'onboarding.ged',
		mimeType: 'text/plain',
		buffer: Buffer.from(onboardingGedcom)
	});
	await page.getByRole('button', { name: 'Import File' }).click();

	await expect(page.getByRole('heading', { name: 'Import Successful!' })).toBeVisible();
	await page.getByRole('button', { name: 'Continue' }).click();

	await expect(page.getByRole('heading', { name: "You're All Set!" })).toBeVisible();
	await expect(page.getByText('Successfully imported 2 people into your family tree.')).toBeVisible();
});
