/**
 * Layout guard: no page scrolls sideways, at phone through desktop widths.
 *
 * Unit tests can't see layout - jsdom has none. This visits every top-level
 * route plus the seeded detail pages and checks the one symptom that matters
 * most: content wider than the viewport. It also checks the header controls
 * stay on-screen, which is how the original defect showed (the nav pushed the
 * search box out of view even at 1440px). The phone width is swept a second
 * time with the Larger font setting, where rem-sized layouts run out of room.
 *
 * Deliberately not a screenshot diff: those break on every intended change.
 */
import { expect, test } from '@playwright/test';
import { startAccountsServer, type AccountsServer } from './accounts-server';
import { ACCOUNTS_BASE_URL, API_BASE, readSeed } from './seed';
import { DETAIL_ROUTES, STATIC_ROUTES } from './routes';

const WIDTHS = [375, 768, 1280, 1440];

async function expectNoHorizontalOverflow(page: import('@playwright/test').Page, route: string) {
	const errors: string[] = [];
	page.on('pageerror', (e) => errors.push(e.message));

	await page.goto(route);
	await page.waitForLoadState('networkidle');

	const m = await page.evaluate(() => {
		const main = document.querySelector('main');
		const search = document.querySelector('.header-controls input');
		return {
			doc: document.documentElement.scrollWidth - window.innerWidth,
			main: main ? main.scrollWidth - main.clientWidth : 0,
			searchRight: search ? search.getBoundingClientRect().right - window.innerWidth : 0
		};
	});

	expect(m.doc, `${route}: page overflows the viewport by ${m.doc}px`).toBeLessThanOrEqual(0);
	expect(m.main, `${route}: content overflows <main> by ${m.main}px`).toBeLessThanOrEqual(0);
	expect(m.searchRight, `${route}: header search box is off-screen`).toBeLessThanOrEqual(0);
	expect(errors, `${route}: uncaught page errors`).toEqual([]);
}

for (const width of WIDTHS) {
	test.describe(`at ${width}px`, () => {
		test.use({ viewport: { width, height: 900 } });

		test('static routes do not overflow horizontally', async ({ page }) => {
			for (const route of STATIC_ROUTES) {
				await expectNoHorizontalOverflow(page, route);
			}
		});

		test('detail routes do not overflow horizontally', async ({ page }) => {
			const seed = readSeed();
			for (const route of DETAIL_ROUTES.map((build) => build(seed))) {
				await expectNoHorizontalOverflow(page, route);
			}
		});
	});
}

// The Larger font setting (150% root size) is the narrowest a phone layout gets:
// every rem-sized width, padding and grid floor grows with it. Seeding the
// stored preference before the app boots is how a returning user arrives.
test.describe('at 375px with the Larger font setting', () => {
	test.use({ viewport: { width: 375, height: 900 } });

	test.beforeEach(async ({ page }) => {
		await page.addInitScript(() => {
			localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: 'larger' }));
		});
	});

	test('static routes do not overflow horizontally', async ({ page }) => {
		for (const route of STATIC_ROUTES) {
			await expectNoHorizontalOverflow(page, route);
		}
	});

	test('detail routes do not overflow horizontally', async ({ page }) => {
		const seed = readSeed();
		for (const route of DETAIL_ROUTES.map((build) => build(seed))) {
			await expectNoHorizontalOverflow(page, route);
		}
	});
});

// A flex item shrinks by default, so a long name next to the avatar squeezed
// the circle into an oval once the font grew. The seeded name is short enough
// to wrap, so the test swaps in an unbroken one to force the squeeze.
test('the person avatar stays a circle at every font size', async ({ page }) => {
	await page.setViewportSize({ width: 375, height: 900 });
	await page.goto(`/persons/${readSeed().switcher.person.id}`);
	for (const fontSize of ['normal', 'large', 'larger']) {
		await page.evaluate((size) => {
			localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: size }));
		}, fontSize);
		await page.reload();
		const avatar = page.locator('.person-header .avatar');
		await expect(avatar).toBeVisible();
		if (fontSize === 'normal') {
			await expect(page.locator('html')).not.toHaveClass(/font-large/);
		} else {
			await expect(page.locator('html')).toHaveClass(new RegExp(`font-${fontSize}\\b`));
		}
		await page.locator('.person-title h1').evaluate((h1) => {
			h1.textContent = 'Wilhelmina'.repeat(6);
		});
		const box = await avatar.boundingBox();
		expect(box, `${fontSize}: person avatar is not rendered`).not.toBeNull();
		expect(box!.width, `${fontSize}: avatar is not square`).toBeCloseTo(box!.height, 0);
	}
});

// A card is the only place a list shows a name or title, so it must wrap rather
// than cut off. Seeded names are short, so each is swapped for a long one (#1105).
test.describe('card names and titles at 375px with the Larger font setting', () => {
	test.use({ viewport: { width: 375, height: 900 } });

	test.beforeEach(async ({ page }) => {
		await page.addInitScript(() => {
			localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: 'larger' }));
		});
	});

	test('are never clipped', async ({ page }) => {
		const seed = readSeed();
		const routes = [
			'/persons',
			'/families',
			`/families/${seed.merge.familyId}`,
			`/browse/surnames/${encodeURIComponent(seed.detail.surname)}`,
			`/browse/places/${seed.detail.placeId}`,
			'/sources'
		];
		for (const route of routes) {
			await page.goto(route);
			await page.waitForLoadState('networkidle');
			const names = page.locator('main [data-slot="card-link"] :is(h3, .partner)');
			await expect(names.first(), `${route}: no card names rendered`).toBeVisible();
			const clipped = await names.evaluateAll((els) =>
				els
					.map((el) => {
						el.textContent = 'Bartholomew Montgomery-Fitzwilliam Wolfeschlegelsteinhausen';
						return { tag: el.tagName, over: el.scrollWidth - el.clientWidth };
					})
					.filter((m) => m.over > 0)
			);
			expect(clipped, `${route}: card names cut off`).toEqual([]);
		}
	});

	test("an association's long name wraps", async ({ page }) => {
		const familyId = readSeed().merge.familyId;
		await page.route('**/families/*/associations*', (route) =>
			route.fulfill({
				json: [
					{
						id: '00000000-0000-0000-0000-000000000001',
						family_id: familyId,
						associate_id: '00000000-0000-0000-0000-000000000002',
						associate_name: 'Bartholomew Cholmondeley Wolfeschlegelsteinhausenbergerdorff-Montgomery',
						role: 'other',
						version: 1
					}
				]
			})
		);
		await page.goto(`/families/${familyId}`);
		const row = page.locator('.association-item');
		await expect(row).toBeVisible();
		const over = await row.evaluate((el) => el.scrollWidth - el.clientWidth);
		expect(over, 'association name cut off').toBeLessThanOrEqual(0);
	});
});

// A family and a source show their GEDCOM-imported media in a gallery (#1505).
// The spec imports its own, with an unbroken path, since a reference card
// shows the path in full and it must wrap rather than push the page sideways.
test.describe('family and source pages with media at 375px', () => {
	test.use({ viewport: { width: 375, height: 900 } });

	const SURNAME = 'Gallerywright';
	const SOURCE_TITLE = 'Gallerywright Estate Papers';
	const PATH = 'scans/' + 'gallerywright_estate_inventory_'.repeat(3) + 'page01.jpg';
	let familyId: string;
	let sourceId: string;

	test.beforeAll(async ({ request }) => {
		const gedcom = [
			'0 HEAD',
			'1 GEDC',
			'2 VERS 5.5.1',
			'1 CHAR UTF-8',
			'0 @M1@ OBJE',
			`1 FILE ${PATH}`,
			'2 FORM jpg',
			'2 TITL Wedding of the Gallerywright family at the old chapel',
			'0 @M2@ OBJE',
			`1 FILE ${PATH}`,
			'2 FORM jpg',
			'2 TITL Inventory of the Gallerywright estate, first page',
			'0 @I1@ INDI',
			`1 NAME Ottoline /${SURNAME}/`,
			'1 DEAT Y',
			'0 @F1@ FAM',
			'1 WIFE @I1@',
			'1 OBJE @M1@',
			'0 @S1@ SOUR',
			`1 TITL ${SOURCE_TITLE}`,
			'1 OBJE @M2@',
			'0 TRLR',
			''
		].join('\n');
		const imported = await request.post(`${API_BASE}/gedcom/import`, {
			multipart: { file: { name: 'gallery.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
		});
		expect(imported.ok(), await imported.text()).toBe(true);

		const json = async <T>(path: string): Promise<T> => {
			const response = await request.get(`${API_BASE}${path}`);
			expect(response.ok(), `GET ${path}: ${await response.text()}`).toBe(true);
			return (await response.json()) as T;
		};
		const people = await json<{ items: { id: string }[] }>(`/browse/surnames/${SURNAME}/persons`);
		const person = await json<{ families_as_partner?: { id: string }[] }>(`/persons/${people.items[0].id}`);
		familyId = person.families_as_partner![0].id;
		const sources = await json<{ sources: { id: string; title: string }[] }>(
			`/sources/search?q=${encodeURIComponent(SOURCE_TITLE)}`
		);
		sourceId = sources.sources.find((s) => s.title === SOURCE_TITLE)!.id;
	});

	for (const fontSize of ['normal', 'larger']) {
		test(`do not overflow with the ${fontSize} font setting`, async ({ page }) => {
			await page.addInitScript((size) => {
				localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: size }));
			}, fontSize);
			for (const route of [`/families/${familyId}`, `/sources/${sourceId}`]) {
				await expectNoHorizontalOverflow(page, route);
				const gallery = page.getByRole('list', { name: 'Media gallery' });
				await expect(gallery.getByText(PATH), `${route}: no media shown`).toBeVisible();
			}
		});
	}
});

// The seeded database fills /persons, and no seeded or spec-created person has
// a research status, so filtering by Certain reaches the empty state (#1156).
// Its two buttons must wrap onto the screen rather than push the page sideways.
test.describe('the People empty state at 375px', () => {
	test.use({ viewport: { width: 375, height: 900 } });

	for (const fontSize of ['normal', 'larger']) {
		test(`its actions fit with the ${fontSize} font setting`, async ({ page }) => {
			await page.addInitScript((size) => {
				localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: size }));
			}, fontSize);
			await expectNoHorizontalOverflow(page, '/persons?status=certain');
			await expect(page.getByText('No people found.')).toBeVisible();
			const actions = page.locator('main [data-testid="empty-state"] a');
			await expect(actions).toHaveText(['Add Person', 'Import GEDCOM']);
			const boxes = await actions.evaluateAll((els) =>
				els.map((el) => {
					const r = el.getBoundingClientRect();
					return { left: r.left, right: r.right };
				})
			);
			for (const box of boxes) {
				expect(box.left, 'empty-state button starts off-screen').toBeGreaterThanOrEqual(0);
				expect(box.right, 'empty-state button runs off-screen').toBeLessThanOrEqual(375);
			}
		});
	}
});

// Each label sits beside a value that may be long; the value must wrap, never
// the label (#1105: "Mothe / r:" at 375px).
for (const width of [320, 375]) {
	test(`group sheet labels stay on one line at ${width}px`, async ({ page }) => {
		await page.setViewportSize({ width, height: 900 });
		await page.goto(`/families/${readSeed().merge.familyId}/group-sheet`);
		const labels = page.locator('main :is(.label, .event-label)');
		await expect(labels.first()).toBeVisible();
		const wrapped = await labels.evaluateAll((els) => {
			for (const el of els) {
				const value = el.nextElementSibling;
				if (value) value.textContent = 'Wolfeschlegelsteinhausen Bergerdorff '.repeat(4);
			}
			return els
				.filter((el) => {
					const range = document.createRange();
					range.selectNodeContents(el);
					const lines = new Set([...range.getClientRects()].map((r) => Math.round(r.top)));
					return lines.size !== 1;
				})
				.map((el) => el.textContent);
		});
		expect(wrapped, 'group sheet labels wrapped').toEqual([]);
	});
}

async function expectHeaderOneRow(page: import('@playwright/test').Page) {
	const rows = await page.evaluate(() =>
		[...document.querySelectorAll('.app-header > *')].map((el) => {
			const r = el.getBoundingClientRect();
			return { top: r.top, bottom: r.bottom };
		})
	);
	const lowestTop = Math.max(...rows.map((r) => r.top));
	const highestBottom = Math.min(...rows.map((r) => r.bottom));
	expect(lowestTop, 'header items wrapped onto a second row').toBeLessThan(highestBottom);
}

// The grouped nav exists so the header fits on one row from 1024px up; a new
// top-level link that breaks that should fail here, not in a screenshot review.
// 1024 and 1279/1280 mirror the breakpoints in MainNav.svelte and +layout.svelte.
for (const width of [1024, 1280, 1440]) {
	test(`header is a single row at ${width}px`, async ({ page }) => {
		await page.setViewportSize({ width, height: 900 });
		await page.goto('/');
		await page.waitForLoadState('networkidle');
		await expectHeaderOneRow(page);
	});
}

// Every nav entry must be the topmost element at its own centre: header
// controls that run out of room must wrap, not lie on top of the nav (#1094).
// The search box must stay wide enough to show its whole placeholder.
async function expectHeaderUnobstructed(page: import('@playwright/test').Page, label: string) {
	const m = await page.evaluate(() => {
		const covered = [...document.querySelectorAll('.app-header .logo, .app-header .nav-wide > *')]
			.filter((el) => {
				const r = el.getBoundingClientRect();
				const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
				return !hit || !el.contains(hit);
			})
			.map((el) => el.textContent?.trim() || el.className);
		const input = document.querySelector<HTMLInputElement>('.header-controls input')!;
		const style = getComputedStyle(input);
		// Measured from the border box: Chromium 158 changed what clientWidth reports for <input>.
		const inset = ['borderLeftWidth', 'borderRightWidth', 'paddingLeft', 'paddingRight'] as const;
		const ctx = document.createElement('canvas').getContext('2d')!;
		ctx.font = style.font;
		return {
			covered,
			placeholder: ctx.measureText(input.placeholder).width,
			room: inset.reduce((w, k) => w - parseFloat(style[k]), input.getBoundingClientRect().width)
		};
	});
	expect(m.covered, `${label}: nav entries covered by another element`).toEqual([]);
	expect(m.room, `${label}: search placeholder is cut off`).toBeGreaterThanOrEqual(m.placeholder);
}

const FONT_SIZES = ['normal', 'large', 'larger'] as const;
const HEADER_WIDTHS = [1024, 1280, 1440];

// The breakpoints are in px but the header is sized in rem, so a larger font
// size shrinks the room at every width. Only the default size must fit on one row.
async function sweepHeader(page: import('@playwright/test').Page) {
	for (const fontSize of FONT_SIZES) {
		// Init scripts run in the order added, so the latest setting wins.
		await page.addInitScript((size) => {
			localStorage.setItem('accessibility-settings', JSON.stringify({ fontSize: size }));
		}, fontSize);
		for (const width of HEADER_WIDTHS) {
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, '/');
			await expectHeaderUnobstructed(page, `${fontSize} at ${width}px`);
			if (fontSize === 'normal') await expectHeaderOneRow(page);
		}
	}
}

test('the header controls never cover the nav, at any font size', async ({ page }) => {
	await sweepHeader(page);
});

// An active branch adds its switcher label to the same row. A long name must
// truncate rather than wrap the header, and must leave the search box room to
// type in at 1024px, where the row is tightest (#919).
test.describe('with a long research branch name active', () => {
	let name = '';

	test.beforeEach(async ({ page, request }) => {
		const suffix = Date.now().toString(36);
		name = `${suffix} Was the ferry keeper at Lindholm the father of Robin Ashby?`.slice(0, 60);
		const response = await request.post(`${API_BASE}/branches`, { data: { name } });
		expect(response.status(), await response.text()).toBe(201);
		const { id } = (await response.json()) as { id: string };
		await page.addInitScript((branchId) => {
			localStorage.setItem('active-branch', branchId);
		}, id);
	});

	for (const width of [1024, 1280]) {
		test(`header is a single row at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, '/');
			const switcher = page.getByRole('button', { name: `Switch research branch. Currently on ${name}` });
			await expect(switcher).toBeVisible();
			await expectHeaderOneRow(page);

			const searchRem = await page.evaluate(() => {
				const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
				return document.querySelector('.search-wrapper')!.getBoundingClientRect().width / rem;
			});
			expect(searchRem, 'header search box is narrower than 8rem').toBeGreaterThanOrEqual(8);
		});
	}

	test('the header controls never cover the nav, at any font size', async ({ page }) => {
		await sweepHeader(page);
	});
});

// Signed in, in accounts mode, the account button joins the same row (#1421).
// The suite's server runs open, so this block signs the owner in on an
// accounts-mode server beside it (accounts-server.ts, #1424). That store is
// empty, so it sweeps the static routes; the seeded detail pages are open-mode only.
test.describe('signed in, in accounts mode', () => {
	let accounts: AccountsServer;

	test.use({ baseURL: ACCOUNTS_BASE_URL });

	test.beforeAll(async () => {
		accounts = await startAccountsServer();
	});

	test.afterAll(async () => {
		await accounts?.stop();
	});

	test.beforeEach(async ({ context }) => {
		await context.addCookies((await accounts.owner.storageState()).cookies);
	});

	for (const width of WIDTHS) {
		test(`static routes do not overflow horizontally at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			for (const route of STATIC_ROUTES) {
				await expectNoHorizontalOverflow(page, route);
			}
			await expect(page.getByRole('button', { name: `Account: ${accounts.username}` })).toBeAttached();
		});
	}

	for (const width of [1024, 1279, 1280]) {
		test(`header is a single row at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, '/');
			await expect(page.getByRole('button', { name: `Account: ${accounts.username}` })).toBeVisible();
			await expectHeaderOneRow(page);
		});
	}

	test('the header controls never cover the nav, at any font size', async ({ page }) => {
		await sweepHeader(page);
	});
});

// A branch with a name and a research question. On a phone its banner once
// took 300px+, with the label in a side column squeezing the question to two
// letters (#1095).
test.describe('with a research branch and its question active', () => {
	const hypothesis = 'Test parentage of the ferry keeper via the 1850 census household';

	test.beforeEach(async ({ page, request }) => {
		const response = await request.post(`${API_BASE}/branches`, {
			data: {
				name: `Banner ${Date.now().toString(36)} parentage`,
				hypothesis
			}
		});
		expect(response.status(), await response.text()).toBe(201);
		const { id } = (await response.json()) as { id: string };
		await page.addInitScript((branchId) => {
			localStorage.setItem('active-branch', branchId);
		}, id);
	});

	for (const width of [320, 768, 1920]) {
		test(`the page does not overflow at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, '/');
			await expect(page.getByTestId('banner-research')).toBeVisible();
		});
	}

	for (const width of [375, 390]) {
		test(`the banner stays compact at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 844 });
			await expectNoHorizontalOverflow(page, '/');
			const banner = page.locator('.branch-banner');
			const question = banner.locator('.branch-hypothesis');
			await expect(question).toHaveAttribute('title', hypothesis);

			const whole = (await banner.boundingBox())!;
			const label = (await banner.locator('.branch-label').boundingBox())!;
			const asked = (await question.boundingBox())!;
			expect(whole.height, 'banner is taller than 160px').toBeLessThanOrEqual(160);
			expect(asked.y, 'question is not below the label').toBeGreaterThanOrEqual(label.y + label.height);
			expect(asked.x, 'label sits in a side column').toBeLessThan(label.x + label.width);
			expect(asked.width, 'question is squeezed').toBeGreaterThanOrEqual(100);
		});
	}
});

// The fullest banner: a name that wraps, a question, more subjects than the
// banner names, long subject names, and a mainline that moved since the fork.
// Each of these once added a line or more on a phone, to 300px in all (#1135).
test.describe('with a full research record and mainline drift active', () => {
	const hypothesis = 'Test parentage of the ferry keeper via the 1850 census household';
	let branchId = '';

	test.beforeAll(async ({ request }) => {
		const surname = `Fullbanner${Date.now().toString(36)}`;
		const subjects = [];
		for (const given of ['Wilhelmina Augusta Theodora', 'Bartholomew Maximilian', 'Ida', 'Otto']) {
			const response = await request.post(`${API_BASE}/persons`, {
				data: { given_name: given, surname }
			});
			expect(response.status(), await response.text()).toBe(201);
			subjects.push({ type: 'person', id: ((await response.json()) as { id: string }).id });
		}
		const response = await request.post(`${API_BASE}/branches`, {
			data: {
				name: `Was the ferry keeper at Lindholm the father of Robin ${surname}?`,
				hypothesis,
				subjects
			}
		});
		expect(response.status(), await response.text()).toBe(201);
		branchId = ((await response.json()) as { id: string }).id;
		// A mainline write after the fork gives the branch drift to report.
		const moved = await request.post(`${API_BASE}/persons`, {
			data: { given_name: 'Mainline', surname }
		});
		expect(moved.status(), await moved.text()).toBe(201);
	});

	test.beforeEach(async ({ page }) => {
		await page.addInitScript((id) => {
			localStorage.setItem('active-branch', id);
		}, branchId);
	});

	for (const width of [320, 375, 390]) {
		test(`the banner stays within 160px at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 844 });
			await expectNoHorizontalOverflow(page, '/');
			const banner = page.locator('.branch-banner');
			const summary = banner.getByText('Mainline moved - how branches work');
			await expect(summary).toBeVisible();
			await expect(banner.getByTestId('banner-subjects')).toBeVisible();
			const height = (await banner.boundingBox())!.height;
			expect(height, 'banner is taller than 160px').toBeLessThanOrEqual(160);

			// The drift moved into the disclosure, not out of the banner.
			await summary.click();
			await expect(banner.getByTestId('branch-drift')).toContainText('Mainline changed');
		});
	}

	for (const width of [768, 1024, 1280, 1920]) {
		test(`the page does not overflow at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, '/');
			await expect(page.getByTestId('branch-drift')).toContainText('Mainline changed');
		});
	}
});

test('every nav destination is two taps away on a phone', async ({ page }) => {
	await page.setViewportSize({ width: 375, height: 900 });
	await page.goto('/');
	await page.waitForLoadState('networkidle');

	await page.getByRole('button', { name: 'Menu', exact: true }).click();
	await page.getByRole('menuitem', { name: 'Citation Templates' }).click();
	await expect(page).toHaveURL(/\/browse\/citation-templates$/);
});

// A chart sized from its own SVG could grow with a taller window but never
// shrink again, leaving the page scrolling after a rotation or resize.
for (const chart of ['pedigree', 'descendancy']) {
	test(`the ${chart} chart shrinks back when the window gets shorter`, async ({ page }) => {
		const box = page.locator(`.${chart}-chart`);
		const height = async () => (await box.boundingBox())!.height;
		await page.setViewportSize({ width: 1280, height: 900 });
		await page.goto(`/${chart}/${readSeed().switcher.person.id}`);
		await expect(box.locator('svg g').first()).toBeAttached();
		const initial = await height();

		await page.setViewportSize({ width: 1280, height: 1300 });
		const grown = initial + 400;
		await expect.poll(height).toBeCloseTo(grown, 0);
		// Wait for the chart to redraw at the new size: the redrawn SVG is what could pin it
		const viewBoxHeight = () => box.locator('svg').evaluate((svg) => svg.viewBox.baseVal.height);
		await expect.poll(viewBoxHeight).toBeCloseTo(grown, 0);
		await page.setViewportSize({ width: 1280, height: 900 });
		await expect.poll(height).toBeCloseTo(initial, 0);
		const overflow = await page.locator('main').evaluate((m) => m.scrollHeight - m.clientHeight);
		expect(overflow, 'page scrolls after shrinking the window').toBeLessThanOrEqual(0);
	});
}

// The Evidence and Quality tabs once scrolled sideways inside their strip at
// phone widths with no hint, cutting "Proof Summaries" to "Proof S" (#1108).
// They wrap instead, so every tab is whole and on screen.
for (const width of [320, 375]) {
	for (const route of ['/evidence', '/quality']) {
		test(`the ${route} tabs are all visible at ${width}px`, async ({ page }) => {
			await page.setViewportSize({ width, height: 900 });
			await page.goto(route);
			const list = page.locator('main [data-slot="tabs-list"]');
			await expect(list).toBeVisible();
			const m = await list.evaluate((el) => ({
				over: el.scrollWidth - el.clientWidth,
				tabs: [...el.querySelectorAll('[data-slot="tabs-trigger"]')].map((tab) => {
					const r = tab.getBoundingClientRect();
					return { left: r.left, right: r.right, over: tab.scrollWidth - tab.clientWidth };
				})
			}));
			expect(m.over, `${route}: the tab strip scrolls sideways`).toBeLessThanOrEqual(0);
			for (const tab of m.tabs) {
				expect(tab.left, `${route}: a tab starts off-screen`).toBeGreaterThanOrEqual(0);
				expect(tab.right, `${route}: a tab runs off-screen`).toBeLessThanOrEqual(width);
				expect(tab.over, `${route}: a tab's label is cut off`).toBeLessThanOrEqual(0);
			}
		});
	}
}

// At 375 the From card was narrower than the To card, with the arrow beside
// only the first (#1108). Stacked, both cards take the full width.
test('the snapshot comparison cards are the same width at 375px', async ({ page }) => {
	const seed = readSeed();
	await page.setViewportSize({ width: 375, height: 900 });
	await page.goto(`/snapshots/compare?from=${seed.snapshots.beforeId}&to=${seed.snapshots.afterId}`);
	const cards = page.locator('main .endpoint');
	await expect(cards).toHaveCount(2);
	const widths = await cards.evaluateAll((els) => els.map((el) => el.getBoundingClientRect().width));
	expect(widths[0]).toBeCloseTo(widths[1], 0);
});

// A viewer is shown a placeholder instead of a protected person (ADR-008 §3,
// #1466). The suite's server runs open, where everyone sees everything, so the
// viewer's auth status and the placeholder responses are stubbed; every other
// call is served for real.
test.describe('a viewer shown a placeholder', () => {
	test.beforeEach(async ({ page }) => {
		const { id } = readSeed().switcher.person;
		const placeholder = { id, given_name: 'Living', surname: '', gender: 'female', redacted: true };
		await page.route('**/api/v1/auth/status', (route) =>
			route.fulfill({
				json: {
					mode: 'accounts',
					setup_required: false,
					account: {
						id: '00000000-0000-4000-8000-000000000002',
						username: 'viewer',
						display_name: 'Tree Viewer',
						role: 'viewer'
					}
				}
			})
		);
		await page.route(
			(url) => url.pathname === `/api/v1/persons/${id}`,
			(route) => route.fulfill({ json: { ...placeholder, version: 1 } })
		);
		await page.route(
			(url) => url.pathname === `/api/v1/pedigree/${id}`,
			(route) =>
				route.fulfill({
					json: {
						root: {
							...placeholder,
							generation: 0,
							father: { id: '00000000-0000-4000-8000-000000000003', given_name: 'Albert', surname: 'Ashworth', gender: 'male', generation: 1, birth_date: { year: 1890 } },
							mother: { ...placeholder, id: '00000000-0000-4000-8000-000000000004', generation: 1 }
						},
						total_ancestors: 2,
						max_generation: 1
					}
				})
		);
	});

	for (const width of [320, 375, 1280]) {
		test(`the person page shows no detail and does not overflow at ${width}px`, async ({ page }) => {
			const { id } = readSeed().switcher.person;
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, `/persons/${id}`);
			await expect(page.getByRole('heading', { name: 'Living', level: 1 })).toBeVisible();
			await expect(page.getByTestId('redacted-notice')).toBeVisible();
			await expect(page.getByRole('img', { name: 'Details hidden' })).toBeVisible();
			for (const name of ['Edit', 'More actions']) {
				await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
			}
			await expect(page.getByRole('heading', { name: 'Birth' })).toHaveCount(0);
			await expect(page.getByText('Not assessed')).toHaveCount(0);
		});

		test(`the pedigree marks the placeholders and does not overflow at ${width}px`, async ({ page }) => {
			const { id } = readSeed().switcher.person;
			await page.setViewportSize({ width, height: 900 });
			await expectNoHorizontalOverflow(page, `/pedigree/${id}`);
			await expect(page.locator('[data-testid="redacted-marker"]')).toHaveCount(2);
		});
	}
});

// The header search marks living and private people (#1557). A long name with
// both badges must wrap inside the dropdown rather than push it sideways. The
// seed has no such person, so the search response is stubbed.
test('the header search dropdown with privacy badges does not overflow at 375px', async ({ page }) => {
	await page.route(
		(url) => url.pathname === '/api/v1/search',
		(route) =>
			route.fulfill({
				json: {
					items: [
						{
							id: '00000000-0000-4000-8000-000000000005',
							given_name: 'Charles Philip Arthur George',
							surname: 'Mountbatten-Windsor',
							birth_date: { year: 1948 },
							living: true,
							private: true
						}
					],
					total: 1
				}
			})
	);
	await page.setViewportSize({ width: 375, height: 900 });
	await page.goto('/');
	await page.locator('.header-controls input').fill('Windsor');
	const option = page.getByRole('option', { name: /Living person Private person/ });
	await expect(option).toBeVisible();

	const m = await page.evaluate(() => {
		const dropdown = document.querySelector('.header-controls .dropdown')!;
		const rect = dropdown.getBoundingClientRect();
		return {
			doc: document.documentElement.scrollWidth - window.innerWidth,
			dropdown: dropdown.scrollWidth - dropdown.clientWidth,
			left: rect.left,
			right: rect.right - window.innerWidth
		};
	});
	expect(m.doc, `page overflows the viewport by ${m.doc}px`).toBeLessThanOrEqual(0);
	expect(m.dropdown, `the dropdown scrolls sideways by ${m.dropdown}px`).toBeLessThanOrEqual(0);
	expect(m.left, 'the dropdown starts off-screen').toBeGreaterThanOrEqual(0);
	expect(m.right, 'the dropdown runs off-screen').toBeLessThanOrEqual(0);
});
