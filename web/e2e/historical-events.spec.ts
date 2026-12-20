/**
 * Historical events on the person timeline (#1032), against the built binary.
 *
 * The events come from the set that ships with the app, matched by the
 * person's lifetime and the countries of their places (ADR-012). Adding a life
 * event in another country in the Life events section brings that country's
 * events onto the timeline, and the "Historical context" choice survives a
 * reload.
 */
import { expect, test, type Page } from '@playwright/test';
import { API_BASE } from './seed';

function timeline(page: Page) {
	return page.getByRole('list', { name: 'Life timeline' });
}

function eventsSection(page: Page) {
	return page.locator('section', { has: page.getByRole('heading', { level: 2, name: /^Life events/ }) });
}

test('historical events follow the life events added and can be turned off', async ({ page, request }) => {
	const created = await request.post(`${API_BASE}/persons`, {
		data: {
			given_name: 'Marie',
			surname: `Histoire${Date.now().toString(36)}`,
			gender: 'female',
			birth_date: '1850',
			birth_place: 'Lyon, Rhône, France',
			death_date: '1900'
		}
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();

	await page.goto(`/persons/${id}`);
	const franco = timeline(page).getByRole('link', { name: 'Franco-Prussian War' });
	await expect(franco).toBeVisible();
	await expect(franco).toHaveAttribute('href', 'https://www.wikidata.org/wiki/Q46083');
	await expect(timeline(page).getByRole('listitem').filter({ has: page.getByRole('link', { name: 'Franco-Prussian War' }) })).toContainText('Historical');
	await expect(timeline(page).getByText('American Civil War')).toHaveCount(0);

	// A residence in the United States brings that country's events in.
	const events = eventsSection(page);
	await events.getByRole('button', { name: 'Add event' }).click();
	const addForm = events.getByRole('form', { name: 'Add a life event' });
	await addForm.getByRole('combobox').selectOption({ label: 'Residence' });
	await addForm.getByRole('textbox', { name: 'Date', exact: true }).fill('1880');
	await addForm.getByRole('textbox', { name: 'Place', exact: true }).fill('Chicago, Illinois, USA');
	await addForm.getByRole('button', { name: 'Add event' }).click();
	await expect(timeline(page).getByRole('link', { name: 'American Civil War' })).toBeVisible();

	// Turned off, they go, and stay gone after a reload.
	await page.getByRole('checkbox', { name: 'Historical context' }).uncheck();
	await expect(timeline(page).getByText('Franco-Prussian War')).toHaveCount(0);
	await page.reload();
	await expect(timeline(page).getByText('Residence')).toBeVisible();
	await expect(page.getByRole('checkbox', { name: 'Historical context' })).not.toBeChecked();
	await expect(timeline(page).getByText('Franco-Prussian War')).toHaveCount(0);
});

/**
 * Each historical entry says where it applied (#2102): its countries, or
 * Worldwide, and a long list of countries wraps at phone width.
 */
test('each historical event shows its countries or Worldwide, without overflow at 390px', async ({ page, request }) => {
	const created = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Thomas', surname: `Scope${Date.now().toString(36)}`, gender: 'male', birth_date: '1800', birth_place: 'Bristol, England', death_date: '1920' }
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();

	for (const width of [1280, 390]) {
		await page.setViewportSize({ width, height: 900 });
		await page.goto(`/persons/${id}`);
		const entry = (name: string) => timeline(page).getByRole('listitem').filter({ has: page.getByRole('link', { name }) });
		await expect(entry('Napoleonic Wars')).toContainText('England');
		await expect(entry('1918–1920 flu pandemic')).toContainText('Worldwide');
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
		expect(overflow, `${width}px: page overflows the viewport by ${overflow}px`).toBeLessThanOrEqual(0);
	}
});

test('a person with no birth year is told why no historical events show', async ({ page, request }) => {
	const created = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Jean', surname: `Sansdate${Date.now().toString(36)}`, gender: 'male', death_date: '1900', death_place: 'France' }
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();

	await page.goto(`/persons/${id}`);
	await expect(page.getByText(/Historical events need a birth year/)).toBeVisible();
});

/**
 * Events entered for the tree (#1893): one added on the Historical events
 * page shows on the timeline of a person who lived then in its country, and a
 * bundled event hidden there leaves the timeline until shown again.
 */
test('an event entered for the tree shows on the timeline, and a hidden one leaves it', async ({ page, request }) => {
	const suffix = Date.now().toString(36);
	const created = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Jean', surname: `Baxter${suffix}`, gender: 'female', birth_date: '1850', birth_place: 'Dundee, Angus, Scotland', death_date: '1900' }
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();
	const fire = `Mill fire ${suffix}`;
	const flu = '1889–1892 flu pandemic';
	const fluId = 'wikidata:Q10658304';

	// The hide and the entered event are tree-wide, so undo them even when an
	// assertion fails, or later specs would miss the bundled flu pandemic.
	try {
		await page.goto('/historical-events');
		await page.getByRole('button', { name: 'Add Event' }).first().click();
		const form = page.getByRole('form', { name: 'Add historical event' });
		await form.getByLabel(/^Name/).fill(fire);
		await form.getByLabel(/^Start year/).fill('1889');
		await form.getByLabel(/^Category/).selectOption({ label: 'Other' });
		await form.getByLabel(/^Countries/).fill('Scotland');
		await form.getByLabel(/^Citations/).fill('Dundee Courier, 3 Mar 1889');
		await form.getByRole('button', { name: 'Add Event' }).click();
		const yours = page.getByRole('region', { name: 'Entered for this tree' });
		await expect(yours.getByText(fire)).toBeVisible();
		await page.getByRole('button', { name: `Hide ${flu}` }).click();
		await expect(page.getByRole('button', { name: `Show ${flu}` })).toBeVisible();

		await page.goto(`/persons/${id}`);
		const entered = timeline(page).getByRole('link', { name: fire });
		await expect(entered).toBeVisible();
		await expect(entered).toHaveAttribute('href', '/historical-events');
		await expect(timeline(page).getByRole('listitem').filter({ has: page.getByRole('link', { name: fire }) })).toContainText(`${fire} · Other`);
		await expect(timeline(page).getByText(flu)).toHaveCount(0);

		// Shown again and the event deleted, the timeline is as it was.
		await page.goto('/historical-events');
		await page.getByRole('button', { name: `Show ${flu}` }).click();
		await expect(page.getByRole('button', { name: `Hide ${flu}` })).toBeVisible();
		await page.getByRole('button', { name: `Delete ${fire}` }).click();
		await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click();
		await expect(yours.getByText(fire)).toHaveCount(0);

		await page.goto(`/persons/${id}`);
		await expect(timeline(page).getByRole('link', { name: flu })).toBeVisible();
		await expect(timeline(page).getByText(fire)).toHaveCount(0);
	} finally {
		await request.delete(`${API_BASE}/historical-events/bundled/${fluId}/hidden`);
		const list = await request.get(`${API_BASE}/historical-events`);
		const { items } = (await list.json()) as { items: { id: string; name: string; version?: number }[] };
		for (const event of items.filter((e) => e.name === fire)) {
			await request.delete(`${API_BASE}/historical-events/${event.id}?version=${event.version}`);
		}
	}
});

/**
 * Hiding a bundled event from the person timeline (#2103): it leaves the
 * timeline at once, the confirmation links to the Historical events page, and
 * shown again there it is back on the timeline.
 */
test('a bundled event hidden from the timeline is shown again from the Historical events page', async ({ page, request }) => {
	const created = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Lucie', surname: `Cachee${Date.now().toString(36)}`, gender: 'female', birth_date: '1850', birth_place: 'Lyon, Rhône, France', death_date: '1900' }
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();
	const war = 'Franco-Prussian War';

	// The hide is tree-wide: undo it even when an assertion fails.
	try {
		await page.goto(`/persons/${id}`);
		await expect(page.getByRole('link', { name: 'Manage historical events' })).toHaveAttribute('href', '/historical-events');
		await expect(timeline(page).getByRole('link', { name: war })).toBeVisible();

		await timeline(page).getByRole('button', { name: `Hide ${war}` }).click();
		await expect(timeline(page).getByText(war)).toHaveCount(0);
		const notice = page.getByRole('status').filter({ hasText: 'is hidden for the whole tree' });
		await expect(notice).toContainText(`${war} is hidden for the whole tree.`);

		await notice.getByRole('link', { name: 'Show it again on the Historical events page' }).click();
		await expect(page).toHaveURL(/\/historical-events$/);
		await page.getByRole('button', { name: `Show ${war}` }).click();
		await expect(page.getByRole('button', { name: `Hide ${war}` })).toBeVisible();

		await page.goto(`/persons/${id}`);
		await expect(timeline(page).getByRole('link', { name: war })).toBeVisible();
	} finally {
		await request.delete(`${API_BASE}/historical-events/bundled/wikidata:Q46083/hidden`);
	}
});

/**
 * GEDCOM has no place for the tree's historical events (#2105): an event
 * entered for the tree and a hidden bundled event are named on the Import &
 * Export page before the GEDCOM download, with where they are kept instead.
 */
test('the GEDCOM export says the historical events entered and hidden are not included', async ({ page, request }) => {
	const name = `Mill flood ${Date.now().toString(36)}`;
	const war = 'wikidata:Q46083';
	const notice = page.getByRole('note', { name: 'Not included in GEDCOM' });

	try {
		const created = await request.post(`${API_BASE}/historical-events`, {
			data: { name, start_year: 1889, category: 'other' }
		});
		expect(created.status(), await created.text()).toBe(201);
		const hidden = await request.put(`${API_BASE}/historical-events/bundled/${war}/hidden`);
		expect(hidden.ok(), await hidden.text()).toBe(true);

		await page.goto('/import');
		await expect(notice).toContainText('Historical events are not included in GEDCOM');
		await expect(notice).toContainText(/\d+ historical events? you entered/);
		await expect(notice).toContainText(/\d+ hidden marks? on (a )?built-in events?/);
		await expect(notice).toContainText('A backup or the JSON Complete Tree export keeps them.');
	} finally {
		await request.delete(`${API_BASE}/historical-events/bundled/${war}/hidden`);
		const list = await request.get(`${API_BASE}/historical-events`);
		const { items } = (await list.json()) as { items: { id: string; name: string; version?: number }[] };
		for (const event of items.filter((e) => e.name === name)) {
			await request.delete(`${API_BASE}/historical-events/${event.id}?version=${event.version}`);
		}
	}
});
