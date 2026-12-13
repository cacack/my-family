<script lang="ts">
	/**
	 * The other owners a media item shows in, and, for an editor on the mainline,
	 * linking it to another person, family or source without uploading it again
	 * (#1868, #2043). The file is stored once; the title, description and private
	 * mark are shared.
	 */
	import {
		api,
		formatPersonName,
		isStaleVersion,
		linkOwnerNames,
		mediaLabel,
		type FamilySummary,
		type Media,
		type MediaLink,
		type SearchResult,
		type Source
	} from '#lib/api/client.js';
	import { can } from '#lib/stores/access.svelte.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import PersonSelector from '#lib/components/PersonSelector.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import { Button } from '#lib/components/ui/button/index.js';

	interface Props {
		media: Media;
		/** Called when a link leaves the page, so the lightbox can close. */
		onNavigate?: () => void;
		/** Called with the item reloaded after a link, which changes its version. */
		onUpdate?: (media: Media) => void;
		/** Called once the item is deleted from every owner, with the IDs of every item deleted. */
		onDeleted?: (media: Media, deletedIds: string[]) => void;
		/** Whether the delete confirmation is open; the lightbox stays on the item meanwhile. */
		confirming?: boolean;
	}

	let { media, onNavigate, onUpdate, onDeleted, confirming = $bindable(false) }: Props = $props();

	type OwnerType = MediaLink['entity_type'];

	const ownerPaths = { person: 'persons', family: 'families', source: 'sources' } as const;

	let links: MediaLink[] = $state([]);
	let error: string | null = $state(null);
	let linking = $state(false);
	// Bumped by each link, to clear the picker for the next one.
	let linkCount = $state(0);
	// Linking is mainline-only: the server refuses a branch scope.
	let canLink = $derived(can('editor') && !activeBranch.id);
	let others = $derived(links.filter((l) => l.media_id !== media.id));
	let linkedPeople = $derived(linkedIds('person'));
	let linkedFamilies = $derived(new Set(linkedIds('family')));
	let linkedSources = $derived(new Set(linkedIds('source')));

	// The kind of owner the control links to; families are found through a member.
	let kind: OwnerType = $state('person');
	let member = $state<SearchResult | null>(null);
	// The picked member's families; null while they load.
	let memberFamilies = $state<FamilySummary[] | null>(null);
	let sourceQuery = $state('');
	// The sources found for the query; null until a search for it returns.
	let sources = $state<Source[] | null>(null);
	let sourceTimer: ReturnType<typeof setTimeout> | null = null;
	// Bumped on each lookup, so a reply for an earlier query or member is dropped.
	let lookup = 0;
	const SOURCE_CHOICES = 8;
	const SOURCE_SEARCH_LIMIT = 20;
	let familyChoices = $derived((memberFamilies ?? []).filter((f) => !linkedFamilies.has(f.id)));
	// Fetched past the shown count, so sources the item already shows in don't crowd out the rest.
	let sourceChoices = $derived((sources ?? []).filter((s) => !linkedSources.has(s.id)).slice(0, SOURCE_CHOICES));

	function linkedIds(type: OwnerType): string[] {
		return links.filter((l) => l.entity_type === type).map((l) => l.entity_id);
	}

	function familyName(family: FamilySummary): string {
		const names = [family.partner1_name, family.partner2_name].filter(Boolean);
		return names.length > 0 ? names.join(' & ') : 'Unnamed family';
	}

	function resetPickers() {
		lookup++;
		if (sourceTimer) clearTimeout(sourceTimer);
		member = null;
		memberFamilies = null;
		sourceQuery = '';
		sources = null;
	}

	async function findFamilies(person: SearchResult | null) {
		const current = ++lookup;
		error = null;
		member = person;
		memberFamilies = null;
		if (!person) return;
		try {
			const detail = await api.getPerson(person.id);
			if (current !== lookup) return;
			const families = [...(detail.families_as_partner ?? [])];
			if (detail.family_as_child) families.push(detail.family_as_child);
			memberFamilies = families;
		} catch (e) {
			if (current === lookup) error = (e as { message?: string }).message || 'Failed to load their families';
		}
	}

	function searchSources(e: Event) {
		sourceQuery = (e.target as HTMLInputElement).value;
		if (sourceTimer) clearTimeout(sourceTimer);
		const current = ++lookup;
		error = null;
		sources = null;
		const query = sourceQuery.trim();
		if (query.length < 2) return;
		sourceTimer = setTimeout(async () => {
			try {
				const result = await api.searchSources(query, SOURCE_SEARCH_LIMIT);
				if (current === lookup) sources = result.sources;
			} catch (e) {
				if (current === lookup) error = (e as { message?: string }).message || 'Failed to search sources';
			}
		}, 300);
	}

	// Bumped on each load, so a reply for an earlier item is dropped.
	let generation = 0;

	async function load(id: string) {
		const current = ++generation;
		try {
			const items = await api.listMediaLinks(id);
			if (current === generation) links = items;
		} catch {
			if (current === generation) links = [];
		}
	}

	async function link(entityType: OwnerType, entityId: string) {
		if (linking) return;
		const id = media.id;
		linking = true;
		error = null;
		try {
			await api.linkMedia(id, { entity_type: entityType, entity_id: entityId });
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to link the item';
			linking = false;
			return;
		}
		linkCount++;
		resetPickers();
		// A link records the group on the item, which changes its version.
		try {
			onUpdate?.(await api.getMedia(id));
		} catch {
			// A later save on the old version reloads it.
		}
		await load(id);
		linking = false;
	}

	/**
	 * Run from the delete dialog; a failure shows in it. A stale version, such
	 * as an edit in another tab or a reload after a link that failed, reloads
	 * the item and its owners and asks again: it never deletes what the reader
	 * has not seen.
	 */
	async function deleteEverywhere() {
		// A copy, so the item reported is the one deleted.
		const target = { ...media };
		const deletedIds = links.map((l) => l.media_id);
		try {
			await api.deleteMedia(target.id, target.version, { everywhere: true });
		} catch (e) {
			if (!isStaleVersion(e)) throw e;
			try {
				onUpdate?.(await api.getMedia(target.id));
			} catch {
				throw e;
			}
			await load(target.id);
			throw new Error('This item was changed elsewhere and has been reloaded. Delete it again to delete it everywhere.');
		}
		onDeleted?.(target, deletedIds);
	}

	$effect(() => {
		error = null;
		// Another item's owners must not show, or be named for deletion, while this one's load.
		links = [];
		resetPickers();
		load(media.id);
	});

	// A pending source search must not run after the lightbox closes.
	$effect(() => () => {
		if (sourceTimer) clearTimeout(sourceTimer);
	});
</script>

{#if others.length > 0 || canLink}
	<section class="media-links" aria-label="Also shown with">
		{#if others.length > 0}
			<p class="links-heading">Also shown with</p>
			<ul class="links-list">
				{#each others as link (link.media_id)}
					<li>
						<a href="/{ownerPaths[link.entity_type]}/{link.entity_id}" onclick={() => onNavigate?.()}
							>{link.name || 'Unnamed'}</a
						>
					</li>
				{/each}
			</ul>
		{/if}
		{#if canLink}
			<div class="link-form">
				<label class="kind-label">
					Link to a
					<select
						bind:value={kind}
						onchange={() => {
							resetPickers();
							error = null;
						}}
						disabled={linking}
					>
						<option value="person">person</option>
						<option value="family">family</option>
						<option value="source">source</option>
					</select>
				</label>
				{#key linkCount}
					{#if kind === 'person'}
						<PersonSelector
							label="Link to another person"
							placeholder="Search for a person..."
							excludeIds={linkedPeople}
							disabled={linking}
							onSelect={(person) => person && link('person', person.id)}
						/>
					{:else if kind === 'family'}
						<PersonSelector
							label="Find the family by a member"
							placeholder="Search for a partner or child..."
							disabled={linking}
							onSelect={findFamilies}
						/>
						{#if member && memberFamilies}
							{#if familyChoices.length > 0}
								<ul class="choices" aria-label="Families of {formatPersonName(member)}">
									{#each familyChoices as family (family.id)}
										<li>
											<button type="button" disabled={linking} onclick={() => link('family', family.id)}
												>{familyName(family)}</button
											>
										</li>
									{/each}
								</ul>
							{:else if memberFamilies.length > 0}
								<p class="choices-empty">
									This item already shows with each family of {formatPersonName(member)}.
								</p>
							{:else}
								<p class="choices-empty">{formatPersonName(member)} is in no family yet.</p>
							{/if}
						{/if}
					{:else}
						<label class="kind-label">
							Link to a source
							<input
								type="search"
								class="source-input"
								placeholder="Search for a source..."
								value={sourceQuery}
								oninput={searchSources}
								disabled={linking}
							/>
						</label>
						{#if sourceChoices.length > 0}
							<ul class="choices" aria-label="Sources to link">
								{#each sourceChoices as source (source.id)}
									<li>
										<button type="button" disabled={linking} onclick={() => link('source', source.id)}
											>{source.title}</button
										>
									</li>
								{/each}
							</ul>
						{:else if sources && sources.length > 0}
							<p class="choices-empty">This item already shows with each source found.</p>
						{:else if sources}
							<p class="choices-empty">No sources found.</p>
						{/if}
					{/if}
				{/key}
			</div>
			{#if error}
				<p class="link-error" role="alert">{error}</p>
			{/if}
			{#if others.length > 0}
				<Button
					variant="outline"
					size="sm"
					class="self-start border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
					onclick={() => (confirming = true)}>Delete everywhere</Button
				>
			{/if}
		{/if}
	</section>
{/if}

<ConfirmDialog
	bind:open={confirming}
	title={`Delete "${mediaLabel(media)}" everywhere?`}
	description={`It will be removed from ${linkOwnerNames(links)}. This cannot be undone.`}
	onconfirm={deleteEverywhere}
/>

<style>
	.media-links {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
		margin-bottom: 1rem;
	}

	.links-heading {
		margin: 0;
		font-size: 0.8125rem;
		color: rgb(255 255 255 / 0.8);
	}

	.links-list {
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.875rem;
	}

	.links-list a {
		color: white;
		text-decoration: underline;
	}

	/* Light, like the tag form, so the person picker reads as it does elsewhere. */
	.link-form {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
		padding: 0.75rem;
		border-radius: 8px;
		background: white;
		color: #0f172a;
	}

	.kind-label {
		font-size: 0.875rem;
		font-weight: 600;
		color: #374151;
	}

	.kind-label select {
		margin-left: 0.25rem;
		padding: 0.125rem 0.25rem;
		border: 1px solid #d1d5db;
		border-radius: 6px;
		font-weight: 400;
	}

	.source-input {
		display: block;
		width: 100%;
		margin-top: 0.5rem;
		padding: 0.75rem;
		border: 1px solid #d1d5db;
		border-radius: 8px;
		font-size: 0.9375rem;
		font-weight: 400;
	}

	.choices {
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.875rem;
	}

	.choices button {
		width: 100%;
		padding: 0.5rem 0.75rem;
		border: none;
		border-radius: 6px;
		background: none;
		text-align: left;
		cursor: pointer;
	}

	.choices button:hover:not(:disabled) {
		background: #f1f5f9;
	}

	.choices-empty {
		margin: 0;
		font-size: 0.8125rem;
		color: #475569;
	}

	.link-error {
		margin: 0;
		font-size: 0.8125rem;
		color: #fca5a5;
	}
</style>
