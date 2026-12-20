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

test('a person with no birth year is told why no historical events show', async ({ page, request }) => {
	const created = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Jean', surname: `Sansdate${Date.now().toString(36)}`, gender: 'male', death_date: '1900', death_place: 'France' }
	});
	expect(created.status(), await created.text()).toBe(201);
	const { id } = await created.json();

	await page.goto(`/persons/${id}`);
	await expect(page.getByText(/Historical events need a birth year/)).toBeVisible();
});
