/**
 * A GEDCOM import runs on the server apart from the page that started it
 * (#2120). The component tests pin how the import page shows each state; this
 * spec shows the wiring against the real binary: an import started from the
 * page completes, and a reload shows the import that ended while the page was
 * gone, its result a click away.
 */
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
