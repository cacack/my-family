/**
 * End-to-end tests for the unified read-only family tree chart (/tree/[id])
 * and /tree entry route (#1891).
 */
import { expect, test } from '@playwright/test';
import { API_BASE } from './seed';

test('family tree renders ancestors, spouses, and descendants and re-roots when cards are activated', async ({
	page,
	request
}) => {
	const fatherRes = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Francis', surname: 'Hooey', gender: 'male', birth_date: '1941' }
	});
	expect(fatherRes.ok()).toBeTruthy();
	const father = await fatherRes.json();

	const focusRes = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'David', surname: 'Hooey', gender: 'male', birth_date: '1974' }
	});
	expect(focusRes.ok()).toBeTruthy();
	const focus = await focusRes.json();

	const spouseRes = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Stacie', surname: 'Brownlee', gender: 'female', birth_date: '1976' }
	});
	expect(spouseRes.ok()).toBeTruthy();
	const spouse = await spouseRes.json();

	const childRes = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Carter', surname: 'Hooey', gender: 'male', birth_date: '2003' }
	});
	expect(childRes.ok()).toBeTruthy();
	const child = await childRes.json();

	const parentFamRes = await request.post(`${API_BASE}/families`, {
		data: { partner1_id: father.id, relationship_type: 'marriage' }
	});
	expect(parentFamRes.ok()).toBeTruthy();
	const parentFam = await parentFamRes.json();

	const focusLinkRes = await request.post(`${API_BASE}/families/${parentFam.id}/children`, {
		data: { person_id: focus.id, relationship_type: 'biological' }
	});
	expect(focusLinkRes.ok()).toBeTruthy();

	const ownFamRes = await request.post(`${API_BASE}/families`, {
		data: { partner1_id: focus.id, partner2_id: spouse.id, relationship_type: 'marriage' }
	});
	expect(ownFamRes.ok()).toBeTruthy();
	const ownFam = await ownFamRes.json();

	const childLinkRes = await request.post(`${API_BASE}/families/${ownFam.id}/children`, {
		data: { person_id: child.id, relationship_type: 'biological' }
	});
	expect(childLinkRes.ok()).toBeTruthy();

	await page.goto(`/tree/${focus.id}`);
	await expect(page.getByRole('heading', { name: 'Family Tree' })).toBeVisible();
	await expect(page).toHaveTitle('Family Tree: David Hooey | My Family');

	// Ancestor, focus, and descendant nodes plus spouse card render on the unified canvas
	await expect(page.locator('.tree-chart .node')).toHaveCount(3);
	await expect(page.locator('.tree-chart .spouse-group')).toHaveCount(1);
	await expect(page.locator('.chart-info')).toContainText('1 ancestor');
	await expect(page.locator('.chart-info')).toContainText('1 descendant');

	// Clicking a relative card re-roots the tree on that person
	await page.getByRole('button', { name: 'Center tree on Francis Hooey' }).click();
	await expect(page).toHaveURL(new RegExp(`/tree/${father.id}$`));
	await expect(page).toHaveTitle('Family Tree: Francis Hooey | My Family');

	// Keyboard Enter on a card trigger also re-roots the tree
	const davidCard = page.getByRole('button', { name: 'Center tree on David Hooey' });
	await davidCard.focus();
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(new RegExp(`/tree/${focus.id}$`));

	const stacieCard = page.getByRole('button', { name: 'Center tree on Stacie Brownlee' });
	await stacieCard.focus();
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(new RegExp(`/tree/${spouse.id}$`));
});

test('choosing Family Tree from the People menu without a home person starts from the top of the tree', async ({
	page,
	request
}) => {
	const earliestRes = await request.post(`${API_BASE}/persons`, {
		data: { given_name: 'Earliest', surname: 'Ancestor', birth_date: '0100' }
	});
	expect(earliestRes.ok()).toBeTruthy();
	const earliest = await earliestRes.json();

	const clearRes = await request.delete(`${API_BASE}/settings/home-person`);
	expect(clearRes.ok()).toBeTruthy();

	await page.goto('/');
	const nav = page.getByRole('navigation', { name: 'Main navigation' });
	await nav.getByRole('button', { name: 'People' }).click();
	await page.getByRole('menuitem', { name: 'Family Tree' }).click();
	await expect(page).toHaveURL(new RegExp(`/tree/${earliest.id}$`));
	await expect(page.locator('.tree-chart .node').first()).toBeVisible();
});
