import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import AssociationSection from './AssociationSection.svelte';
import source from './AssociationSection.svelte?raw';
import * as apiModule from '#lib/api/client.js';
import type { Association } from '#lib/api/client.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPersonAssociations: vi.fn(),
			getFamilyAssociations: vi.fn(),
			getFamily: vi.fn()
		}
	};
});

const api = vi.mocked(apiModule.api);

// The #1981 repro: Paul witnessed the marriage of John's family.
const marriageWitness: Association = {
	id: 'a1',
	family_id: 'f1',
	fact_type: 'family_marriage',
	fact_id: 'f1',
	associate_id: 'paul',
	associate_name: 'Paul Witness',
	role: 'witness',
	phrase: 'The officiant',
	version: 1
};
// John's godfather at his baptism.
const baptismGodparent: Association = {
	id: 'a2',
	person_id: 'john',
	person_name: 'John Example',
	fact_type: 'person_baptism',
	fact_id: 'e1',
	associate_id: 'paul',
	associate_name: 'Paul Witness',
	role: 'godparent',
	version: 1
};

function rows() {
	return within(screen.getByRole('list')).getAllByRole('listitem');
}

describe('AssociationSection', () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("lists a family's associations with the associate, role, phrase and event (#1981)", async () => {
		api.getFamilyAssociations.mockResolvedValue([marriageWitness]);
		render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		await waitFor(() => expect(screen.getByRole('heading', { name: 'Associations' })).toBeDefined());
		const [row] = rows();
		expect(row.textContent).toContain('Witness');
		expect(row.textContent).toContain('Marriage');
		expect(row.textContent).toContain('The officiant');
		const link = within(row).getByRole('link', { name: 'Paul Witness' });
		expect(link.getAttribute('href')).toBe('/persons/paul');
		expect(api.getFamilyAssociations).toHaveBeenCalledWith('f1');
	});

	it('shows no event for an association of the family itself (#2330)', async () => {
		const own: Association = { ...marriageWitness, fact_type: undefined, fact_id: undefined };
		api.getFamilyAssociations.mockResolvedValue([own]);
		const { container } = render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		await waitFor(() => expect(screen.getByRole('link', { name: 'Paul Witness' })).toBeDefined());
		expect(rows()[0].textContent).toContain('Witness');
		expect(rows()[0].textContent).toContain('The officiant');
		expect(container.querySelector('.association-event')).toBeNull();
	});

	it('shows a GEDCOM role code in words (#2330)', async () => {
		api.getFamilyAssociations.mockResolvedValue([{ ...marriageWitness, role: 'nghbr' }]);
		render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		await waitFor(() => expect(screen.getByText('Neighbor')).toBeDefined());
	});

	it("shows the associate's page the family and the person it is associated with (#1981)", async () => {
		api.getPersonAssociations.mockResolvedValue([marriageWitness, baptismGodparent]);
		api.getFamily.mockResolvedValue({
			id: 'f1',
			version: 1,
			partner1: { id: 'john', given_name: 'John', surname: 'Example' }
		} as apiModule.FamilyDetail);
		render(AssociationSection, { ownerType: 'person', ownerId: 'paul' });

		// The family is named after its partner, so both rows link "John Example".
		await waitFor(() => expect(screen.getAllByRole('link', { name: 'John Example' })).toHaveLength(2));
		const [family, person] = rows();
		expect(family.textContent).toContain('Witness of');
		expect(family.textContent).toContain('Marriage');
		expect(within(family).getByRole('link').getAttribute('href')).toBe('/families/f1');
		expect(person.textContent).toContain('Godparent of');
		expect(person.textContent).toContain('Baptism');
		expect(within(person).getByRole('link').getAttribute('href')).toBe('/persons/john');
	});

	it("names the associate on the owner's page", async () => {
		api.getPersonAssociations.mockResolvedValue([baptismGodparent]);
		render(AssociationSection, { ownerType: 'person', ownerId: 'john' });

		await waitFor(() => expect(screen.getByRole('link', { name: 'Paul Witness' })).toBeDefined());
		expect(rows()[0].textContent).not.toContain('Godparent of');
		expect(api.getFamily).not.toHaveBeenCalled();
	});

	it.each([
		['the phrase', 'Jane Example', 'Jane Example'],
		['"Unknown" when there is no phrase', undefined, 'Unknown']
	])('names an associate with no record by %s, unlinked (#2121)', async (_, phrase, name) => {
		const officiant: Association = { id: 'a3', family_id: 'f1', fact_type: 'family_marriage', role: 'officiator', phrase, version: 1 };
		api.getFamilyAssociations.mockResolvedValue([officiant]);
		render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		await waitFor(() => expect(screen.getAllByText(name)).toHaveLength(1));
		expect(rows()[0].textContent).toContain('Officiator');
		expect(within(rows()[0]).queryByRole('link')).toBeNull();
	});

	it('colors a linked name, so it differs from an unlinked one (#2121)', () => {
		expect(source).toMatch(/\.association-item a \{\s*color: var\(--color-link\);/);
	});

	it('leaves the section out when there are none', async () => {
		api.getFamilyAssociations.mockResolvedValue([]);
		render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		await waitFor(() => expect(api.getFamilyAssociations).toHaveBeenCalled());
		expect(screen.queryByRole('heading', { name: 'Associations' })).toBeNull();
	});

	it('offers a retry when the load fails', async () => {
		vi.spyOn(console, 'error').mockImplementation(() => {});
		api.getFamilyAssociations.mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce([marriageWitness]);
		render(AssociationSection, { ownerType: 'family', ownerId: 'f1' });

		const retry = await screen.findByRole('button', { name: 'Retry' });
		retry.click();
		await waitFor(() => expect(screen.getByRole('link', { name: 'Paul Witness' })).toBeDefined());
	});
});
