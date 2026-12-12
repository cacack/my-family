<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import PersonSelector from '#lib/components/PersonSelector.svelte';
	import { tagLabel, type PhotoTagEditor } from '#lib/utils/photoTags.svelte.js';

	interface Props {
		editor: PhotoTagEditor;
	}

	let { editor }: Props = $props();

	let removeOpen = $state(false);

	const lightButton = 'border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white';
</script>

<section class="tag-panel" aria-label="People in this photo">
	{#if editor.error}
		<p class="tag-error" role="alert">{editor.error}</p>
	{/if}

	{#if editor.draft}
		<div class="tag-form">
			<PersonSelector
				label="Person in this box"
				placeholder="Search, or leave empty for an unknown face"
				selectedPerson={editor.draft.person}
				onSelect={(person) => editor.setPerson(person)}
				disabled={editor.saving}
			/>
			<p class="tag-hint">
				Drag the box to move it, or its corner to resize it. With the box focused, the arrow keys
				move it and Shift with the arrow keys resizes it.
			</p>
			<div class="tag-buttons">
				<Button size="sm" aria-disabled={editor.saving} onclick={() => editor.save()}
					>{editor.saving ? 'Saving…' : 'Save tag'}</Button
				>
				<Button variant="outline" size="sm" disabled={editor.saving} onclick={() => editor.cancel()}
					>Cancel</Button
				>
				{#if editor.draft.tag}
					<Button
						variant="destructive"
						size="sm"
						disabled={editor.saving}
						onclick={() => (removeOpen = true)}>Remove tag</Button
					>
				{/if}
			</div>
		</div>
	{:else}
		<p class="tag-hint">Draw a box around a face on the photo, or add one and move it with the keyboard.</p>
		<Button variant="outline" size="sm" class={lightButton} disabled={!editor.ready} onclick={() => editor.startNew()}
			>Add box</Button
		>
		{#if editor.tags.length > 0}
			<ul class="tag-list" aria-label="Tagged in this photo">
				{#each editor.tags as tag (tag.id)}
					<li>
						<Button variant="outline" size="sm" class={lightButton} aria-label="Edit tag: {tagLabel(tag)}" disabled={!editor.ready} onclick={() => editor.select(tag)}
							>{tagLabel(tag)}</Button
						>
					</li>
				{/each}
			</ul>
		{:else if !editor.loading}
			<p class="tag-hint">No one is tagged in this photo yet.</p>
		{/if}
	{/if}
</section>

<ConfirmDialog
	bind:open={removeOpen}
	title="Remove this tag?"
	description="The box and its link to the person are removed from the photo."
	confirmLabel="Remove"
	onconfirm={async () => {
		if (!(await editor.remove())) throw new Error(editor.error ?? 'Failed to remove the tag');
	}}
/>

<style>
	.tag-panel {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 0.5rem;
		margin-bottom: 1rem;
	}

	/* Light, like the other forms, so the person picker reads as it does elsewhere. */
	.tag-form {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		width: 100%;
		padding: 0.75rem;
		border-radius: 8px;
		background: white;
		color: #0f172a;
	}

	.tag-form .tag-hint {
		color: #334155;
	}

	.tag-hint {
		margin: 0;
		font-size: 0.8125rem;
		color: rgb(255 255 255 / 0.8);
	}

	.tag-buttons {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.tag-list {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.tag-error {
		margin: 0;
		color: #fecaca;
		font-size: 0.8125rem;
	}
</style>
