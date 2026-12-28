/**
 * The list of media without files (#1579): an imported reference is on it until
 * its file is attached in its owner's gallery.
 *
 * The fixture is this spec's own, so nothing another spec does can change it;
 * others add items to the same list, so it checks its own item, not the count.
 */
import { expect, test } from '@playwright/test';
import { API_BASE } from './seed';

const PNG = Buffer.from(
	'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==',
	'base64'
);

test('an item leaves the list once its file is attached', async ({ page, request }) => {
	const surname = `Awaiting${Date.now().toString(36)}`;
	const title = `Portrait ${surname}`;
	const gedcom = [
		'0 HEAD',
		'1 GEDC',
		'2 VERS 5.5.1',
		'1 CHAR UTF-8',
		'0 @M1@ OBJE',
		'1 FILE portrait.png',
		'2 FORM png',
		`2 TITL ${title}`,
		'0 @I1@ INDI',
		`1 NAME Ada /${surname}/`,
		'1 DEAT Y',
		'1 OBJE @M1@',
		'0 TRLR',
		''
	].join('\n');
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'awaiting.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);

	// Newest first, so the item is on the first page.
	await page.goto('/media/awaiting-file');
	const row = page.getByRole('listitem').filter({ hasText: title });
	await expect(row).toContainText('portrait.png');
	await expect(page.getByText(/^[\d,]+ media items? without a file$/)).toBeVisible();

	// Its owner's gallery holds it, and leads back to the list.
	const owner = row.getByRole('link', { name: `Ada ${surname}` });
	expect((await owner.boundingBox())!.height, 'tall enough to tap').toBeGreaterThanOrEqual(24);
	await owner.click();
	await expect(page.getByRole('heading', { level: 1, name: `Ada ${surname}` })).toBeVisible();
	const allWithout = page.getByRole('link', { name: 'All media without files' });
	await expect(allWithout).toHaveAttribute('href', '/media/awaiting-file');
	const link = (await allWithout.boundingBox())!;
	expect(link.height, 'tall enough to tap').toBeGreaterThanOrEqual(24);
	const card = (await page.getByRole('button', { name: `View ${title}` }).boundingBox())!;
	expect(link.y - (card.y + card.height), 'clear of the cards').toBeGreaterThanOrEqual(8);

	await page.getByRole('button', { name: `View ${title}` }).click();
	const dialog = page.getByRole('dialog');
	const attached = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/content'));
	await dialog.locator('input[type="file"]').setInputFiles({ name: 'portrait.png', mimeType: 'image/png', buffer: PNG });
	expect((await attached).ok()).toBe(true);

	const reread = page.waitForResponse((r) => r.url().includes('/media/awaiting-file?'));
	await page.goto('/media/awaiting-file');
	expect((await reread).ok()).toBe(true);
	await expect(page.getByText('Loading media without files...')).toHaveCount(0);
	await expect(page.getByRole('heading', { level: 1, name: 'Media Without Files' })).toBeVisible();
	await expect(row).toHaveCount(0);
});
