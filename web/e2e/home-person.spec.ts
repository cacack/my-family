/**
 * Smoke: choosing who you are in the tree (#1034) against the real binary.
 *
 * The component tests cover each piece against a mocked client. What only the
 * real stack shows is the round trip: the choice is kept by the server, the
 * relationship calculator words the line on another person's page, and the
 * chart routes without a person start from the choice.
 */
import { expect, test, type APIRequestContext } from '@playwright/test';
import { API_BASE } from './seed';

async function createPerson(request: APIRequestContext, given: string, gender: string) {
	const res = await request.post(`${API_BASE}/persons`, {
		data: { given_name: given, surname: 'Homeward', gender }
	});
	expect(res.ok()).toBe(true);
	return (await res.json()).id as string;
}

test.afterEach(async ({ request }) => {
	// Leave no home person behind for the whole-app guards.
	await request.delete(`${API_BASE}/settings/home-person`);
});

test('choosing who you are words every relationship to you and starts the charts from you', async ({
	page,
	request
}) => {
	await request.delete(`${API_BASE}/settings/home-person`);
	const mother = await createPerson(request, 'Margit', 'female');
	const child = await createPerson(request, 'Ilse', 'female');
	const family = await request.post(`${API_BASE}/families`, { data: { partner1_id: mother } });
	expect(family.ok()).toBe(true);
	const familyId = (await family.json()).id as string;
	expect((await request.post(`${API_BASE}/families/${familyId}/children`, { data: { person_id: child } })).ok()).toBe(
		true
	);

	// With no one chosen, a chart route says how to choose.
	await page.goto('/pedigree');
	await expect(page.getByText('Choose who you are to start here')).toBeVisible();

	await page.goto(`/persons/${child}`);
	await page.getByRole('button', { name: 'This is me' }).click();
	await expect(page.getByText('This is you')).toBeVisible();

	await page.goto(`/persons/${mother}`);
	const relation = page.getByRole('link', { name: 'Your mother' });
	await expect(relation).toBeVisible();
	await relation.click();
	await expect(page).toHaveURL(new RegExp(`/relationship\\?personA=${child}&personB=${mother}`));

	await page.goto('/descendancy');
	await expect(page).toHaveURL(new RegExp(`/descendancy/${child}$`));

	// Cleared from the dashboard, the person page offers the choice again.
	await page.goto('/');
	await page.getByTestId('home-person-card').getByRole('button', { name: 'Not me' }).click();
	await expect(page.getByTestId('home-person-card')).toContainText('This is me');
	await page.goto(`/persons/${mother}`);
	await expect(page.getByRole('button', { name: 'This is me' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Your mother' })).toHaveCount(0);
});

// Once for the route's load and once for the app's own store. A third would be
// the load run again for the viewer it already ran for (#1594).
for (const chosen of [true, false]) {
	test(`opening a chart route ${chosen ? 'with' : 'without'} a home person asks for them twice, not three times`, async ({
		page,
		request
	}) => {
		await request.delete(`${API_BASE}/settings/home-person`);
		const id = await createPerson(request, 'Solveig', 'female');
		if (chosen) {
			const set = await request.put(`${API_BASE}/settings/home-person`, { data: { person_id: id } });
			expect(set.ok()).toBe(true);
		}

		let reads = 0;
		page.on('request', (r) => {
			if (r.method() === 'GET' && r.url().endsWith('/api/v1/settings/home-person')) reads++;
		});
		await page.goto('/pedigree');
		if (chosen) await expect(page).toHaveURL(new RegExp(`/pedigree/${id}$`));
		else await expect(page.getByText('Choose who you are to start here')).toBeVisible();
		await page.waitForLoadState('networkidle');

		expect(reads).toBe(2);
	});
}

// The app no longer runs the route's load a second time at start-up (#1594), so
// the page itself must say the read failed and offer the way back (#2339).
for (const chart of ['pedigree', 'descendancy', 'ahnentafel']) {
	test(`/${chart} offers a retry when the home person cannot be read`, async ({ page, request }) => {
		const id = await createPerson(request, 'Solveig', 'female');
		const set = await request.put(`${API_BASE}/settings/home-person`, { data: { person_id: id } });
		expect(set.ok()).toBe(true);

		const homePerson = '**/api/v1/settings/home-person';
		await page.route(homePerson, (route) => route.fulfill({ status: 500, json: {} }));
		await page.goto(`/${chart}`);
		const retry = page.getByRole('main').getByRole('button', { name: 'Retry' });
		await expect(retry).toBeVisible();
		await expect(page.getByText('Choose who you are to start here')).toHaveCount(0);

		await page.unroute(homePerson);
		await retry.click();
		await expect(page).toHaveURL(new RegExp(`/${chart}/${id}$`));
	});
}
