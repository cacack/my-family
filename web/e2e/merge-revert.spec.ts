/**
 * Reverting a merge (#1614): merge a branch that edited two people, edit one of
 * them again on the mainline, then revert the merge from the branch's page. The
 * later edit needs a decision, the other record goes back to its earlier value,
 * and the branch reads as reverted on its page and in the list.
 *
 * The fixture is this spec's own, so nothing another spec does can change it.
 */
import { expect, test, type APIRequestContext } from '@playwright/test';
import { recordSection } from './person-page';
import { API_BASE } from './seed';

interface Person {
	id: string;
	version: number;
}

async function post<T>(request: APIRequestContext, path: string, data: unknown): Promise<T> {
	const response = await request.post(`${API_BASE}${path}`, { data });
	expect(response.status(), await response.text()).toBe(201);
	return (await response.json()) as T;
}

/** Sets fields of a person, on the branch when one is given. */
async function setFields(request: APIRequestContext, id: string, fields: Record<string, string>, branch?: string) {
	const scope = branch ? `?branch=${branch}` : '';
	const read = await request.get(`${API_BASE}/persons/${id}${scope}`);
	expect(read.status(), await read.text()).toBe(200);
	const { version } = (await read.json()) as Person;
	const response = await request.put(`${API_BASE}/persons/${id}${scope}`, {
		data: { ...fields, version }
	});
	expect(response.status(), await response.text()).toBe(200);
}

const setBirthPlace = (request: APIRequestContext, id: string, place: string, branch?: string) =>
	setFields(request, id, { birth_place: place }, branch);

test('a merge is reverted from its page, with a decision for the record edited since', async ({
	page,
	request
}) => {
	const stamp = Date.now();
	const undone = await post<Person>(request, '/persons', {
		given_name: 'Ada',
		surname: `Undone${stamp}`,
		birth_place: `Earlier Town ${stamp}`
	});
	const kept = await post<Person>(request, '/persons', {
		given_name: 'Grace',
		surname: `Kept${stamp}`,
		birth_place: `First Town ${stamp}`
	});
	const branchName = `E2E Revert ${stamp}`;
	const branch = await post<{ id: string }>(request, '/branches', { name: branchName });
	await setBirthPlace(request, undone.id, `Branch Town ${stamp}`, branch.id);
	await setBirthPlace(request, kept.id, `Second Town ${stamp}`, branch.id);

	// --- Merge it, and see the branch's value on the mainline ----------------
	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Review & merge' }).click();
	const dialog = page.getByRole('alertdialog');
	await dialog.getByRole('button', { name: 'Merge branch' }).click();
	await expect(dialog.getByText(`Merged ${branchName} into the mainline`)).toBeVisible();
	await page.goto(`/persons/${undone.id}`);
	await expect(recordSection(page, 'Birth').getByText(`Branch Town ${stamp}`)).toBeVisible();

	// --- One record moves on ---------------------------------------------------
	await setBirthPlace(request, kept.id, `Third Town ${stamp}`);

	// --- Revert ------------------------------------------------------------------
	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Revert merge' }).click();
	await expect(dialog.getByText(`Revert the merge of ${branchName}?`)).toBeVisible();
	await expect(dialog.getByText(/changes up to 2 records on the mainline/)).toBeVisible();
	await expect(dialog.getByRole('link', { name: /See what this merge changed/ })).toHaveAttribute(
		'href',
		/\/snapshots\/compare\?from=.+&to=current&until=\d+/
	);
	const confirm = dialog.getByRole('button', { name: 'Revert merge' });
	await expect(confirm).toBeDisabled();
	const row = dialog.getByRole('row').filter({ hasText: `Third Town ${stamp}` });
	await expect(row.getByRole('cell')).toHaveText([`First Town ${stamp}`, `Third Town ${stamp}`]);
	await dialog.getByRole('radio', { name: /Keep it as it is now/ }).click();
	await dialog.getByLabel('Reason (optional)').fill('The register was misread');
	await confirm.click();

	// --- The page shows it, now and when loaded again ---------------------------
	await expect(dialog).toHaveCount(0);
	await expect(page.getByTestId('reverted-at')).toBeFocused();
	await expect(page.getByRole('button', { name: 'Revert merge' })).toHaveCount(0);
	await expect(page.getByTestId('merge-record').getByText('The register was misread')).toBeVisible();
	await page.reload();
	await expect(page.getByTestId('reverted-at')).toContainText('The merge was reverted');
	await expect(page.getByRole('button', { name: 'Revert merge' })).toHaveCount(0);

	// --- The edited record is back at its earlier value; the kept one is not ---
	await page.goto(`/persons/${undone.id}`);
	await expect(recordSection(page, 'Birth').getByText(`Earlier Town ${stamp}`)).toBeVisible();
	await page.goto(`/persons/${kept.id}`);
	await expect(recordSection(page, 'Birth').getByText(`Third Town ${stamp}`)).toBeVisible();

	await page.goto('/branches');
	const card = page.locator('.branch-card').filter({ hasText: branchName });
	await expect(card.getByText('Merge reverted').first()).toBeVisible();
});

test('a record edited while the dialog is open is shown and decided again', async ({ page, request }) => {
	const stamp = Date.now();
	const person = await post<Person>(request, '/persons', {
		given_name: 'Ada',
		surname: `Again${stamp}`,
		birth_place: `First Town ${stamp}`
	});
	const branch = await post<{ id: string }>(request, '/branches', { name: `E2E Again ${stamp}` });
	await setBirthPlace(request, person.id, `Second Town ${stamp}`, branch.id);
	const merged = await request.post(`${API_BASE}/branches/${branch.id}/merge`, { data: {} });
	expect(merged.status(), await merged.text()).toBe(200);
	await setBirthPlace(request, person.id, `Third Town ${stamp}`);

	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Revert merge' }).click();
	const dialog = page.getByRole('alertdialog');
	const undo = dialog.getByRole('radio', { name: /Undo the merge's change/ });
	const confirm = dialog.getByRole('button', { name: 'Revert merge' });
	await undo.click();
	await setBirthPlace(request, person.id, `Fourth Town ${stamp}`);
	await confirm.click();

	await expect(dialog.getByText(/Some records changed while you were deciding/)).toBeVisible();
	await expect(dialog.getByRole('cell', { name: `Fourth Town ${stamp}` })).toBeVisible();
	await expect(undo).not.toBeChecked();
	await expect(confirm).toBeDisabled();
	await undo.click();
	await confirm.click();
	await expect(page.getByTestId('reverted-at')).toBeVisible();
	await page.goto(`/persons/${person.id}`);
	await expect(recordSection(page, 'Birth').getByText(`First Town ${stamp}`)).toBeVisible();
});

test('a person since linked to a family can be kept while the rest is reverted', async ({ page, request }) => {
	const stamp = Date.now();
	const branch = await post<{ id: string }>(request, '/branches', { name: `E2E Linked ${stamp}` });
	const onBranch = `/persons?branch=${branch.id}`;
	const linked = await post<Person>(request, onBranch, { given_name: 'Ada', surname: `Linked${stamp}` });
	const loose = await post<Person>(request, onBranch, { given_name: 'Grace', surname: `Loose${stamp}` });
	const merged = await request.post(`${API_BASE}/branches/${branch.id}/merge`, { data: {} });
	expect(merged.status(), await merged.text()).toBe(200);
	const parent = await post<Person>(request, '/persons', { given_name: 'Mary', surname: `Parent${stamp}` });
	const family = await post<{ id: string }>(request, '/families', { partner1_id: parent.id });
	await post(request, `/families/${family.id}/children`, { person_id: linked.id });

	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Revert merge' }).click();
	const dialog = page.getByRole('alertdialog');
	const confirm = dialog.getByRole('button', { name: 'Revert merge' });
	await expect(dialog.getByRole('alert')).toContainText(`Linked${stamp}`);
	await expect(confirm).toHaveCount(0);
	await dialog
		.getByRole('group', { name: new RegExp(`Linked${stamp}`) })
		.getByRole('checkbox', { name: /Keep it as it is now/ })
		.click();
	await confirm.click();
	await expect(page.getByTestId('reverted-at')).toBeVisible();

	// The linked one is still the family's child; the other is gone.
	await page.goto(`/families/${family.id}`);
	await expect(page.getByRole('link', { name: new RegExp(`Linked${stamp}`) }).first()).toBeVisible();
	expect((await request.get(`${API_BASE}/persons/${linked.id}`)).status()).toBe(200);
	expect((await request.get(`${API_BASE}/persons/${loose.id}`)).status()).toBe(404);
});

test('a kept person keeps the life event ticked with them, and loses the other', async ({ page, request }) => {
	const stamp = Date.now();
	const branch = await post<{ id: string }>(request, '/branches', { name: `E2E Census ${stamp}` });
	const onBranch = `?branch=${branch.id}`;
	const linked = await post<Person>(request, `/persons${onBranch}`, { given_name: 'Ada', surname: `Census${stamp}` });
	const loose = await post<Person>(request, `/persons${onBranch}`, { given_name: 'Grace', surname: `Loose${stamp}` });
	for (const [date, place] of [
		['1881', 'Norwich'],
		['1891', 'Ipswich']
	]) {
		await post(request, `/persons/${linked.id}/life-events${onBranch}`, { fact_type: 'person_census', date, place });
	}
	const merged = await request.post(`${API_BASE}/branches/${branch.id}/merge`, { data: {} });
	expect(merged.status(), await merged.text()).toBe(200);
	const parent = await post<Person>(request, '/persons', { given_name: 'Mary', surname: `Parent${stamp}` });
	const family = await post<{ id: string }>(request, '/families', { partner1_id: parent.id });
	await post(request, `/families/${family.id}/children`, { person_id: linked.id });

	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Revert merge' }).click();
	const dialog = page.getByRole('alertdialog');
	await dialog.getByRole('checkbox', { name: /Keep it as it is now/ }).click();
	const added = dialog.getByRole('group', { name: /The merge also added these/ });
	await expect(added.getByRole('checkbox')).toHaveCount(2);
	await added.getByRole('checkbox', { name: /Norwich/ }).click();
	await dialog.getByRole('button', { name: 'Revert merge' }).click();
	await expect(page.getByTestId('reverted-at')).toBeVisible();

	await page.goto(`/persons/${linked.id}`);
	await expect(page.getByText('Norwich').first()).toBeVisible();
	const left = await request.get(`${API_BASE}/persons/${linked.id}/life-events`);
	expect(left.status()).toBe(200);
	const text = await left.text();
	expect(text).toContain('Norwich');
	expect(text).not.toContain('Ipswich');
	expect((await request.get(`${API_BASE}/persons/${loose.id}`)).status()).toBe(404);
});

test('a long value leaves the other columns of a conflict readable', async ({ page, request }) => {
	const stamp = Date.now();
	const person = await post<Person>(request, '/persons', {
		given_name: 'Mary',
		surname: `Long${stamp}`,
		birth_place: 'First Town'
	});
	const branch = await post<{ id: string }>(request, '/branches', { name: `E2E Long ${stamp}` });
	await setBirthPlace(request, person.id, 'Second Town', branch.id);
	const merged = await request.post(`${API_BASE}/branches/${branch.id}/merge`, { data: {} });
	expect(merged.status(), await merged.text()).toBe(200);
	await setBirthPlace(request, person.id, 'A very long place name, '.repeat(18));

	await page.goto(`/branches/${branch.id}`);
	await page.getByRole('button', { name: 'Revert merge' }).click();
	const dialog = page.getByRole('alertdialog');
	for (const name of ['Field', 'Before the merge']) {
		const box = await dialog.getByRole('columnheader', { name, exact: true }).boundingBox();
		expect(box?.width, name).toBeGreaterThan(80);
	}
});

test('several notes read a blank line apart in a merge conflict and in a revert', async ({ page, request }) => {
	const stamp = Date.now();
	const person = (xref: string, surname: string) =>
		`0 @${xref}@ INDI\n1 NAME Ada /${surname}${stamp}/\n1 NOTE One.\n1 NOTE Two.\n`;
	const gedcom = `0 HEAD\n1 GEDC\n2 VERS 7.0\n${person('I1', 'Contested')}${person('I2', 'Later')}0 TRLR\n`;
	const imported = await request.post(`${API_BASE}/gedcom/import`, {
		multipart: { file: { name: 'notes.ged', mimeType: 'text/plain', buffer: Buffer.from(gedcom) } }
	});
	expect(imported.ok(), await imported.text()).toBe(true);
	const idOf = async (surname: string) => {
		const found = await request.get(`${API_BASE}/search?q=${surname}${stamp}`);
		expect(found.ok(), await found.text()).toBe(true);
		return (await found.json()).items[0].id as string;
	};
	const contested = await idOf('Contested');
	const later = await idOf('Later');
	const branch = await post<{ id: string }>(request, '/branches', { name: `E2E Notes ${stamp}` });
	await setFields(request, contested, { notes: 'From the branch.' }, branch.id);
	await setFields(request, later, { notes: 'From the branch.' }, branch.id);
	await setFields(request, contested, { notes: 'From the mainline.' });

	// innerText, unlike toHaveText, keeps the line breaks as they are shown.
	await page.goto(`/branches/${branch.id}`);
	const values = page.locator('.verdict').getByRole('row').filter({ hasText: 'From the mainline.' }).getByRole('cell');
	await expect(values).toHaveCount(3);
	expect(await values.first().innerText()).toBe('One.\n\nTwo.');

	const merged = await request.post(`${API_BASE}/branches/${branch.id}/merge`, {
		data: { resolutions: [{ stream_id: contested, resolution: 'branch' }] }
	});
	expect(merged.status(), await merged.text()).toBe(200);
	await setFields(request, later, { notes: 'Since the merge.' });
	await page.reload();
	await page.getByRole('button', { name: 'Revert merge' }).click();
	const states = page.getByRole('alertdialog').getByRole('row').filter({ hasText: 'Since the merge.' }).getByRole('cell');
	await expect(states).toHaveCount(2);
	expect(await states.first().innerText()).toBe('One.\n\nTwo.');
});
