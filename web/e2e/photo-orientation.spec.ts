/**
 * A phone portrait stored sideways (#2024): a landscape JPEG whose EXIF
 * Orientation 6 turns it upright. A face box is in the photo as displayed
 * (ADR-015 §1), so the server takes a box on its lower part, and the face crop
 * on the person's page and the crop editor's saved photo both show the area
 * the box marks.
 *
 * The photo is drawn by the browser: stored 300x200, green with a red square
 * at stored (200, 50), 100 on a side. Orientation 6 displays it 200x300 with
 * the square at (50, 200): the lower part, where the box goes.
 */
import { expect, test, type Page } from '@playwright/test';
import { API_BASE } from './seed';

const TITLE = 'Sideways portrait';
const BOX = { left: 50, top: 200, width: 100, height: 100 };

let taggedId: string;
let photoId: string;

/** JPEG data with an EXIF segment naming orientation 6, right after the start marker. */
function withOrientation6(jpeg: Buffer): Buffer {
	// APP1 "Exif": a big-endian TIFF header and IFD0 with one SHORT entry, Orientation (0x0112) = 6.
	const exif = Buffer.from([
		0xff, 0xe1, 0x00, 0x22, 0x45, 0x78, 0x69, 0x66, 0x00, 0x00,
		0x4d, 0x4d, 0x00, 0x2a, 0x00, 0x00, 0x00, 0x08,
		0x00, 0x01, 0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x06, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00
	]);
	return Buffer.concat([jpeg.subarray(0, 2), exif, jpeg.subarray(2)]);
}

type Point = { x: number; y: number };
type Pixel = [number, number, number];

/** Decode an image in the browser and read the color at each point given as a fraction of its size. */
async function pixelsAt(page: Page, image: Buffer, mimeType: string, points: Point[]) {
	return page.evaluate(
		async ({ src, points }) => {
			const img = new Image();
			img.src = src;
			await img.decode();
			const canvas = document.createElement('canvas');
			canvas.width = img.naturalWidth;
			canvas.height = img.naturalHeight;
			const ctx = canvas.getContext('2d')!;
			ctx.drawImage(img, 0, 0);
			const colors = points.map(({ x, y }) => {
				const d = ctx.getImageData(Math.floor(x * canvas.width), Math.floor(y * canvas.height), 1, 1).data;
				return [d[0], d[1], d[2]] as [number, number, number];
			});
			return { width: canvas.width, height: canvas.height, colors };
		},
		{ src: `data:${mimeType};base64,${image.toString('base64')}`, points }
	);
}

const isRed = ([r, g, b]: Pixel) => r > 180 && g < 90 && b < 90;
const isGreen = ([r, g, b]: Pixel) => g > 100 && r < 90 && b < 90;

test.beforeAll(async ({ browser, request }) => {
	const canvas = await browser.newPage({ viewport: { width: 300, height: 200 } });
	await canvas.setContent(
		'<body style="margin:0;background:#008a00">' +
			'<div style="position:absolute;left:200px;top:50px;width:100px;height:100px;background:#e00000"></div></body>'
	);
	const stored = await canvas.screenshot({ type: 'jpeg', quality: 95 });
	await canvas.close();

	const owner = await request.post(`${API_BASE}/persons`, { data: { given_name: 'Olive', surname: 'Orientation' } });
	expect(owner.ok()).toBe(true);
	const tagged = await request.post(`${API_BASE}/persons`, { data: { given_name: 'Tilda', surname: 'Orientation' } });
	expect(tagged.ok()).toBe(true);
	taggedId = (await tagged.json()).id as string;

	const media = await request.post(`${API_BASE}/persons/${(await owner.json()).id}/media`, {
		multipart: {
			title: TITLE,
			media_type: 'photo',
			file: { name: 'portrait.jpg', mimeType: 'image/jpeg', buffer: withOrientation6(stored) }
		}
	});
	expect(media.ok(), await media.text()).toBe(true);
	photoId = (await media.json()).id as string;

	// The lower part of the displayed photo: below the stored image's 200-pixel height.
	const tag = await request.post(`${API_BASE}/media/${photoId}/tags`, { data: { person_id: taggedId, ...BOX } });
	expect(tag.status(), await tag.text()).toBe(201);
});

test('the box on a sideways-stored portrait reads back on the same face', async ({ request }) => {
	const tags = await request.get(`${API_BASE}/media/${photoId}/tags`);
	const [tag] = (await tags.json()).items;
	expect({ left: tag.left, top: tag.top, width: tag.width, height: tag.height }).toEqual(BOX);
});

test('the face crop on the person page shows the boxed face', async ({ page }) => {
	await page.goto(`/persons/${taggedId}`);
	const tile = page.getByRole('button', { name: `View ${TITLE}` });
	const face = tile.locator('img.face-image.cropped');
	await expect(face).toBeVisible();
	await expect.poll(() => face.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth)).toBe(200);

	// The crop is a square around the box with a margin: red in the middle, green at the top edge.
	const shot = await tile.locator('.face-frame').screenshot();
	const { colors } = await pixelsAt(page, shot, 'image/png', [
		{ x: 0.5, y: 0.6 },
		{ x: 0.5, y: 0.05 }
	]);
	expect(isRed(colors[0]), `middle ${colors[0]} is the red face`).toBe(true);
	expect(isGreen(colors[1]), `top edge ${colors[1]} is the green margin`).toBe(true);
});

test('the crop editor saves the boxed face', async ({ page, request }) => {
	await page.goto(`/persons/${taggedId}`);
	await page.getByRole('button', { name: `View ${TITLE}` }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Edit photo' }).click();
	const editor = page.getByRole('dialog', { name: 'Edit photo' });
	await expect(editor.getByText(`Saved photo: ${BOX.width} by ${BOX.height} pixels`)).toBeVisible();
	await editor.getByRole('button', { name: 'Save as new photo' }).click();
	await expect(editor).toBeHidden();

	const list = await request.get(`${API_BASE}/persons/${taggedId}/media`);
	const edited = (await list.json()).items.find((m: { title: string }) => m.title === `${TITLE} (edited)`);
	expect(edited, 'the saved copy is listed').toBeTruthy();
	const content = await request.get(`${API_BASE}/media/${edited.id}/content`);
	expect(content.ok()).toBe(true);

	const corners = [0.1, 0.9].flatMap((x) => [0.1, 0.9].map((y) => ({ x, y })));
	const saved = await pixelsAt(page, await content.body(), edited.mime_type, [{ x: 0.5, y: 0.5 }, ...corners]);
	expect({ width: saved.width, height: saved.height }).toEqual({ width: BOX.width, height: BOX.height });
	for (const color of saved.colors) expect(isRed(color), `${color} is the red face`).toBe(true);
});
