import { describe, it, expect, vi } from 'vitest';
import { render, waitFor } from '@testing-library/svelte';
import RelationshipCalculator from './RelationshipCalculator.svelte';
import type * as apiModule from '#lib/api/client.js';

const { getRelationship } = vi.hoisted(() => ({ getRelationship: vi.fn() }));

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: { getRelationship, getMediaThumbnailUrl: (id: string) => `/media/${id}/thumbnail` }
	};
});

const ann = { id: 'ann-id', given_name: 'Ann', surname: 'Smith', gender: 'female' as const, version: 1 };
const john = { id: 'john-id', given_name: 'John', surname: 'Smith', gender: 'male' as const, version: 1 };

describe('RelationshipCalculator', () => {
	it('shows the profile photo of each end of the path, and a silhouette when there is none (#2277)', async () => {
		const personA = { ...ann, profile_photo_id: 'photo-1' };
		getRelationship.mockResolvedValue({
			personA,
			personB: john,
			isRelated: true,
			summary: 'parent',
			paths: [
				{
					name: 'parent',
					pathFromA: [{ id: ann.id, name: 'Ann Smith' }],
					pathFromB: [
						{ id: john.id, name: 'John Smith' },
						{ id: ann.id, name: 'Ann Smith' }
					],
					commonAncestorId: ann.id,
					generationDistanceA: 0,
					generationDistanceB: 1
				}
			]
		});
		const { container } = render(RelationshipCalculator, { initialPersonA: ann, initialPersonB: john });

		await waitFor(() => expect(container.querySelectorAll('.person-node')).toHaveLength(2));
		const node = (gender: string) => container.querySelector(`.person-node[data-gender="${gender}"]`)!;
		expect(node('female').querySelector('img')?.getAttribute('src')).toBe('/media/photo-1/thumbnail');
		expect(node('male').querySelector('img')).toBeNull();
		expect(node('male').querySelector('.avatar svg')).not.toBeNull();
	});
});
