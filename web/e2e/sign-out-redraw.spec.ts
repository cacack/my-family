/**
 * Signing out on a tree that lets visitors in keeps the app on screen, so the
 * page must be rebuilt as a visitor sees it (#1445, #1483): a living person the
 * signed-in user was looking at becomes the placeholder (ADR-008 §3), and
 * nothing fetched as the signed-in user stays behind. Needs sign-in, so it runs
 * against an accounts-mode server (accounts-server.ts).
 */
import { expect, test, type Page, type Response } from '@playwright/test';
import { letVisitorsIn, signIn, startAccountsServer, type AccountsServer } from './accounts-server';
import { ACCOUNTS_BASE_URL } from './seed';

// Each part is distinctive, so either one alone in the page or a response is a leak.
const GIVEN_NAME = 'Zephyrine';
const SURNAME = 'Quillfeather';
const REAL_NAME = new RegExp(`${GIVEN_NAME}|${SURNAME}`, 'i');

let accounts: AccountsServer;
let personId: string;

test.use({ baseURL: ACCOUNTS_BASE_URL });

test.beforeAll(async () => {
	accounts = await startAccountsServer();
	await letVisitorsIn(accounts.owner);
	// A recent birth and no death: the living rule counts them as living.
	const person = await accounts.owner.post('/api/v1/persons', {
		data: {
			given_name: GIVEN_NAME,
			surname: SURNAME,
			birth_date: String(new Date().getFullYear() - 30)
		}
	});
	expect(person.status()).toBe(201);
	personId = (await person.json()).id;
});

test.afterAll(async () => {
	await accounts?.stop();
});

/**
 * A wait for the page's requests to be over: none in flight, and none started
 * since the last look. `networkidle` will not do, since it is about the
 * document's load and nothing here loads a new one.
 */
function trackRequests(page: Page): () => Promise<void> {
	let started = 0;
	let ended = 0;
	page.on('request', () => started++);
	page.on('requestfinished', () => ended++);
	page.on('requestfailed', () => ended++);
	return async () => {
		let lastStarted = -1;
		const quiet = () => {
			const idle = started === ended && started === lastStarted;
			lastStarted = started;
			return idle;
		};
		await expect.poll(quiet, { intervals: [250] }).toBe(true);
	};
}

test('signing out redraws a living person as a placeholder', async ({ page }) => {
	const personURL = `${accounts.baseURL}/persons/${personId}`;
	const main = page.getByRole('main');
	const heading = main.getByRole('heading', { level: 1 });

	const requestsOver = trackRequests(page);

	await page.goto(personURL);
	await page.getByRole('button', { name: 'Sign in' }).click();
	await signIn(page, accounts.username, accounts.password);

	await expect(heading).toHaveText(`${GIVEN_NAME} ${SURNAME}`);
	await expect(main.getByRole('img', { name: 'Living person' })).toBeVisible();
	// Let the owner's own requests finish, so none is counted as the visitor's.
	await requestsOver();

	// Lost on a reload, so it proves the page redrew in place.
	await page.evaluate(() => document.documentElement.setAttribute('data-e2e-same-document', ''));

	await page.getByRole('button', { name: `Account: ${accounts.username}` }).click();
	const responses: Response[] = [];
	page.on('response', (r) => responses.push(r));
	await page.getByRole('menuitem', { name: 'Sign out' }).click();

	await expect(heading).toHaveText('Living');
	await expect(main.getByRole('img', { name: 'Details hidden' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
	await requestsOver();

	expect(page.url()).toBe(personURL);
	await expect(page.locator('html')).toHaveAttribute('data-e2e-same-document');
	await expect(page.locator('body')).not.toContainText(REAL_NAME);
	await expect(page).not.toHaveTitle(REAL_NAME);

	// The visitor's own read of the person is among them, so the check is not empty.
	expect(responses.map((r) => r.url())).toContain(`${accounts.baseURL}/api/v1/persons/${personId}`);
	for (const response of responses) {
		// A 204, as sign-out answers, has no body to read.
		if (response.status() === 204) continue;
		expect(await response.text(), response.url()).not.toMatch(REAL_NAME);
	}
});
