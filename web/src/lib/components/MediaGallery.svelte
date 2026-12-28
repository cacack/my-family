<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import {
		api,
		isBrowserImage,
		isReferenceOnly,
		isStaleVersion,
		linkOwnerNames,
		mediaFileCount,
		mediaLabel,
		type Media,
		type MediaLink
	} from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import MediaUpload, { type MediaOwnerType } from './MediaUpload.svelte';
	import MediaLightbox from './MediaLightbox.svelte';
	import ConflictError from './ConflictError.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import ActionError from './ActionError.svelte';
	import PrivacyBadges from './PrivacyBadges.svelte';
	import FaceThumbnail from './FaceThumbnail.svelte';
	import PhotoEditDialog from './PhotoEditDialog.svelte';

	interface Props {
		ownerType: MediaOwnerType;
		ownerId: string;
		onMediaAdded?: (media: Media) => void;
		/** Called with the person's new profile photo, or null, when this gallery changes it (#1871). */
		onProfilePhotoChange?: (mediaId: string | null) => void;
		/** The person's profile photo, which may be on a page not loaded yet. */
		profilePhotoId?: string | null;
	}

	let { ownerType, ownerId, onMediaAdded, onProfilePhotoChange, profilePhotoId }: Props = $props();

	type Page = { limit: number; offset: number };
	const listers = {
		person: (id: string, page: Page) => api.listPersonMedia(id, page),
		family: (id: string, page: Page) => api.listFamilyMedia(id, page),
		source: (id: string, page: Page) => api.listSourceMedia(id, page)
	} satisfies Record<
		MediaOwnerType,
		(id: string, page: Page) => Promise<{ items: Media[]; total: number }>
	>;

	// Items load a page at a time, newest first; Show more loads the next (#1745).
	const PAGE_SIZE = 20;

	let canUpload = $derived(can('editor'));

	let mediaItems: Media[] = $state([]);
	// How many items the owner has, of which `mediaItems` holds the newest.
	let total = $state(0);
	let loading = $state(true);
	let loadingMore = $state(false);
	// A failed Show more keeps the items already shown (#899).
	let loadMoreError: string | null = $state(null);
	let error: string | null = $state(null);
	/**
	 * The items whose image could not be loaded, such as one whose file the server has lost.
	 * They show the file icon. Attaching a file to a library item gives it a new image to try.
	 */
	let failedImages: Record<string, boolean> = $state({});
	const imageKey = (media: Media) => `${media.id}${media.from_library ? ':library' : ''}`;
	let lightboxMedia: Media | null = $state(null);
	let deletingId: string | null = $state(null);
	let deleteTarget: Media | null = $state(null);
	let deleteOpen = $state(false);
	let deleteOthers: MediaLink[] = $state([]);
	/**
	 * The photo open in the edit dialog, to save a cropped and rotated copy of (#1924).
	 * A copy of a photo another record owns starts private: the copy is this person's, so
	 * it would not stay hidden with that owner.
	 */
	let editTarget: Media | null = $state(null);
	let editOpen = $state(false);

	// Conflict retry state
	let conflictError = $state(false);
	let retryAction: (() => Promise<void>) | null = $state(null);
	let retrying = $state(false);

	// Bumped on each (re)load, so a reply for an earlier owner is dropped.
	let generation = 0;

	async function loadMedia() {
		const current = ++generation;
		loading = true;
		loadingMore = false;
		error = null;
		loadMoreError = null;
		try {
			const response = await listers[ownerType](ownerId, { limit: PAGE_SIZE, offset: 0 });
			if (current !== generation) return;
			mediaItems = response.items;
			total = response.total;
		} catch (e) {
			if (current !== generation) return;
			error = (e as { message?: string }).message || 'Failed to load media';
		} finally {
			if (current === generation) loading = false;
		}
	}

	/** Reads the list again, e.g. after a change elsewhere moved or bumped its items (#1945). */
	export function reload() {
		loadMedia();
	}

	/**
	 * Load the next page. Uploads and deletes here keep `mediaItems` in step
	 * with the newest-first list, so its length is the next offset; an item
	 * already shown is not added twice.
	 */
	async function loadMore() {
		const current = generation;
		loadingMore = true;
		loadMoreError = null;
		try {
			const response = await listers[ownerType](ownerId, {
				limit: PAGE_SIZE,
				offset: mediaItems.length
			});
			if (current !== generation) return;
			const shown = new Set(mediaItems.map((m) => m.id));
			mediaItems = [...mediaItems, ...response.items.filter((m) => !shown.has(m.id))];
			total = response.total;
		} catch (e) {
			if (current !== generation) return;
			loadMoreError = (e as { message?: string }).message || 'Failed to load more media';
		} finally {
			if (current === generation) loadingMore = false;
		}
	}

	/**
	 * A new item, uploaded or saved from the edit dialog, may be the person's new profile photo (#1924).
	 * A read of the list still in flight (a reload, #1945) may have started before the item existed and
	 * would drop it, so it starts again; one that finished first may hold it already, so it is not added twice.
	 */
	function handleUpload(media: Media) {
		if (loading) loadMedia();
		if (mediaItems.some((m) => m.id === media.id)) {
			mediaItems = mediaItems.map((m) => (m.id === media.id ? media : m));
		} else {
			mediaItems = [media, ...mediaItems];
			total += 1;
		}
		onMediaAdded?.(media);
		if (media.profile_photo) {
			onProfilePhotoChange?.(media.id);
			refreshOtherProfilePhotos(media.id);
		}
	}

	/** Leave the lightbox for the edit dialog, which would sit under it. */
	function editPhoto(media: Media) {
		closeLightbox();
		editTarget = media;
		editOpen = true;
	}

	/**
	 * Whether this page's owner owns the item. Only a person's list holds
	 * items it does not own: photos the person is tagged in (#1846), which are
	 * deleted only from their owner's page.
	 */
	function owns(media: Media): boolean {
		return ownerType !== 'person' || (media.entity_type === 'person' && media.entity_id === ownerId);
	}

	function openLightbox(media: Media) {
		// A copy: the lightbox writes the item it moves to over it, which must not reach the list.
		lightboxMedia = { ...media };
	}

	function closeLightbox() {
		lightboxMedia = null;
	}

	function handleUpdate(media: Media) {
		const before = mediaItems.find((m) => m.id === media.id);
		mediaItems = mediaItems.map((m) => (m.id === media.id ? media : m));
		if (!!before?.profile_photo === !!media.profile_photo) return;
		onProfilePhotoChange?.(media.profile_photo ? media.id : null);
		if (media.profile_photo) refreshOtherProfilePhotos(media.id);
	}

	/**
	 * Choosing a profile photo cleared the person's other one on the server
	 * (#1871): read it again, so its mark and version are current here.
	 */
	async function refreshOtherProfilePhotos(chosen: string) {
		for (const other of mediaItems.filter((m) => m.id !== chosen && m.profile_photo)) {
			try {
				const fresh = await api.getMedia(other.id);
				mediaItems = mediaItems.map((m) => (m.id === fresh.id ? fresh : m));
			} catch {
				// Keep the item as shown: a save on its old version reloads it.
			}
		}
	}

	/** Drop a deleted item; deleting the profile photo leaves the person with none. */
	function removeItem(media: Media) {
		mediaItems = mediaItems.filter((m) => m.id !== media.id);
		total -= 1;
		if (media.profile_photo) onProfilePhotoChange?.(null);
	}

	/**
	 * Delete everywhere removed every item of a media group (#1868), which a
	 * person's list can show twice: their own and one they are tagged in
	 * (#1846). Reload it, so the total is right; deleting their profile
	 * photo leaves them with none.
	 */
	function removeGroup(deletedIds: string[]) {
		const profileGone =
			(!!profilePhotoId && deletedIds.includes(profilePhotoId)) ||
			mediaItems.some((m) => deletedIds.includes(m.id) && m.profile_photo && owns(m));
		if (profileGone) onProfilePhotoChange?.(null);
		mediaItems = mediaItems.filter((m) => !deletedIds.includes(m.id));
		loadMedia();
	}

	async function handleRetry() {
		if (!retryAction) return;
		retrying = true;
		conflictError = false;
		error = null;
		try {
			await retryAction();
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
			} else {
				error = (e as { message?: string }).message || 'Operation failed';
			}
		} finally {
			retrying = false;
		}
	}

	function askDelete(media: Media, e: MouseEvent) {
		e.stopPropagation();
		deleteTarget = media;
		deleteOthers = [];
		deleteOpen = true;
		loadDeleteOthers(media);
	}

	/**
	 * The other owners the item is linked to (#1868), which keep it when it is
	 * deleted here: the dialog then unlinks it from this owner only.
	 */
	async function loadDeleteOthers(media: Media) {
		try {
			const links = await api.listMediaLinks(media.id);
			if (deleteTarget?.id === media.id) deleteOthers = links.filter((l) => l.media_id !== media.id);
		} catch {
			// The dialog still deletes; it just cannot name the other owners.
		}
	}

	/**
	 * Run from the delete dialog. A stale version closes it and offers Try
	 * Again here; any other failure is shown in the dialog.
	 */
	async function deleteMedia() {
		const media = deleteTarget;
		if (!media) return;
		deletingId = media.id;
		try {
			await api.deleteMedia(media.id, media.version);
			removeItem(media);
			conflictError = false;
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = async () => {
					deletingId = media.id;
					try {
						const fresh = await api.getMedia(media.id);
						await api.deleteMedia(media.id, fresh.version);
						removeItem(fresh);
						conflictError = false;
					} finally {
						deletingId = null;
					}
				};
			} else {
				throw e;
			}
		} finally {
			deletingId = null;
		}
	}

	$effect(() => {
		if (ownerId) {
			loadMedia();
		}
	});
</script>

<ConfirmDialog
	bind:open={deleteOpen}
	title={deleteOthers.length > 0
		? `Unlink "${deleteTarget ? mediaLabel(deleteTarget) : ''}"?`
		: `Delete "${deleteTarget ? mediaLabel(deleteTarget) : ''}"?`}
	description={deleteOthers.length > 0
		? `It is removed from here only: ${linkOwnerNames(deleteOthers)} keep it. To remove it from all of them, open it and choose Delete everywhere.`
		: 'This cannot be undone.'}
	confirmLabel={deleteOthers.length > 0 ? 'Unlink' : 'Delete'}
	busyLabel={deleteOthers.length > 0 ? 'Unlinking...' : 'Deleting...'}
	onconfirm={deleteMedia}
/>

<div class="media-gallery">
	{#if canUpload}
		<MediaUpload {ownerType} {ownerId} onUpload={handleUpload} />
	{/if}

	{#if conflictError}
		<ConflictError onRetry={handleRetry} {retrying} />
	{/if}

	{#if loading}
		<div class="loading-state" role="status" aria-live="polite">
			<span class="spinner" aria-hidden="true"></span>
			Loading media...
		</div>
	{:else if error}
		<div class="error-state" role="alert">
			<p>{error}</p>
			<Button variant="outline" onclick={() => loadMedia()}>Retry</Button>
		</div>
	{:else if mediaItems.length === 0}
		<div class="empty-state">
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
				<rect x="3" y="3" width="18" height="18" rx="2" ry="2" />
				<circle cx="8.5" cy="8.5" r="1.5" />
				<polyline points="21 15 16 10 5 21" />
			</svg>
			<p>{canUpload ? 'No media yet. Upload photos and documents.' : 'No media yet.'}</p>
		</div>
	{:else}
		<div class="gallery-grid" role="list" aria-label="Media gallery">
			{#each mediaItems as media (media.id)}
				<div
					class="thumbnail-card"
					class:deleting={deletingId === media.id}
					role="listitem"
				>
					<button
						type="button"
						class="thumbnail-button"
						onclick={() => openLightbox(media)}
						aria-label={isReferenceOnly(media) ? undefined : `View ${mediaLabel(media)}`}
					>
						{#if isReferenceOnly(media)}
							<!-- Named by its visible text, so the name holds the path too. -->
							<div class="reference-card">
								<span class="sr-only">View</span>
								<span class="reference-title">{mediaLabel(media)}</span>
								{#if media.files?.[0]?.path}
									<span class="reference-path">{media.files[0].path}</span>
								{/if}
								<!-- The list says nothing of the later files, which may be there; the lightbox does. -->
								<span class="reference-note"
									>{mediaFileCount(media) > 1 ? `First of ${mediaFileCount(media)} files not stored` : 'File not stored'}</span
								>
							</div>
						{:else if media.tag && isBrowserImage(media.mime_type) && !failedImages[imageKey(media)]}
							<FaceThumbnail
								mediaId={media.id}
								fromLibrary={media.from_library}
								tag={media.tag}
								onerror={() => (failedImages[imageKey(media)] = true)}
							/>
						{:else if media.has_thumbnail && !failedImages[imageKey(media)]}
							<img
								src={api.getMediaThumbnailUrl(media.id, media.from_library)}
								onerror={() => (failedImages[imageKey(media)] = true)}
								alt=""
								class="thumbnail"
							/>
						{:else}
							<div class="thumbnail-placeholder" aria-hidden="true">
								<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
									<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
									<polyline points="14 2 14 8 20 8" />
								</svg>
							</div>
						{/if}

						{#if !isReferenceOnly(media)}
							<div class="thumbnail-overlay" aria-hidden="true">
								<span class="thumbnail-title">{mediaLabel(media)}</span>
							</div>
						{/if}
					</button>

					{#if media.private || media.profile_photo || (mediaFileCount(media) > 1 && !isReferenceOnly(media))}
						<span class="card-marks">
							{#if mediaFileCount(media) > 1 && !isReferenceOnly(media)}
								<span class="text-mark">{mediaFileCount(media)} files</span>
							{/if}
							{#if media.private}
								<span class="private-mark"><PrivacyBadges private noun="media item" /></span>
							{/if}
							{#if media.profile_photo}
								<span class="text-mark">Profile photo</span>
							{/if}
						</span>
					{/if}

					{#if !owns(media)}
						<span class="tagged-mark">Tagged</span>
					{:else if can('editor')}
					<button
						class="delete-btn"
						onclick={(e) => askDelete(media, e)}
						disabled={deletingId === media.id}
						aria-label="Delete {mediaLabel(media)}"
					>
						{#if deletingId === media.id}
							<span class="spinner-small"></span>
						{:else}
							<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
								<polyline points="3 6 5 6 21 6" />
								<path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
							</svg>
						{/if}
					</button>
					{/if}
				</div>
			{/each}
		</div>

		{#if mediaItems.some(isReferenceOnly)}
			<p class="without-files"><a href="/media/awaiting-file">All media without files</a></p>
		{/if}

		{#if total > mediaItems.length}
			<div class="show-more">
				<p>Showing {mediaItems.length} of {total}</p>
				{#if loadMoreError}
					<ActionError message={loadMoreError} />
				{/if}
				<Button variant="outline" onclick={loadMore} disabled={loadingMore}>
					{loadingMore ? 'Loading...' : 'Show more'}
				</Button>
			</div>
		{/if}
	{/if}
</div>

{#if lightboxMedia}
	<MediaLightbox
		open={!!lightboxMedia}
		media={lightboxMedia}
		allMedia={mediaItems}
		profileOwnerId={ownerType === 'person' ? ownerId : undefined}
		onClose={closeLightbox}
		onUpdate={handleUpdate}
		onEditPhoto={editPhoto}
		onDelete={(_, deletedIds) => {
			closeLightbox();
			removeGroup(deletedIds);
		}}
	/>
{/if}

{#if editTarget && editOpen}
	<PhotoEditDialog
		bind:open={editOpen}
		src={api.getMediaContentUrl(editTarget.id, editTarget.from_library)}
		mimeType={editTarget.mime_type}
		filename={editTarget.filename}
		personId={ownerId}
		title={`${mediaLabel(editTarget)} (edited)`}
		private={!!editTarget.private || editTarget.entity_id !== ownerId}
		startBox={editTarget.tag}
		onSaved={handleUpload}
	/>
{/if}

<style>
	.media-gallery {
		/* MediaGallery container */
		display: block;
	}

	.gallery-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(150px, 100%), 1fr));
		gap: 1rem;
	}

	.thumbnail-card {
		position: relative;
		aspect-ratio: 1;
		border-radius: 8px;
		overflow: hidden;
		background: #f1f5f9;
		transition: transform 0.2s, box-shadow 0.2s;
	}

	.thumbnail-card:hover {
		transform: translateY(-2px);
		box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
	}

	.thumbnail-button {
		display: block;
		width: 100%;
		height: 100%;
		padding: 0;
		border: none;
		background: none;
		cursor: pointer;
		position: relative;
	}

	.thumbnail-button:focus-visible {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: 2px;
	}

	.thumbnail-card.deleting {
		opacity: 0.5;
		pointer-events: none;
	}

	.thumbnail {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}

	.thumbnail-placeholder {
		width: 100%;
		height: 100%;
		display: flex;
		align-items: center;
		justify-content: center;
		background: #e2e8f0;
	}

	.thumbnail-placeholder svg {
		width: 3rem;
		height: 3rem;
		color: var(--color-text-muted);
	}

	/* A GEDCOM reference with no stored file (#1477): its title and paths. */
	.reference-card {
		width: 100%;
		height: 100%;
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		padding: 0.75rem;
		background: #e2e8f0;
		text-align: left;
		overflow: hidden;
	}

	.reference-title {
		color: var(--color-text);
		font-size: 0.8125rem;
		font-weight: 600;
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		flex-shrink: 0;
	}

	.reference-path {
		color: var(--color-text-muted);
		font-size: 0.75rem;
		font-family: ui-monospace, monospace;
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
		flex-shrink: 0;
	}

	.without-files {
		margin: 0.5rem 0 0;
		font-size: 0.875rem;
	}

	.without-files a {
		display: inline-block;
		padding-block: 0.25rem;
		color: var(--color-link);
	}

	.reference-note {
		color: var(--color-text-muted);
		font-size: 0.75rem;
		font-style: italic;
	}

	.thumbnail-overlay {
		position: absolute;
		inset: 0;
		background: linear-gradient(to top, rgba(0, 0, 0, 0.7) 0%, transparent 50%);
		display: flex;
		align-items: flex-end;
		padding: 0.75rem;
		opacity: 0;
		transition: opacity 0.2s;
	}

	.thumbnail-card:hover .thumbnail-overlay {
		opacity: 1;
	}

	.thumbnail-title {
		color: white;
		font-size: 0.8125rem;
		font-weight: 500;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.card-marks {
		position: absolute;
		top: 0.5rem;
		left: 0.5rem;
		/* Clear of the delete button or Tagged mark on the right. */
		max-width: calc(100% - 3.25rem);
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem;
		pointer-events: none;
	}

	.private-mark {
		border-radius: 9999px;
		background: white;
	}

	.text-mark {
		padding: 0.125rem 0.5rem;
		border-radius: 9999px;
		background: white;
		color: var(--color-text);
		font-size: 0.75rem;
		font-weight: 500;
	}

	.tagged-mark {
		position: absolute;
		top: 0.5rem;
		right: 0.5rem;
		padding: 0.125rem 0.5rem;
		border-radius: 9999px;
		background: white;
		color: var(--color-text);
		font-size: 0.75rem;
		font-weight: 500;
		pointer-events: none;
	}

	.delete-btn {
		position: absolute;
		top: 0.5rem;
		right: 0.5rem;
		width: 2rem;
		height: 2rem;
		border: none;
		background: rgba(255, 255, 255, 0.9);
		border-radius: 50%;
		cursor: pointer;
		display: flex;
		align-items: center;
		justify-content: center;
		opacity: 0;
		transition: opacity 0.2s, background 0.2s;
	}

	.thumbnail-card:hover .delete-btn {
		opacity: 1;
	}

	.delete-btn:hover {
		background: #fee2e2;
	}

	.delete-btn svg {
		width: 1rem;
		height: 1rem;
		color: #dc2626;
	}

	.delete-btn:disabled {
		cursor: not-allowed;
	}

	.show-more {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 0.5rem;
		margin-top: 1rem;
	}

	.show-more p {
		margin: 0;
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.loading-state,
	.error-state,
	.empty-state {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		padding: 3rem;
		text-align: center;
		color: var(--color-text-muted);
	}

	.empty-state svg {
		width: 3rem;
		height: 3rem;
		color: #cbd5e1;
		margin-bottom: 1rem;
	}

	.empty-state p,
	.loading-state,
	.error-state p {
		margin: 0;
		font-size: 0.875rem;
	}

	.error-state p {
		color: #dc2626;
		margin-bottom: 1rem;
	}

	.spinner {
		width: 1.25rem;
		height: 1.25rem;
		border: 2px solid #e2e8f0;
		border-top-color: #3b82f6;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
		margin-bottom: 0.75rem;
	}

	.spinner-small {
		width: 0.875rem;
		height: 0.875rem;
		border: 2px solid #e2e8f0;
		border-top-color: #3b82f6;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	@media (max-width: 640px) {
		.gallery-grid {
			grid-template-columns: repeat(auto-fill, minmax(min(100px, 100%), 1fr));
			gap: 0.75rem;
		}
	}
</style>
