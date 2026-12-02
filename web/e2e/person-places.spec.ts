/**
 * The person page maps where the person's events happened (#1030), with no
 * internet: the world outline is embedded in the binary, so with every
 * request off the server blocked the map still draws its countries, and each
 * numbered marker is reachable by keyboard. A place with no coordinates is
 * listed as not mapped.
 *
 * Coordinates only arrive through GEDCOM import here, so the spec imports its
 * own person with places and a surname no other spec uses.
 */
import { expect, test } from '@playwright/test';
import { API_BASE, BASE_URL } from './seed';

test('the person page maps their event places with external network blocked', async ({ page, request }) => {
	const surname = `Wayfarer${Date.now().toString(36)}`;
	const gedcom = [
		'0 HEAD',
		'1 GEDC',
		'2 VERS 5.5.1',
		'1 CHAR UTF-8',
		'0 @I1@ INDI',
		`1 NAME Ada /${surname}/`,
		'1 BIRT',
		'2 DATE 1 JAN 1850',
		`2 PLAC Wellington ${surname}`,
		'3 MAP',
		'4 LATI S41.2865',
		'4 LONG E174.7762',
		'1 RESI',
		'2 DATE 1880',
		`2 PLAC Boston ${surname}`,
		'3 MAP',
		'4 LATI N42.3601',
		'4 LONG W71.0589',
		'1 CENS',
		'2 DATE 1890',
		`2 PLAC Nowhere ${surname}`,
		'0 TRLR',
		''
	].join('\n');
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'places.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);
	const search = await (await request.get(`${API_BASE}/search?q=${surname}`)).json();
	const personId = search.items[0].id as string;

	const external: string[] = [];
	await page.route('**/*', (route) => {
		const url = route.request().url();
		if (url.startsWith(BASE_URL)) return route.continue();
		external.push(url);
		return route.abort();
	});

	await page.goto(`/persons/${personId}`);
	const places = page.locator('section', { has: page.getByRole('heading', { level: 2, name: 'Places', exact: true }) });
	const birth = places.getByRole('img', { name: `1. Birth, 1 JAN 1850, Wellington ${surname}` });
	const residence = places.getByRole('img', { name: `2. Residence, 1880, Boston ${surname}` });
	await expect(birth).toBeVisible();
	await expect(residence).toBeVisible();
	await expect.poll(() => places.locator('.country').count()).toBeGreaterThan(100);
	await expect(places.getByText('world outline could not be loaded')).toHaveCount(0);

	// Each marker takes keyboard focus in the order of the person's life
	await birth.focus();
	await expect(birth).toBeFocused();
	await page.keyboard.press('Tab');
	await expect(residence).toBeFocused();

	await expect(places.getByRole('list', { name: 'Mapped places' }).getByRole('listitem')).toHaveCount(2);
	await expect(places.getByRole('list', { name: 'Not mapped' })).toContainText(`Census · 1890 · Nowhere ${surname}`);
	expect(external).toEqual([]);
});
