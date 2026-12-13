<script lang="ts">
	/**
	 * The other owners a media item shows in, and, for an editor on the mainline,
	 * linking it to another person without uploading it again (#1868). The file
	 * is stored once; the title, description and private mark are shared.
	 */
	import {
		api,
		isStaleVersion,
		linkOwnerNames,
		mediaLabel,
		type Media,
		type MediaLink,
		type SearchResult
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

	const ownerPaths = { person: 'persons', family: 'families', source: 'sources' } as const;

	let links: MediaLink[] = $state([]);
	let error: string | null = $state(null);
	let linking = $state(false);
	// Bumped by each link, to clear the picker for the next one.
	let linkCount = $state(0);
	// Linking is mainline-only: the server refuses a branch scope.
	let canLink = $derived(can('editor') && !activeBranch.id);
	let others = $derived(links.filter((l) => l.media_id !== media.id));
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
		const id = media.id;
		linking = true;
		error = null;
		try {
			await api.linkMedia(id, { entity_type: 'person', entity_id: person.id });
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to link the item';
			linking = false;
			return;
		}
		linkCount++;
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
