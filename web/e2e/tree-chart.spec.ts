/**
 * End-to-end tests for the unified interactive family tree chart (/tree/[id])
 * and its MyHeritage-style radial '+' add-relative flow (#1891).
 */
import { expect, test } from '@playwright/test';
import { API_BASE } from './seed';

test('interactive tree renders family around focus person and adds relatives in place via radial + menu', async ({
	page,
	request
}) => {
	// Seed a focus person and their father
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

	const famRes = await request.post(`${API_BASE}/families`, {
		data: { partner1_id: father.id, relationship_type: 'marriage' }
	});
	expect(famRes.ok()).toBeTruthy();
	const fam = await famRes.json();

	const childLinkRes = await request.post(`${API_BASE}/families/${fam.id}/children`, {
		data: { person_id: focus.id, relationship_type: 'biological' }
	});
	expect(childLinkRes.ok()).toBeTruthy();

	await page.goto(`/tree/${focus.id}`);
	await expect(page.getByRole('heading', { name: 'Family Tree' })).toBeVisible();

	// Both Francis and David are drawn on the unified tree canvas
	await expect(page.locator('.tree-chart .node')).toHaveCount(2);

	const initialTransform = await page.locator('.tree-chart svg > g').getAttribute('transform');
	expect(initialTransform).toBeTruthy();

	// Click the bottom '+' tab on David Hooey's card to open the radial overlay
	await page.getByRole('button', { name: 'Add relative to David Hooey' }).click();
	const overlay = page.getByTestId('add-relative-overlay');
	await expect(overlay).toBeVisible();

	// Father is already linked, so "Add mother", "Add brother", "Add sister", "Add partner", "Add son", "Add daughter" are offered
	await expect(overlay.getByRole('button', { name: 'Add mother' })).toBeVisible();
	await expect(overlay.getByRole('button', { name: 'Add brother' })).toBeVisible();
	await expect(overlay.getByRole('button', { name: 'Add son' })).toBeVisible();

	// Click "Add son" and create Carter Hooey in place
	await overlay.getByRole('button', { name: 'Add son' }).click();
	const dialog = page.getByRole('dialog', { name: 'Add son' });
	await expect(dialog).toBeVisible();

	await dialog.getByLabel('Given Name').fill('Carter');
	await dialog.getByRole('button', { name: 'Add son' }).click();

	await expect(dialog).toBeHidden();
	await expect(page.locator('.tree-chart .node')).toHaveCount(3);
	await expect(page.locator('.tree-chart text.given-name', { hasText: 'Carter' })).toBeVisible();

	// Verify pan/zoom transform was preserved across the in-place update
	const afterTransform = await page.locator('.tree-chart svg > g').getAttribute('transform');
	expect(afterTransform).toBe(initialTransform);
});

test('opening /tree without a home person set automatically starts from the top of the tree', async ({
	page,
	request
}) => {
	await request.delete(`${API_BASE}/settings/home-person`);
	await page.goto('/tree');
	await expect(page).toHaveURL(/\/tree\/[0-9a-f-]{36}$/);
	await expect(page.locator('.tree-chart .node').first()).toBeVisible();
});
