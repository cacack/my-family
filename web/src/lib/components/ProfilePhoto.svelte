<script lang="ts">
	import { api } from '#lib/api/client.js';

	interface Props {
		/** The person's profile photo: the media item whose thumbnail shows them (#1871). */
		mediaId?: string;
		gender?: string;
		size?: 'sm' | 'md' | 'lg';
	}

	let { mediaId, gender, size = 'md' }: Props = $props();

	/** The photo whose thumbnail failed to load, such as a reference-only item's: the silhouette stands in. */
	let failed: string | null = $state(null);
	let showPhoto = $derived(!!mediaId && failed !== mediaId);
</script>

<!-- Decorative: the person's name is always beside it. A silhouette stands in when there is no photo. -->
<span class="avatar {size}" data-gender={gender} data-testid="profile-photo">
	{#if showPhoto && mediaId}
		<img
			src={api.getMediaThumbnailUrl(mediaId)}
			alt=""
			loading="lazy"
			data-testid="profile-photo-image"
			onerror={() => (failed = mediaId)}
		/>
	{:else}
		<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
			<path
				d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM6 8a6 6 0 1 1 12 0A6 6 0 0 1 6 8zm2 10a3 3 0 0 0-3 3 1 1 0 1 1-2 0 5 5 0 0 1 5-5h8a5 5 0 0 1 5 5 1 1 0 1 1-2 0 3 3 0 0 0-3-3H8z"
			/>
		</svg>
	{/if}
</span>

<style>
	.avatar {
		flex-shrink: 0;
		width: 2.5rem;
		height: 2.5rem;
		border-radius: 50%;
		overflow: hidden;
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	.avatar.sm {
		width: 2rem;
		height: 2rem;
	}

	.avatar.lg {
		width: 4rem;
		height: 4rem;
	}

	.avatar img {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}

	.avatar svg {
		width: 50%;
		height: 50%;
	}

	.avatar[data-gender='male'] {
		background: #dbeafe;
		color: #3b82f6;
	}

	.avatar[data-gender='female'] {
		background: #fce7f3;
		color: #ec4899;
	}

	.avatar[data-gender='unknown'],
	.avatar:not([data-gender]) {
		background: #f1f5f9;
		color: var(--color-text-muted);
	}
</style>
