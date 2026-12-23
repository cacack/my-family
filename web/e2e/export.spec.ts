/**
 * An editor may export but not import (ADR-007, #2153): the import page sends
 * them to the export page, Browse lists it, and the GEDCOM they download there
 * holds the tree. Needs sign-in, so it runs against an accounts-mode server
 * (accounts-server.ts).
 */
import { readFile } from 'node:fs/promises';
import { expect, request as apiRequest, test, type APIRequestContext } from '@playwright/test';
import { newPassword, startAccountsServer, type AccountsServer } from './accounts-server';

let accounts: AccountsServer;
let editor: APIRequestContext;

test.beforeAll(async () => {
	accounts = await startAccountsServer();
	const person = await accounts.owner.post('/api/v1/persons', {
		data: { given_name: 'Ada', surname: 'Exported' }
	});
	expect(person.status()).toBe(201);
	const invite = await accounts.owner.post('/api/v1/invites', { data: { role: 'editor' } });
	expect(invite.status()).toBe(201);
	editor = await apiRequest.newContext({ baseURL: accounts.baseURL });
	const accepted = await editor.post('/api/v1/auth/invites/accept', {
		data: {
			token: (await invite.json()).token,
			username: 'eddie',
			display_name: 'Eddie',
			password: newPassword()
		}
	});
	expect(accepted.status()).toBe(201);
});

test.afterAll(async () => {
	await editor?.dispose();
	await accounts?.stop();
});

test('an editor is sent from Import to Export and downloads a GEDCOM file', async ({ browser }) => {
	const context = await browser.newContext({
		baseURL: accounts.baseURL,
		storageState: await editor.storageState()
	});
	const page = await context.newPage();
	const nav = page.getByRole('navigation', { name: 'Main navigation' });
	const browse = nav.getByRole('button', { name: 'Browse' });

	await page.goto('/import');
	await expect(page.getByTestId('role-notice')).toContainText('Importing GEDCOM needs the owner role');
	await expect(nav.getByRole('button', { name: 'Admin' })).toHaveCount(0);
	await page.getByRole('main').getByRole('link', { name: 'Export' }).click();
	await expect(page).toHaveURL('/export');
	await expect(browse).toHaveClass(/nav-active/);

	await page.goto('/');
	await browse.click();
	await page.getByRole('menuitem', { name: 'Export' }).click();
	await expect(page.getByRole('heading', { name: 'Export', level: 1 })).toBeVisible();
	const [download] = await Promise.all([
		page.waitForEvent('download'),
		page.getByRole('button', { name: 'Export GEDCOM' }).click()
	]);
	expect(download.suggestedFilename()).toBe('export.ged');
	const gedcom = await readFile(await download.path(), 'utf8');
	expect(gedcom).toMatch(/^\uFEFF?0 HEAD/);
	expect(gedcom).toContain('Ada /Exported/');
	await context.close();
});
