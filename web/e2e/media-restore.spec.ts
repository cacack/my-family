/**
 * Restoring a media item that merging two people dropped (#2081): the change
 * log lists its versions, a restore brings it back to the person kept, and the
 * log shows it. Once no copy of it is left, the log says it cannot be restored.
 *
 * The fixture is this spec's own, so nothing another spec does can change it.
 */
import { expect, test, type APIRequestContext, type APIResponse, type Page } from '@playwright/test';
import { API_BASE } from './seed';

interface Row {
	id: string;
	version: number;
}

async function row(response: APIResponse): Promise<Row> {
	expect(response.ok(), await response.text()).toBe(true);
	return (await response.json()) as Row;
}

/** Uploads an item to one person, links it to another and merges them, which drops the linked copy. */
async function dropByMerge(request: APIRequestContext, title: string) {
	const create = async (given_name: string) =>
		row(await request.post(`${API_BASE}/persons`, { data: { given_name, surname: title } }));
	const kept = await create('Kept');
	const merged = await create('Merged');
	const item = await row(
		await request.post(`${API_BASE}/persons/${kept.id}/media`, {
			multipart: {
				title,
				file: { name: 'page.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4\n%%EOF\n') }
			}
		})
	);
	const copy = await row(
		await request.post(`${API_BASE}/media/${item.id}/links`, { data: { entity_type: 'person', entity_id: merged.id } })
	);
	const version = async (id: string) => (await row(await request.get(`${API_BASE}/persons/${id}`))).version;
	const merge = await request.post(`${API_BASE}/persons/merge`, {
		data: {
			survivor_id: kept.id,
			merged_id: merged.id,
			survivor_version: await version(kept.id),
			merged_version: await version(merged.id)
		}
	});
	expect(merge.ok(), await merge.text()).toBe(true);
	expect((await request.get(`${API_BASE}/media/${copy.id}`)).status()).toBe(404);
	return { kept, item, copy };
}

/** The log's entries for deletes of title's items, oldest first, read on to the first of them. */
async function deletedEntries(page: Page, title: string) {
	await page.goto('/history?type=media');
	const entries = page.locator('.timeline-entry').filter({ hasText: title }).filter({ hasText: 'deleted' });
	const more = page.getByRole('button', { name: 'Load more' });
	await expect(async () => {
		if ((await entries.count()) === 0) await more.click({ timeout: 1000 });
		await expect(entries.first()).toBeVisible({ timeout: 1000 });
	}).toPass();
	return entries;
}

test('a media item dropped by a person merge is restored from the change log', async ({ page, request }) => {
	const title = `Directory${Date.now()}`;
	const { kept, copy } = await dropByMerge(request, title);

	const dropped = (await deletedEntries(page, title)).first();
	await dropped.getByRole('button', { name: `Restore points for ${title}` }).click();
	await dropped.getByRole('button', { name: 'Restore to this version' }).click();
	const dialog = page.getByRole('alertdialog');
	// An invalid color, such as hsl() around a token, drops the declaration.
	await expect(dialog.locator('.detail-card')).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
	await dialog.getByRole('button', { name: 'Confirm Rollback' }).click();

	await expect(dropped.getByText('Media rolled back successfully')).toBeVisible();
	await expect(dropped.getByRole('button', { name: `Restore points for ${title}` })).toBeFocused();
	// The restore's entry is the log's last, which may be on a further page.
	const restoredEntry = page.locator('.timeline-entry').filter({ hasText: title }).filter({ hasText: 'restored' });
	const more = page.getByRole('button', { name: 'Load more' });
	await expect(async () => {
		if (await more.isVisible()) await more.click({ timeout: 1000 });
		await expect(restoredEntry).toHaveCount(1, { timeout: 1000 });
	}).toPass();

	const restored = await request.get(`${API_BASE}/media/${copy.id}`);
	expect(((await row(restored)) as Row & { entity_id: string }).entity_id).toBe(kept.id);
	await page.goto(`/persons/${kept.id}`);
	await expect(page.getByRole('button', { name: `View ${title}` })).toHaveCount(2);
});

test('the change log says when a dropped media item cannot be restored', async ({ page, request }) => {
	const title = `Lost${Date.now()}`;
	const { item, copy } = await dropByMerge(request, title);
	const { version } = await row(await request.get(`${API_BASE}/media/${item.id}`));
	expect((await request.delete(`${API_BASE}/media/${item.id}?version=${version}`)).status()).toBe(204);
	expect((await request.get(`${API_BASE}/media/${copy.id}`)).status()).toBe(404);

	// Oldest first: the merge's drop, then the delete by hand.
	const dropped = (await deletedEntries(page, title)).first();
	await dropped.getByRole('button', { name: `Restore points for ${title}` }).click();
	await expect(dropped.getByText('This media item cannot be restored.')).toBeVisible();
	await expect(dropped.getByRole('button', { name: 'Restore to this version' })).toHaveCount(0);
});
