import { redirect } from '@sveltejs/kit';
import { api } from '#lib/api/client.js';

/** The charts that can start from the home person (#1034). */
export type HomeChart = 'tree' | 'pedigree' | 'descendancy' | 'ahnentafel';

/**
 * The load for a chart route without a person: it starts from the home person
 * when one is set. Otherwise the route renders and explains how to pick one, or
 * offers a retry when the setting could not be read (`loadFailed`).
 */
export async function loadHomeChart(chart: HomeChart): Promise<{ loadFailed: boolean }> {
	let personId: string | undefined;
	try {
		personId = (await api.getHomePerson()).person?.id;
	} catch {
		return { loadFailed: true };
	}
	if (personId) redirect(307, `/${chart}/${encodeURIComponent(personId)}`);
	return { loadFailed: false };
}

/**
 * The load for `/tree` without a person id: starts from the home person when
 * one is set, and otherwise starts from the earliest-born person at the top of
 * the tree so the map opens ready to explore without forcing a setup step first.
 */
export async function loadTreeEntry(): Promise<Record<string, never>> {
	let personId: string | undefined;
	try {
		personId = (await api.getHomePerson()).person?.id;
	} catch {
		// Fall through to the top-of-tree lookup below.
	}
	if (!personId) {
		try {
			const list = await api.listPersons({ limit: 1, sort: 'birth_date', order: 'asc' });
			personId = list.items[0]?.id;
		} catch {
			return {};
		}
	}
	if (personId) redirect(307, `/tree/${encodeURIComponent(personId)}`);
	return {};
}
