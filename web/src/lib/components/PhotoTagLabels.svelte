<script lang="ts">
	import type { MediaTag } from '#lib/api/client.js';
	import { boxPercent, tagBox, tagLabel, trackImage, type ImageFrame, type ImageSize } from '#lib/utils/photoTags.svelte.js';

	interface Props {
		/** The photo the boxes are shown on; the layer covers it exactly. */
		img: HTMLImageElement;
		tags: MediaTag[];
		/** Called when a name is followed to the person's page, which leaves the photo. */
		onNavigate?: () => void;
	}

	let { img, tags, onNavigate }: Props = $props();

	let frame: ImageFrame = $state({ left: 0, top: 0, width: 0, height: 0 });
	let image: ImageSize | null = $state(null);

	$effect(() =>
		trackImage(img, (placed, natural) => {
			frame = placed;
			image = natural;
		})
	);
</script>

<!-- Who is in the photo (#1846): each box, named with a link to the person's page when the viewer may see them. -->
{#if image}
	<ul
		class="tag-labels"
		aria-label="People in this photo"
		style:left="{frame.left}px"
		style:top="{frame.top}px"
		style:width="{frame.width}px"
		style:height="{frame.height}px"
	>
		{#each tags as tag (tag.id)}
			{@const box = boxPercent(tagBox(tag, image), image)}
			<li
				class="tag-label"
				class:unknown={!tag.person_id}
				data-tag-id={tag.id}
				style:left="{box.left}%"
				style:top="{box.top}%"
				style:width="{box.width}%"
				style:height="{box.height}%"
			>
				{#if tag.person_id && tag.person_name}
					<a class="name" href="/persons/{tag.person_id}" onclick={() => onNavigate?.()}>{tag.person_name}</a>
				{:else}
					<span class="name">{tagLabel(tag)}</span>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	.tag-labels {
		position: absolute;
		margin: 0;
		padding: 0;
		list-style: none;
		/* The photo stays clickable between the boxes; only the names take the pointer. */
		pointer-events: none;
	}

	.tag-label {
		position: absolute;
		border: 2px solid #fff;
		border-radius: 3px;
		box-shadow: 0 0 0 1px rgb(0 0 0 / 0.5);
	}

	.tag-label.unknown {
		border-style: dashed;
	}

	.name {
		position: absolute;
		left: -2px;
		top: 100%;
		margin-top: 3px;
		padding: 1px 6px;
		border-radius: 3px;
		background: rgb(15 23 42 / 0.85);
		color: #fff;
		font-size: 0.75rem;
		white-space: nowrap;
		text-decoration: none;
		pointer-events: auto;
	}

	a.name:hover {
		text-decoration: underline;
	}

	a.name:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 1px;
	}
</style>
