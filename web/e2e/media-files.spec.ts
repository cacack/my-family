/**
 * An imported media record that names several files (#2250): the gallery shows it
 * once with their number, and the lightbox pages through them in the GEDCOM's
 * order, by button and keyboard, past one that is not there.
 */
import { expect, test, type Locator, type Page } from '@playwright/test';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { API_BASE, mediaLibraryDir } from './seed';

const SURNAME = 'Manypages';
const GEDCOM = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE letter/z-front.png
2 FORM png
2 TITL Letter home
1 FILE letter/lost.png
2 FORM png
2 TITL Second page
1 FILE letter/a-back.png
2 FORM png
2 TITL Envelope
0 @I1@ INDI
1 NAME Odette /${SURNAME}/
1 DEAT Y
1 OBJE @M1@
0 TRLR
`;

let personId: string;

test.beforeAll(async ({ browser, request }) => {
	const folder = join(mediaLibraryDir(), 'letter');
	mkdirSync(folder, { recursive: true });
	// Each page its own width, so that a test can tell which one is drawn.
	for (const [name, width] of [['z-front', 300], ['a-back', 500]] as const) {
		const canvas = await browser.newPage({ viewport: { width, height: 700 }, deviceScaleFactor: 1 });
		await canvas.setContent('<body style="margin:0;background:#4a7c59"></body>');
		writeFileSync(join(folder, `${name}.png`), await canvas.screenshot());
		await canvas.close();
	}
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'letter.ged', mimeType: 'text/plain', buffer: Buffer.from(GEDCOM) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);
	const people = await request.get(`${API_BASE}/browse/surnames/${SURNAME}/persons`);
	expect(people.ok(), await people.text()).toBe(true);
	personId = (await people.json()).items[0].id as string;
});

async function openLetter(page: Page): Promise<Locator> {
	await page.goto(`/persons/${personId}`);
	const card = page.getByRole('list', { name: 'Media gallery' }).getByRole('listitem');
	await expect(card).toHaveCount(1);
	await expect(card).toContainText('3 files');
	await card.getByRole('button', { name: 'View Letter home' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	return dialog;
}

/** The width of the picture the dialog draws, once it has loaded. */
function drawnWidth(dialog: Locator) {
	return dialog.locator('.media-image').evaluate((img: HTMLImageElement) => img.naturalWidth);
}

test('pages through the files by button and keyboard', async ({ page }) => {
	const dialog = await openLetter(page);
	const pager = dialog.getByRole('group', { name: 'Files of this item' });
	await expect(pager).toContainText('File 1 of 3');
	await expect(pager).toContainText('Letter home');
	await expect.poll(() => drawnWidth(dialog)).toBe(300);

	const next = pager.getByRole('button', { name: 'Next file' });
	await next.click();
	await expect(pager).toContainText('File 2 of 3');
	await expect(pager).toContainText('Second page');
	await expect(dialog.getByText('File not stored. This item')).toBeVisible();
	await expect(dialog.locator('.media-image')).toHaveCount(0);

	await page.keyboard.press('PageDown');
	await expect(pager).toContainText('File 3 of 3');
	await expect(pager).toContainText('Envelope');
	await expect.poll(() => drawnWidth(dialog)).toBe(500);
	await expect(next).toBeFocused();

	await page.keyboard.press('PageUp');
	await page.keyboard.press('PageUp');
	await expect(pager).toContainText('File 1 of 3');
	await expect.poll(() => drawnWidth(dialog)).toBe(300);
});

test('keeps the file shown when the item is saved from it', async ({ page }) => {
	const dialog = await openLetter(page);
	const pager = dialog.getByRole('group', { name: 'Files of this item' });
	await page.keyboard.press('PageDown');
	await page.keyboard.press('PageDown');
	await expect.poll(() => drawnWidth(dialog)).toBe(500);
	await dialog.getByRole('button', { name: 'Edit details' }).click();
	await dialog.getByRole('textbox', { name: 'Description' }).fill('Sent from Lyon');
	await dialog.getByRole('button', { name: 'Save' }).click();
	await expect(dialog.getByText('Sent from Lyon')).toBeVisible();
	await expect(pager).toContainText('File 3 of 3');
	await expect.poll(() => drawnWidth(dialog)).toBe(500);
});

for (const width of [320, 375]) {
	test(`fits a phone ${width} wide, with the pager and Mark private in view`, async ({ page }, testInfo) => {
		await page.setViewportSize({ width, height: 800 });
		const dialog = await openLetter(page);
		await expect.poll(() => drawnWidth(dialog)).toBe(300);
		// Polled: the dialog zooms in as it opens.
		await expect.poll(() => dialog.boundingBox()).toEqual({ x: 0, y: 0, width, height: 800 });
		const panel = await dialog.locator('.metadata-panel').boundingBox();
		if (!panel) throw new Error('panel not laid out');
		for (const name of ['Previous file', 'Next file', 'Mark private']) {
			const button = await dialog.getByRole('button', { name, exact: true }).boundingBox();
			if (!button) throw new Error(`${name} not laid out`);
			expect(button.x, name).toBeGreaterThanOrEqual(panel.x);
			expect(button.x + button.width, name).toBeLessThanOrEqual(panel.x + panel.width);
			expect(button.y + button.height, name).toBeLessThanOrEqual(panel.y + panel.height);
		}
		await testInfo.attach(`files-${width}x800`, { body: await page.screenshot(), contentType: 'image/png' });
	});
}
