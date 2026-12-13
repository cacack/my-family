<script lang="ts">
	/**
	 * The other owners a media item shows in, and, for an editor on the mainline,
	 * linking it to another person without uploading it again (#1868). The file
	 * is stored once; the title, description and private mark are shared.
	 */
	import { api, linkOwnerNames, mediaLabel, type Media, type MediaLink, type SearchResult } from '#lib/api/client.js';
	import { can } from '#lib/stores/access.svelte.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import PersonSelector from '#lib/components/PersonSelector.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import { Button } from '#lib/components/ui/button/index.js';

	interface Props {
		media: Media;
		/** Called when a link leaves the page, so the lightbox can close. */
		onNavigate?: () => void;
		/** Called once the item is deleted from every owner. */
		onDeleted?: (media: Media) => void;
	}

	let { media, onNavigate, onDeleted }: Props = $props();

	const ownerPaths = { person: 'persons', family: 'families', source: 'sources' } as const;

	let links: MediaLink[] = $state([]);
	let error: string | null = $state(null);
	let linking = $state(false);
	// Bumped by each link, to clear the picker for the next one.
	let linkCount = $state(0);
	// Linking is mainline-only: the server refuses a branch scope.
	let canLink = $derived(can('editor') && !activeBranch.id);
	let others = $derived(links.filter((l) => l.media_id !== media.id));
	let deleteOpen = $state(false);
	let linkedPeople = $derived(links.filter((l) => l.entity_type === 'person').map((l) => l.entity_id));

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

	async function linkPerson(person: SearchResult | null) {
		if (!person || linking) return;
		linking = true;
		error = null;
		try {
			await api.linkMedia(media.id, { entity_type: 'person', entity_id: person.id });
			linkCount++;
			await load(media.id);
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to link the item';
		} finally {
			linking = false;
		}
	}

	/** Run from the delete dialog; a failure, such as a stale version, shows in it. */
	async function deleteEverywhere() {
		await api.deleteMedia(media.id, media.version, { everywhere: true });
		onDeleted?.(media);
	}

	$effect(() => {
		error = null;
		load(media.id);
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
				{#key linkCount}
					<PersonSelector
						label="Link to another person"
						placeholder="Search for a person..."
						excludeIds={linkedPeople}
						disabled={linking}
						onSelect={linkPerson}
					/>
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
					onclick={() => (deleteOpen = true)}>Delete everywhere</Button
				>
			{/if}
		{/if}
	</section>
{/if}

<ConfirmDialog
	bind:open={deleteOpen}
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
		padding: 0.75rem;
		border-radius: 8px;
		background: white;
		color: #0f172a;
	}

	.link-error {
		margin: 0;
		font-size: 0.8125rem;
		color: #fca5a5;
	}
</style>
