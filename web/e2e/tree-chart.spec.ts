/**
 * End-to-end tests for the unified family tree chart (/tree/[id]), inline
 * add-relative overlay/dialog, and /tree entry route (#1891).
 */
import AxeBuilder from '@axe-core/playwright';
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

test('choosing Family Tree from the header without a home person starts from the top of the tree', async ({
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

	const errors: string[] = [];
	page.on('pageerror', (e) => errors.push(e.message));
	await page.goto('/');
	const nav = page.getByRole('navigation', { name: 'Main navigation' });
	await nav.getByRole('link', { name: 'Family Tree' }).click();
	await expect(page).toHaveURL(new RegExp(`/tree/${earliest.id}$`));
	await expect(page.locator('.tree-chart .node').first()).toBeVisible();
	// /tree redirects to the person's tree, and Back still knows the page left (#2147).
	await expect(page.getByRole('link', { name: '← Back', exact: true })).toHaveAttribute('href', '/');
	expect(errors, 'uncaught page errors').toEqual([]);
});

test('inline + radial menu adds a child and second parent in place via POST /persons/{id}/relatives while preserving zoom', async ({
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

	const parentFamRes = await request.post(`${API_BASE}/families`, {
		data: { partner1_id: father.id, relationship_type: 'unknown' }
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

	await page.goto(`/tree/${focus.id}`);
	await expect(page.locator('.tree-chart .node')).toHaveCount(2);

	// Zoom in first so we can verify in-place tree reload keeps the current view transform
	const chartGroup = page.locator('.tree-chart svg > g');
	const initialTransform = await chartGroup.getAttribute('transform');
	expect(initialTransform).toBeTruthy();
	await page.getByRole('button', { name: '+', exact: true }).click();
	await expect(chartGroup).not.toHaveAttribute('transform', initialTransform!);
	// Wait for the 300ms D3 zoom transition to settle at its target scale
	await expect
		.poll(async () => {
			const t1 = await chartGroup.getAttribute('transform');
			await new Promise((r) => setTimeout(r, 80));
			const t2 = await chartGroup.getAttribute('transform');
			return t1 && t1 === t2 ? t1 : null;
		})
		.not.toBeNull();
	const zoomedTransform = await chartGroup.getAttribute('transform');
	expect(zoomedTransform).toBeTruthy();

	// Open radial overlay from David's '+' tab and verify no serious/critical axe issues
	await page.getByRole('button', { name: 'Add relative to David Hooey' }).click();
	const overlay = page.getByTestId('add-relative-overlay');
	await expect(overlay).toBeVisible();
	// Father slot is already filled, so only "Add mother" should appear in parents row
	await expect(overlay.getByRole('button', { name: 'Add father' })).toHaveCount(0);
	await expect(overlay.getByRole('button', { name: 'Add mother' })).toBeVisible();

	const overlayAxe = await new AxeBuilder({ page }).include('[data-testid="add-relative-overlay"]').analyze();
	expect(
		overlayAxe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
	).toEqual([]);

	// Pick "Add daughter" -> AddRelativeDialog opens
	await overlay.getByRole('button', { name: 'Add daughter' }).click();
	const dialog = page.getByRole('dialog', { name: 'Add daughter' });
	await expect(dialog).toBeVisible();
	// Dialog.Content fades in over 100 ms. Axe samples the composited pixels, so
	// wait for the settled surface rather than measuring partially transparent text.
	await expect(dialog).toHaveCSS('opacity', '1');

	const dialogAxe = await new AxeBuilder({ page }).include('[data-slot="dialog-content"]').analyze();
	expect(
		dialogAxe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
	).toEqual([]);

	const addDaughterReq = page.waitForResponse(
		(res) =>
			res.url().includes(`/api/v1/persons/${focus.id}/relatives`) &&
			res.request().method() === 'POST'
	);
	await dialog.getByLabel('Given Name').fill('Teagan');
	await dialog.getByRole('button', { name: 'Add daughter' }).click();
	const daughterRes = await addDaughterReq;
	expect(daughterRes.status()).toBe(201);

	await expect(dialog).toHaveCount(0);
	await expect(page.locator('.tree-chart .node')).toHaveCount(3);
	await expect(page.locator('.chart-info')).toContainText('1 descendant');
	await expect(page.getByRole('button', { name: 'Center tree on Teagan Hooey' })).toBeVisible();

	const afterAddTransform = await page.locator('.tree-chart svg > g').getAttribute('transform');
	expect(afterAddTransform).toBe(zoomedTransform);

	// Now add the second parent ("Add mother") in place
	await page.getByRole('button', { name: 'Add relative to David Hooey' }).click();
	await page.getByTestId('add-relative-overlay').getByRole('button', { name: 'Add mother' }).click();
	const motherDialog = page.getByRole('dialog', { name: 'Add mother' });
	await motherDialog.getByLabel('Given Name').fill('Elizabeth');
	await motherDialog.getByLabel('Surname').fill('Cobb');
	await motherDialog.getByRole('button', { name: 'Add mother' }).click();

	await expect(motherDialog).toHaveCount(0);
	await expect(page.locator('.tree-chart .node')).toHaveCount(4);
	await expect(page.locator('.chart-info')).toContainText('2 ancestors');
	await expect(page.getByRole('button', { name: 'Center tree on Elizabeth Cobb' })).toBeVisible();
});
