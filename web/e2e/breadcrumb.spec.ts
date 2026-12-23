/**
 * The breadcrumb trail (#2146) where layout decides what shows: at phone width
 * a trail of three or more levels keeps its first and last level around a `…`
 * button, and on paper it is hidden. jsdom has no
 * layout, so the component test can't see either. That every page has a trail,
 * and what its crumbs read, is checked in page-conventions.spec.ts.
 */
import { expect, test, type Page } from '@playwright/test';
import { DETAIL_ROUTES } from './routes';
import { readSeed } from './seed';

const trail = (page: Page) => page.getByRole('navigation', { name: 'Breadcrumb' });
const reveal = (page: Page) => trail(page).getByRole('button', { name: 'Show hidden levels' });

async function visibleLevels(page: Page): Promise<string[]> {
	return trail(page)
		.locator('li :is(a, span)')
		.evaluateAll((levels) =>
			levels.filter((el) => el.getClientRects().length > 0).map((el) => el.textContent!.trim())
		);
}

const overflow = (page: Page) =>
	page.evaluate(() => {
		const main = document.querySelector('main')!;
		return Math.max(
			document.documentElement.scrollWidth - window.innerWidth,
			main.scrollWidth - main.clientWidth
		);
	});

for (const fontSize of ['normal', 'larger']) {
	test.describe(`at 375px with the ${fontSize} font size`, () => {
		test.use({ viewport: { width: 375, height: 900 } });

		test('a long trail collapses its middle and never scrolls the page sideways', async ({ page }) => {
			await page.addInitScript((size) => {
				localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: size }));
			}, fontSize);
			const routes = DETAIL_ROUTES.map((build) => build(readSeed()));
			let long = 0;
			for (const route of routes) {
				await page.goto(route);
				await page.waitForLoadState('networkidle');
				const all = (await trail(page).locator('li :is(a, span)').allTextContents()).map((t) => t.trim());
				if (all.length < 3) {
					await expect(reveal(page), route).toHaveCount(0);
					continue;
				}
				long++;
				expect(await visibleLevels(page), route).toEqual([all[0], all.at(-1)]);
				expect(await overflow(page), `${route}: collapsed`).toBeLessThanOrEqual(0);

				await reveal(page).click();
				await expect(reveal(page), route).toHaveCount(0);
				expect(await visibleLevels(page), route).toEqual(all);
				expect(await overflow(page), `${route}: revealed`).toBeLessThanOrEqual(0);
			}
			expect(long, 'routes with three or more levels').toBeGreaterThan(0);
		});
	});
}

test('the hidden levels open from the keyboard and lead up a level', async ({ page }) => {
	const { person } = readSeed().switcher;
	await page.setViewportSize({ width: 375, height: 900 });
	await page.goto(`/pedigree/${person.id}`);
	await expect(trail(page).getByText(person.name)).toBeAttached();

	await reveal(page).focus();
	await page.keyboard.press('Enter');
	await expect(trail(page).getByRole('link', { name: 'People' })).toBeFocused();

	await page.keyboard.press('Tab');
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(new RegExp(`/persons/${person.id}$`));
	// The new page's trail starts collapsed again.
	await expect(reveal(page)).toBeVisible();
	expect(await visibleLevels(page)).toEqual(['Browse', person.name]);
});

test('a wide screen shows every level and no reveal button', async ({ page }) => {
	const { person } = readSeed().switcher;
	await page.goto(`/persons/${person.id}`);
	await expect(trail(page).getByText(person.name)).toBeVisible();
	await expect(reveal(page)).toBeHidden();
	expect(await visibleLevels(page)).toEqual(['Browse', 'People', person.name]);
});

test('the trail does not print, under an ActionBar or a PageHeader', async ({ page }) => {
	const seed = readSeed();
	const actionBarRoutes = [
		`/persons/${seed.switcher.person.id}`,
		`/families/${seed.merge.familyId}`,
		`/families/${seed.merge.familyId}/group-sheet`,
		`/ahnentafel/${seed.switcher.person.id}`,
		`/sources/${seed.detail.sourceId}`,
		'/evidence/analyses/new'
	];
	for (const route of [...actionBarRoutes, '/persons', `/pedigree/${seed.switcher.person.id}`]) {
		await page.emulateMedia({ media: 'screen' });
		await page.goto(route);
		await page.waitForLoadState('networkidle');
		await expect(trail(page), route).toBeVisible();
		await page.emulateMedia({ media: 'print' });
		if (actionBarRoutes.includes(route)) {
			await expect(page.locator('.action-bar'), route).toBeHidden();
		} else {
			await expect(page.locator('main h1'), route).toBeVisible();
		}
		await expect(page.locator('nav[aria-label="Breadcrumb"]'), route).toBeHidden();
	}
});
