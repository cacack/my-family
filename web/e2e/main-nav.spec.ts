/**
 * The header's destinations for an owner: the wide row and the phone menu
 * offer the same ones, and Admin leads to the settings, users and import pages. The
 * suite's server runs open, where everyone is the owner; what each role sees
 * is covered by navigation.test.ts, and the header's layout by layout.spec.ts.
 */
import { expect, test, type Locator, type Page } from '@playwright/test';

const nav = (page: Page) => page.getByRole('navigation', { name: 'Main navigation' });
const hrefs = (links: Locator) => links.evaluateAll((els) => els.map((el) => el.getAttribute('href')));

test('the phone menu lists the same destinations as the wide header', async ({ page }) => {
	await page.setViewportSize({ width: 1024, height: 900 });
	await page.goto('/');
	await expect(nav(page).getByRole('link', { name: 'Family Tree' })).toBeVisible();
	const wide = await hrefs(nav(page).getByRole('link'));
	expect(wide[0]).toBe('/tree');
	for (const group of ['Browse', 'Research', 'History', 'Admin']) {
		await nav(page).getByRole('button', { name: group }).click();
		const menu = page.getByRole('menu');
		await expect(menu).toBeVisible();
		wide.push(...(await hrefs(menu.getByRole('menuitem'))));
		await page.keyboard.press('Escape');
		await expect(menu).toBeHidden();
	}

	await page.setViewportSize({ width: 375, height: 900 });
	await nav(page).getByRole('button', { name: 'Menu' }).click();
	const phone = page.getByRole('menuitem');
	await expect(phone.first()).toBeVisible();
	expect((await hrefs(phone)).sort()).toEqual(wide.sort());
});

test('an owner reaches Settings, Users and Import from the Admin menu', async ({ page }) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await page.goto('/');
	const admin = nav(page).getByRole('button', { name: 'Admin' });
	for (const [name, path] of [
		['Settings', '/settings'],
		['Users', '/users'],
		['Import', '/import']
	]) {
		await admin.click();
		await page.getByRole('menuitem', { name }).click();
		await expect(page).toHaveURL(path);
		await expect(admin).toHaveClass(/nav-active/);
	}
});

test('the g a shortcut, listed in the keyboard help, opens the family tree', async ({ page }) => {
	await page.goto('/');
	await expect(nav(page)).toBeVisible();
	await page.keyboard.press('?');
	const help = page.getByRole('dialog', { name: 'Keyboard Shortcuts' });
	await expect(help.getByText('Go to family tree')).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(help).toBeHidden();
	await page.keyboard.press('g');
	await page.keyboard.press('a');
	await expect(page).toHaveURL(/\/tree(\/|$)/);
});
