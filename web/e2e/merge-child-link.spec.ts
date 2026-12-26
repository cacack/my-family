/**
 * Two children of one family merged into one (#2283): the merge page says which
 * child link values were dropped and waits for the reader, and the survivor's
 * page shows the kept one.
 */
import { expect, test, type APIRequestContext } from '@playwright/test';
import { API_BASE } from './seed';

async function post<T>(request: APIRequestContext, path: string, data: unknown): Promise<T> {
	const response = await request.post(`${API_BASE}${path}`, { data });
	expect(response.status(), `POST ${path}: ${await response.text()}`).toBe(201);
	return (await response.json()) as T;
}

test('merging two children of a family reports the dropped relationship', async ({
	page,
	request
}) => {
	const surname = `Childlink${Date.now()}`;
	const person = (given_name: string) =>
		post<{ id: string }>(request, '/persons', { given_name, surname });
	const father = await person('Paul');
	const survivor = await person('John');
	const merged = await person('Johnny');
	const family = await post<{ id: string }>(request, '/families', { partner1_id: father.id });
	await post(request, `/families/${family.id}/children`, {
		person_id: survivor.id,
		relationship_type: 'adopted'
	});
	await post(request, `/families/${family.id}/children`, {
		person_id: merged.id,
		relationship_type: 'foster'
	});

	await page.goto(`/quality/merge/${survivor.id}/${merged.id}`);
	await page.getByRole('button', { name: 'Merge persons' }).click();

	const dropped = page.getByRole('region', { name: 'Values not kept' });
	await expect(dropped).toContainText(`the merged person's (family of Paul ${surname})`);
	await expect(dropped).toContainText(/Dropped:\s*foster\s*Kept:\s*adopted/);
	await expect(page.getByText(/Redirecting to/)).toHaveCount(0);

	await expect(dropped.getByRole('heading', { name: 'Values not kept' })).toBeFocused();
	const onward = page.getByRole('link', { name: `Go to John ${surname}` });
	expect((await onward.boundingBox())!.height).toBeGreaterThanOrEqual(24);

	await onward.click();
	await expect(page).toHaveURL(new RegExp(`/persons/${survivor.id}$`));
	await expect(page.getByText('adopted', { exact: true })).toBeVisible();
});
