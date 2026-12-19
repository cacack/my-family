/**
 * Deleting a life event moves the media placed under it onto the person's
 * record, which bumps each moved item's version (#1945). The person page
 * re-reads its media gallery after the delete (#2065), so editing a moved item
 * in the lightbox right away saves without a stale-version notice.
 *
 * Media only lands under an event through GEDCOM import, so the spec imports
 * its own person with a residence carrying a photo, under a surname no other
 * spec uses.
 */
import { expect, test } from '@playwright/test';
import { API_BASE } from './seed';

test('a lightbox edit right after a life event delete saves without a conflict', async ({ page, request }) => {
	const surname = `Mover${Date.now().toString(36)}`;
	const gedcom = [
		'0 HEAD',
		'1 GEDC',
		'2 VERS 5.5.1',
		'1 CHAR UTF-8',
		'0 @I1@ INDI',
		`1 NAME Ada /${surname}/`,
		'1 RESI',
		'2 DATE 1880',
		'2 PLAC Boston',
		'2 OBJE @O1@',
		'0 @O1@ OBJE',
		'1 FILE photos/house.jpg',
		'2 FORM jpg',
		'2 TITL House on Elm Street',
		'0 TRLR',
		''
	].join('\n');
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'event-media.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);
	const search = await (await request.get(`${API_BASE}/search?q=${surname}`)).json();
	const personId = search.items[0].id as string;

	const before = (await (await request.get(`${API_BASE}/persons/${personId}/media`)).json()).items;
	expect(before, 'the imported photo is the person\'s only item').toHaveLength(1);
	const [item] = before;

	await page.goto(`/persons/${personId}`);
	await expect(page.getByRole('button', { name: 'View House on Elm Street' })).toBeVisible();

	const events = page.locator('section', {
		has: page.getByRole('heading', { level: 2, name: /^Life events/ })
	});
	await events.getByRole('button', { name: 'Delete', exact: true }).click();
	await page.getByRole('alertdialog').getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(events.getByText('No life events yet.')).toBeVisible();
	// The delete moved the photo with a MediaUpdated change, so the page's copy is stale unless re-read.
	const moved = await (await request.get(`${API_BASE}/media/${item.id}`)).json();
	expect(moved.version, 'the delete bumped the photo\'s version').toBeGreaterThan(item.version);

	await page.getByRole('button', { name: 'View House on Elm Street' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('button', { name: 'Edit details' }).click();
	await dialog.getByRole('textbox', { name: /^Title/ }).fill('The Elm Street house, 1880');
	await dialog.getByRole('button', { name: 'Save' }).click();

	await expect(dialog.getByRole('heading', { name: 'The Elm Street house, 1880', exact: true })).toBeVisible();
	await expect(dialog.getByText('changed elsewhere')).toHaveCount(0);
	const saved = await (await request.get(`${API_BASE}/media/${item.id}`)).json();
	expect(saved.title).toBe('The Elm Street house, 1880');
});
