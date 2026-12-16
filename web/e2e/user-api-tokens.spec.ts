/**
 * An owner revokes another user's API token (#1681): a token the user creates
 * on their Account page shows on the owner's Users page, and the owner's
 * revoke there ends it, as the user's Account page and a script see. Needs
 * sign-in, so it runs against an accounts-mode server (accounts-server.ts).
 */
import { expect, request as apiRequest, test, type APIRequestContext } from '@playwright/test';
import { newPassword, startAccountsServer, type AccountsServer } from './accounts-server';

let accounts: AccountsServer;
let grace: APIRequestContext;

test.beforeAll(async () => {
	accounts = await startAccountsServer();
	const invite = await accounts.owner.post('/api/v1/invites', {
		data: { role: 'editor' }
	});
	expect(invite.status()).toBe(201);
	grace = await apiRequest.newContext({ baseURL: accounts.baseURL });
	const accepted = await grace.post('/api/v1/auth/invites/accept', {
		data: {
			token: (await invite.json()).token,
			username: 'grace',
			display_name: 'Grace',
			password: newPassword()
		}
	});
	expect(accepted.status()).toBe(201);
});

test.afterAll(async () => {
	await grace?.dispose();
	await accounts?.stop();
});

test("an owner revokes a user's API token from the Users page", async ({ browser }) => {
	const graceContext = await browser.newContext({
		baseURL: accounts.baseURL,
		storageState: await grace.storageState()
	});
	const gracePage = await graceContext.newPage();
	await gracePage.goto('/account');
	await gracePage.getByLabel('Token name').fill('Nightly backup');
	await gracePage.getByRole('button', { name: 'Create token' }).click();
	const secret = await gracePage.getByLabel('New token: Nightly backup').inputValue();
	expect(secret).toMatch(/^mf_/);

	const ownerContext = await browser.newContext({
		baseURL: accounts.baseURL,
		storageState: await accounts.owner.storageState()
	});
	const ownerPage = await ownerContext.newPage();
	await ownerPage.goto('/users');
	const graceRow = ownerPage.getByTestId('user-row').filter({ hasText: 'Grace' });
	await expect(graceRow.getByTestId('user-api-token')).toContainText('Nightly backup');
	await expect(graceRow).not.toContainText(secret);
	await graceRow.getByRole('button', { name: 'Revoke API token Nightly backup of Grace' }).click();
	await expect(graceRow).toContainText('No API tokens.');

	// Gone on the server: after a reload, on Grace's own page, and for a script.
	await ownerPage.reload();
	await expect(ownerPage.getByTestId('user-row').filter({ hasText: 'Grace' })).toContainText('No API tokens.');
	await gracePage.reload();
	await expect(gracePage.getByText('You have no API tokens.')).toBeVisible();
	const script = await apiRequest.newContext({ baseURL: accounts.baseURL });
	expect(
		(
			await script.get('/api/v1/persons', {
				headers: { Authorization: `Bearer ${secret}` }
			})
		).status()
	).toBe(401);
	await script.dispose();

	await graceContext.close();
	await ownerContext.close();
});
