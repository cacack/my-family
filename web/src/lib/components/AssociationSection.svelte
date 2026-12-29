<script lang="ts">
	/**
	 * The associations (GEDCOM ASSO) of a person or a family (#1981): for a
	 * family, its own (#2330) and those under its events, such as a marriage's
	 * witnesses; for a person, those it has and those naming it as associate, on
	 * or under the events of its own record, another person's or a family's. Each
	 * row names the other party, the role and its phrase, and the event the
	 * association is under, if any.
	 * An associate with no person record is named by the phrase, unlinked (#2121).
	 * Read-only; the section is left out when there are none.
	 */
	import { api, formatFamilyName, type Association } from '#lib/api/client.js';
	import InfoSection from './InfoSection.svelte';
	import ActionError from './ActionError.svelte';
	import { formatFactTypeShort } from '#lib/utils/evidence.js';

	interface Props {
		ownerType: 'person' | 'family';
		ownerId: string;
	}

	let { ownerType, ownerId }: Props = $props();

	let associations: Association[] = $state([]);
	let loadFailed = $state(false);
	/** The names of the families a person's associations are under, by id. */
	let familyNames: Record<string, string> = $state({});

	/** Counts reads, so an older read never overwrites a newer one. */
	let loadRequest = 0;

	async function load() {
		const request = ++loadRequest;
		loadFailed = false;
		try {
			const items =
				ownerType === 'family' ? await api.getFamilyAssociations(ownerId) : await api.getPersonAssociations(ownerId);
			const names = ownerType === 'person' ? await loadFamilyNames(items) : {};
			if (request !== loadRequest) return;
			associations = items;
			familyNames = names;
		} catch (e) {
			if (request !== loadRequest) return;
			console.error('Failed to load associations:', e);
			loadFailed = true;
		}
	}

	/** The partners' names of each family that owns one of items. */
	async function loadFamilyNames(items: Association[]): Promise<Record<string, string>> {
		const ids = [...new Set(items.flatMap((a) => (a.family_id ? [a.family_id] : [])))];
		const names: Record<string, string> = {};
		await Promise.all(
			ids.map(async (id) => {
				try {
					names[id] = formatFamilyName(await api.getFamily(id));
				} catch {
					names[id] = 'Family';
				}
			})
		);
		return names;
	}

	/** The party a row names: the associate, or for one naming this person as associate, its owner. */
	function otherParty(a: Association): { name: string; href?: string } {
		if (ownerType === 'person' && a.associate_id === ownerId && a.person_id !== ownerId) {
			if (a.family_id) {
				return { name: familyNames[a.family_id] ?? 'Family', href: `/families/${a.family_id}` };
			}
			return { name: a.person_name || 'Unknown', href: `/persons/${a.person_id}` };
		}
		if (!a.associate_id) return { name: a.phrase || 'Unknown' };
		return { name: a.associate_name || 'Unknown', href: `/persons/${a.associate_id}` };
	}

	/** GEDCOM 7.0 role codes an import stores as they are, in words (#2330). */
	const ROLE_NAMES: Record<string, string> = {
		chil: 'Child',
		fath: 'Father',
		husb: 'Husband',
		moth: 'Mother',
		nghbr: 'Neighbor',
		spou: 'Spouse'
	};

	/** How the row reads its role: "Witness", or "Witness of" when this person is the associate. */
	function roleLabel(a: Association): string {
		const role = ROLE_NAMES[a.role.toLowerCase()] ?? a.role.charAt(0).toUpperCase() + a.role.slice(1);
		const isAssociate = ownerType === 'person' && a.associate_id === ownerId && a.person_id !== ownerId;
		return isAssociate ? `${role} of` : role;
	}

	$effect(() => {
		if (ownerId) load();
		return () => {
			loadRequest++;
		};
	});
</script>

{#if loadFailed}
	<InfoSection title="Associations">
		<ActionError message="Failed to load associations. Please try again." action={{ label: 'Retry', onclick: load }} />
	</InfoSection>
{:else if associations.length > 0}
	<InfoSection title="Associations">
		<ul class="association-list">
			{#each associations as a (a.id)}
				{@const other = otherParty(a)}
				<li class="association-item">
					<span class="association-role">{roleLabel(a)}</span>
					{#if other.href}
						<a href={other.href}>{other.name}</a>
					{:else}
						<span>{other.name}</span>
					{/if}
					{#if a.fact_type}
						<span class="association-event">{formatFactTypeShort(a.fact_type)}</span>
					{/if}
					{#if a.phrase && a.associate_id}
						<span class="association-phrase">{a.phrase}</span>
					{/if}
				</li>
			{/each}
		</ul>
	</InfoSection>
{/if}

<style>
	.association-list {
		list-style: none;
		padding: 0;
		margin: 0;
	}

	.association-item {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem 0.75rem;
		align-items: baseline;
		padding: 0.5rem 0;
		border-top: 1px solid #f1f5f9;
	}

	.association-item:first-child {
		border-top: none;
		padding-top: 0;
	}

	.association-item > * {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.association-role {
		font-weight: 500;
	}

	/* Tells a linked name from the plain name of an associate with no record. */
	.association-item a {
		color: var(--color-link);
	}

	.association-event,
	.association-phrase {
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}
</style>
