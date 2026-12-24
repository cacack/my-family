/**
 * The owner's backup setting (#2249): turning uploads off under Backup is saved
 * at once, tells the owner beside Empty tree that other backups lack them, and
 * leaves that button's backup a full one.
 */
import { expect, test, type Page } from '@playwright/test';
import { API_BASE } from './seed';

test.afterEach(async ({ request }) => {
	await request.put(`${API_BASE}/settings/backup`, { data: { include_media: true } });
});

async function downloadedPath(page: Page, button: string): Promise<string> {
	const download = page.waitForEvent('download');
	await page.getByRole('button', { name: button }).click();
	const { pathname, search } = new URL((await download).url());
	return pathname + search;
}

test('the backup setting keeps keyboard focus while it is saved', async ({ page }) => {
	await page.goto('/settings');
	const include = page.getByLabel('Include uploaded files in backups');
	const notice = page.getByText('Your other backups lack them');
	await include.focus();
	await page.keyboard.press('Space');
	await expect(notice).toBeVisible();
	await expect(include).toBeFocused();
	await page.keyboard.press('Space');
	await expect(notice).toHaveCount(0);
	await expect(include).toBeFocused();
});

test('uploads left out of backups are still in the one offered before emptying the tree', async ({ page }) => {
	await page.goto('/settings');
	const include = page.getByLabel('Include uploaded files in backups');
	const notice = page.getByText('Your other backups lack them');
	await expect(include).toBeChecked();
	await expect(notice).toHaveCount(0);

	await include.click();
	await expect(notice).toBeVisible();
	await page.reload();
	await expect(include).not.toBeChecked();
	await expect(notice).toBeVisible();

	expect(await downloadedPath(page, 'Download backup')).toBe('/api/v1/backup');
	expect(await downloadedPath(page, 'Download a backup first')).toBe('/api/v1/backup?full=true');

	await include.click();
	await expect(notice).toHaveCount(0);
	await expect(include).toBeChecked();
});
