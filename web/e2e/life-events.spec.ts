/**
 * The life events section on the person (#1621) and family (#1949) pages,
 * against the built binary (#2069).
 *
 * An editor adds, edits and deletes an event, and each change is what the page
 * shows after a reload. A row holding a record fact (a competing death) offers
 * Delete but no Edit (#1951).
 *
 * Deleting a life event moves the media placed under it onto its owner, which
 * bumps each moved item's version (#1945). The page re-reads its media gallery
 * after the delete (#2065), so editing a moved item in the lightbox right away
 * saves without a stale-version notice. Media only lands under an event through
 * GEDCOM import, so those tests import their own records under a surname no
 * other spec uses.
 */
import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { API_BASE } from './seed';

type Owner = 'person' | 'family';

/** The page's Life events section; its heading carries a count badge once it lists any. */
function eventsSection(page: Page) {
	return page.locator('section', {
		has: page.getByRole('heading', { level: 2, name: /^Life events/ })
	});
}

async function post(request: APIRequestContext, path: string, data: unknown): Promise<{ id: string }> {
	const response = await request.post(`${API_BASE}${path}`, { data });
	expect(response.status(), `POST ${path}: ${await response.text()}`).toBe(201);
	return response.json();
}

async function importGedcom(request: APIRequestContext, lines: string[]) {
	const gedcom = ['0 HEAD', '1 GEDC', '2 VERS 5.5.1', '1 CHAR UTF-8', ...lines, '0 TRLR', ''].join('\n');
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'life-events.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);
}

async function personBySurname(request: APIRequestContext, surname: string): Promise<string> {
	const response = await request.get(`${API_BASE}/search?q=${surname}`);
	expect(response.ok(), await response.text()).toBe(true);
	const { items } = await response.json();
	expect(items, `a person named ${surname} is found`).not.toHaveLength(0);
	return items[0].id as string;
}

async function listedEvents(request: APIRequestContext, owner: Owner, id: string) {
	const path = owner === 'person' ? `/persons/${id}/life-events` : `/families/${id}/life-events`;
	const response = await request.get(`${API_BASE}${path}`);
	expect(response.ok(), await response.text()).toBe(true);
	return (await response.json()).items as { fact_type: string; place?: string; holds_record_detail?: boolean }[];
}

/** A new person, or a new family of two new partners, with no life events. */
async function createOwner(request: APIRequestContext, owner: Owner, surname: string): Promise<string> {
	const person = (given: string) => post(request, '/persons', { given_name: given, surname, gender: 'unknown' });
	if (owner === 'person') return (await person('Lena')).id;
	const [partner1, partner2] = [await person('Otto'), await person('Ilse')];
	return (await post(request, '/families', { partner1_id: partner1.id, partner2_id: partner2.id })).id;
}

for (const owner of ['person', 'family'] as const) {
	test(`an editor adds, edits and deletes a life event on a ${owner} page`, async ({ page, request }) => {
		const id = await createOwner(request, owner, `Events${owner}${Date.now().toString(36)}`);
		await page.goto(owner === 'person' ? `/persons/${id}` : `/families/${id}`);
		const events = eventsSection(page);
		await expect(events.getByText('No life events yet.')).toBeVisible();

		// Add a residence.
		await events.getByRole('button', { name: 'Add event' }).click();
		const addForm = events.getByRole('form', { name: 'Add a life event' });
		await addForm.getByRole('combobox').selectOption({ label: 'Residence' });
		await addForm.getByRole('textbox', { name: 'Date', exact: true }).fill('1891');
		await addForm.getByRole('textbox', { name: 'Place', exact: true }).fill('Hamburg');
		await addForm.getByRole('button', { name: 'Add event' }).click();
		await expect(addForm).toHaveCount(0);
		const row = events.getByRole('listitem').filter({ hasText: 'Residence' });
		await expect(row).toContainText('Hamburg');

		// Edit its place.
		await row.getByRole('button', { name: 'Edit', exact: true }).click();
		const editForm = events.getByRole('form', { name: 'Edit residence' });
		await editForm.getByRole('textbox', { name: 'Place', exact: true }).fill('Bremen');
		await editForm.getByRole('button', { name: 'Save', exact: true }).click();
		await expect(editForm).toHaveCount(0);
		await expect(row).toContainText('Bremen');

		// The edit was saved, not only shown.
		await page.reload();
		await expect(eventsSection(page).getByRole('listitem').filter({ hasText: 'Residence' })).toContainText('Bremen');
		const saved = await listedEvents(request, owner, id);
		expect(saved.map((event) => [event.fact_type, event.place])).toEqual([[`${owner}_residence`, 'Bremen']]);

		// Delete it.
		await eventsSection(page).getByRole('button', { name: 'Delete', exact: true }).click();
		await page.getByRole('alertdialog').getByRole('button', { name: 'Delete', exact: true }).click();
		await expect(eventsSection(page).getByText('No life events yet.')).toBeVisible();
		await page.reload();
		await expect(eventsSection(page).getByText('No life events yet.')).toBeVisible();
		expect(await listedEvents(request, owner, id)).toEqual([]);
	});
}

test('a competing death on the person page offers Delete but no Edit', async ({ page, request }) => {
	const surname = `Rival${Date.now().toString(36)}`;
	await importGedcom(request, [
		'0 @I1@ INDI',
		`1 NAME Karl /${surname}/`,
		'1 DEAT',
		'2 DATE 1901',
		'2 PLAC Kiel',
		'1 DEAT',
		'2 DATE 1903',
		'2 PLAC Lübeck',
		'1 RESI',
		'2 PLAC Kiel'
	]);
	const personId = await personBySurname(request, surname);
	// The first DEAT is the record death; the second is the competing fact the section lists.
	const deaths = (await listedEvents(request, 'person', personId)).filter(
		(event) => event.fact_type === 'person_death' && !event.holds_record_detail
	);
	expect(deaths.map((event) => event.place)).toEqual(['Lübeck']);

	await page.goto(`/persons/${personId}`);
	const events = eventsSection(page);
	const death = events.getByRole('listitem').filter({ hasText: 'Death' });
	const residence = events.getByRole('listitem').filter({ hasText: 'Residence' });
	await expect(death).toHaveCount(1);
	await expect(death).toContainText('Lübeck');
	await expect(death.getByRole('button', { name: 'Delete', exact: true })).toBeVisible();
	await expect(death.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
	await expect(residence.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
	await expect(residence.getByRole('button', { name: 'Delete', exact: true })).toBeVisible();
});

for (const owner of ['person', 'family'] as const) {
	test(`a lightbox edit right after a life event delete on a ${owner} page saves without a conflict`, async ({
		page,
		request
	}) => {
		const surname = `Mover${owner}${Date.now().toString(36)}`;
		const residence = ['1 RESI', '2 DATE 1880', '2 PLAC Boston', '2 OBJE @O1@'];
		const photo = ['0 @O1@ OBJE', '1 FILE photos/house.jpg', '2 FORM jpg', '2 TITL House on Elm Street'];
		await importGedcom(
			request,
			owner === 'person'
				? ['0 @I1@ INDI', `1 NAME Ada /${surname}/`, ...residence, ...photo]
				: [
						'0 @I1@ INDI',
						`1 NAME Ada /${surname}/`,
						'1 FAMS @F1@',
						'0 @I2@ INDI',
						`1 NAME Abel /${surname}/`,
						'1 FAMS @F1@',
						'0 @F1@ FAM',
						'1 HUSB @I2@',
						'1 WIFE @I1@',
						...residence,
						...photo
					]
		);
		const personId = await personBySurname(request, surname);
		let id = personId;
		if (owner === 'family') {
			const person = await (await request.get(`${API_BASE}/persons/${personId}`)).json();
			id = person.families_as_partner?.[0]?.id;
			expect(id, 'the imported family is found from its partner').toBeTruthy();
		}
		const mediaPath = owner === 'person' ? `/persons/${id}/media` : `/families/${id}/media`;

		const before = (await (await request.get(`${API_BASE}${mediaPath}`)).json()).items;
		expect(before, `the imported photo is the ${owner}'s only item`).toHaveLength(1);
		const [item] = before;

		await page.goto(owner === 'person' ? `/persons/${id}` : `/families/${id}`);
		await expect(page.getByRole('button', { name: 'View House on Elm Street' })).toBeVisible();

		const events = eventsSection(page);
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
}
