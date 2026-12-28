<script lang="ts">
	import { can } from '#lib/stores/access.svelte.js';
	import { activeBranch } from '#lib/stores/activeBranch.svelte.js';
	import { tick, untrack } from 'svelte';
	import {
		api,
		isBrowserImage,
		isReferenceOnly,
		isStaleVersion,
		mediaFileCount,
		mediaLabel,
		type Media,
		type MediaFile,
		type MediaTag,
		type MediaType
	} from '#lib/api/client.js';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import { Button } from '#lib/components/ui/button/index.js';
	import ActionError from '#lib/components/ActionError.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import PhotoTagLabels from '#lib/components/PhotoTagLabels.svelte';
	import PhotoTagOverlay from '#lib/components/PhotoTagOverlay.svelte';
	import PhotoTagPanel from '#lib/components/PhotoTagPanel.svelte';
	import MediaLinks from '#lib/components/MediaLinks.svelte';
	import { PhotoTagEditor } from '#lib/utils/photoTags.svelte.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { MEDIA_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';
	import { mediaTitleTooLong } from '#lib/utils/mediaTitle.js';
	import { DISCARD_EDITS_PROMPT } from '#lib/utils/saveConflict.svelte.js';

	interface Props {
		open: boolean;
		media: Media;
		allMedia: Media[];
		onClose: () => void;
		/** Called with an item this lightbox changed, such as its private mark. */
		onUpdate?: (media: Media) => void;
		/** The person whose gallery this is: their own images can be made their profile photo (#1871). */
		profileOwnerId?: string;
		/** Called to crop and rotate the photo into a new one of that person (#1924). */
		onEditPhoto?: (media: Media) => void;
		/** Called with an item deleted from every owner it was linked to, and the IDs of every item deleted (#1868). */
		onDelete?: (media: Media, deletedIds: string[]) => void;
	}

	let { open = $bindable(), media, allMedia, onClose, onUpdate, profileOwnerId, onEditPhoto, onDelete }: Props =
		$props();

	let marking = $state(false);
	let markError: string | null = $state(null);
	/** The mark a stale save asked for, which Try again resends. */
	let retryMark: boolean | null = $state(null);

	/**
	 * Mark the item private, or unmark it (ADR-008). A stale version loads
	 * the latest one and offers to resend the same mark: the toggle alone
	 * would flip it when a grouped copy failed after this item was saved,
	 * and resending is what brings the group back in step.
	 */
	async function setPrivate(mark: boolean) {
		// Required: `aria-disabled` does not block clicks. Not `disabled`
		// while saving, which would drop the button's focus.
		if (marking) return;
		const target = currentMedia;
		marking = true;
		markError = null;
		retryMark = null;
		try {
			onUpdate?.(await api.updateMedia(target.id, { private: mark, version: target.version }));
		} catch (e) {
			if (isStaleVersion(e)) {
				markError = 'This item was changed elsewhere and has been reloaded.';
				retryMark = mark;
				try {
					onUpdate?.(await api.getMedia(target.id));
				} catch {
					// Keep the notice; Try again reports any failure.
				}
			} else {
				markError = (e as { message?: string }).message || 'Failed to update the item';
			}
		} finally {
			marking = false;
		}
	}

	let choosingProfile = $state(false);
	let profileError: string | null = $state(null);

	/**
	 * Make the item the person's profile photo, which clears the one they
	 * had, or clear it (#1871). A stale version loads the latest one; the
	 * button then shows its current mark.
	 */
	async function setProfilePhoto(mark: boolean) {
		// aria-disabled, not disabled, keeps the button's focus while saving.
		if (choosingProfile) return;
		const target = currentMedia;
		choosingProfile = true;
		profileError = null;
		try {
			onUpdate?.(await api.updateMedia(target.id, { profile_photo: mark, version: target.version }));
		} catch (e) {
			if (isStaleVersion(e)) {
				profileError = 'This item was changed elsewhere and has been reloaded.';
				try {
					onUpdate?.(await api.getMedia(target.id));
				} catch {
					// Keep the notice; pressing the button again reports any failure.
				}
			} else {
				profileError = (e as { message?: string }).message || 'Failed to update the profile photo';
			}
		} finally {
			choosingProfile = false;
		}
	}

	let editing = $state(false);
	let saving = $state(false);
	let editError: string | null = $state(null);
	/** Set when a stale save reloaded the item: Save becomes Try again, keeping the form as typed. */
	let retrySave = $state(false);
	let editTitle = $state('');
	let editDescription = $state('');
	let editMediaType: MediaType | '' = $state('');
	let editButton: HTMLElement | null = $state(null);
	let titleInput: HTMLInputElement | undefined = $state();

	async function startEdit() {
		editTitle = currentMedia.title;
		editDescription = currentMedia.description ?? '';
		editMediaType = currentMedia.media_type ?? '';
		editError = null;
		retrySave = false;
		editing = true;
		await tick();
		titleInput?.focus();
	}

	/** Whether the form, or a box being tagged, holds anything not saved. */
	function hasEdits() {
		return (
			(editing &&
				(editTitle !== currentMedia.title ||
					editDescription !== (currentMedia.description ?? '') ||
					editMediaType !== (currentMedia.media_type ?? ''))) ||
			!!tagEditor?.dirty
		);
	}

	/** The boxes drawn on the photo while an editor tags the people in it (#1845). */
	let tagEditor: PhotoTagEditor | null = $state(null);
	let imageEl: HTMLImageElement | undefined = $state();

	function startTagging() {
		tagEditor = new PhotoTagEditor(currentMedia.id);
		tagEditor.load();
	}

	let discardOpen = $state(false);

	/**
	 * Close the lightbox, asking first when it would drop typed edits (#1749).
	 * A save in flight holds it open, as it does Cancel: its edits are not lost.
	 */
	function requestClose() {
		if (discardOpen || saving || tagEditor?.saving) return;
		if (hasEdits()) discardOpen = true;
		else onClose();
	}

	/** The dialog closes itself on Escape and an outside click; route both through the prompt. */
	function interceptClose(e: Event) {
		e.preventDefault();
		requestClose();
	}

	async function stopEdit() {
		editing = false;
		editError = null;
		retrySave = false;
		await tick();
		editButton?.focus();
	}

	/**
	 * Save the title, description and type. A stale version loads the latest
	 * one and keeps what was typed, so Try again resends it, as the private
	 * mark does.
	 */
	async function saveEdit(event: SubmitEvent) {
		event.preventDefault();
		if (saving || titleMissing || titleTooLong) return;
		const target = currentMedia;
		saving = true;
		editError = null;
		retrySave = false;
		try {
			onUpdate?.(
				await api.updateMedia(target.id, {
					title: editTitle.trim(),
					description: editDescription.trim() || null,
					...(editMediaType ? { media_type: editMediaType } : {}),
					version: target.version
				})
			);
			saving = false;
			await stopEdit();
		} catch (e) {
			if (isStaleVersion(e)) {
				editError = 'This item was changed elsewhere and has been reloaded. Your changes are kept.';
				retrySave = true;
				try {
					onUpdate?.(await api.getMedia(target.id));
				} catch {
					// Keep the notice; Try again reports any failure.
				}
			} else {
				editError = (e as { message?: string }).message || 'Failed to save the item';
			}
		} finally {
			saving = false;
		}
	}

	let attaching = $state(false);
	let attachError: string | null = $state(null);
	let attachInput: HTMLInputElement | undefined = $state();

	/**
	 * Upload a file into an imported item that stores none (#1504), which keeps
	 * its title, GEDCOM link and private mark. The file then shows in place of
	 * one from the server's media library.
	 */
	async function attachFile(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file || attaching) return;
		const target = currentMedia;
		attaching = true;
		attachError = null;
		try {
			onUpdate?.(await api.attachMediaContent(target.id, file));
		} catch (e) {
			attachError = (e as { message?: string }).message || 'Failed to attach the file';
		} finally {
			attaching = false;
		}
	}

	let currentIndex = $derived(allMedia.findIndex((m) => m.id === media.id));
	let currentMedia = $derived(allMedia[currentIndex] || media);
	/** An item imported with no title may be saved without one (#1975). */
	let titleRequired = $derived(currentMedia.title !== '');
	let titleMissing = $derived(titleRequired && !editTitle.trim());
	let titleTooLong = $derived(mediaTitleTooLong(editTitle));
	/** Tagging, photo editing and choosing a profile photo need an image the browser can draw. */
	let isImage = $derived(isBrowserImage(currentMedia.mime_type));
	let referenceOnly = $derived(isReferenceOnly(currentMedia));

	// An imported record may name several files, such as the pages of a letter (#2250). The item's own
	// facts are its first file's; a later one's are read for the item shown, as the gallery's list
	// lacks them. Tags, photo editing and an attached file belong to the first file only.
	let currentId = $derived(currentMedia.id);
	let fileCount = $derived(mediaFileCount(currentMedia));
	/** The file paged to, kept with its item so that another item starts at its first. */
	let paged = $state({ mediaId: '', index: 0 });
	let fileIndex = $derived(paged.mediaId === currentId ? Math.min(paged.index, fileCount - 1) : 0);
	let onFirstFile = $derived(fileIndex === 0);
	let loadedFiles: { mediaId: string; files: MediaFile[] } | null = $state(null);
	let filesError: string | null = $state(null);

	type ShownFile = Pick<Media, 'mime_type' | 'filename' | 'file_size' | 'has_thumbnail' | 'has_content'>;
	/** Whether the server could not say if the later file paged to is there: its media folder was too slow. */
	let fileUnanswered = $derived.by(
		() => !onFirstFile && loadedFiles?.mediaId === currentId && loadedFiles.files[fileIndex]?.has_content === undefined
	);
	let fileError = $derived(filesError ?? (fileUnanswered ? 'The media folder did not answer in time' : null));
	/** The file shown, or null while it is not known whether a later one is there. */
	let shownFile: ShownFile | null = $derived.by(() => {
		if (onFirstFile) return currentMedia;
		if (loadedFiles?.mediaId !== currentId || fileUnanswered) return null;
		const file = loadedFiles.files[fileIndex];
		return {
			has_content: !!file?.has_content,
			has_thumbnail: !!file?.has_thumbnail,
			mime_type: file?.mime_type ?? '',
			filename: file?.filename ?? '',
			file_size: file?.file_size ?? 0
		};
	});
	let shownPath = $derived(currentMedia.files?.[fileIndex]?.path);
	/** The first file's title is the item's, which an edit changes; the GEDCOM is written the same way. */
	let fileTitle = $derived.by(() => {
		const title = fileCount > 1 ? currentMedia.files?.[fileIndex]?.title : '';
		return title && onFirstFile ? currentMedia.title : title;
	});
	let shownLabel = $derived((!onFirstFile && fileTitle) || mediaLabel(currentMedia));
	let contentUrl = $derived(api.getMediaContentUrl(currentId, currentMedia.from_library, fileIndex + 1));

	let lastRead = 0;

	/** Read which of the item's files are there; a reply for an earlier item, or to an earlier read, is dropped. */
	async function loadFiles() {
		const id = currentId;
		const read = ++lastRead;
		try {
			const files = (await api.getMedia(id)).files ?? [];
			if (id !== currentId || read !== lastRead) return;
			loadedFiles = { mediaId: id, files };
			filesError = null;
		} catch (e) {
			if (id !== currentId || read !== lastRead) return;
			loadedFiles = null; // what was read before may no longer hold
			filesError = (e as { message?: string }).message || 'Failed to load the file';
		}
	}
	$effect(() => {
		if (!open || !currentId || fileCount < 2) return;
		filesError = null;
		untrack(loadFiles);
	});

	let previousFileButton: HTMLElement | null = $state(null);

	/** Retry leaves with the error once the files are read, so the focus moves to the pager. */
	async function retryFiles() {
		await loadFiles();
		await tick();
		if (!fileError) previousFileButton?.focus();
	}

	function goToFile(index: number) {
		// As for the items: moving on would drop the form, or the box being tagged.
		if (editing || tagEditor || confirmingDelete) return;
		if (index >= 0 && index < fileCount) paged = { mediaId: currentId, index };
	}

	/** Mainline only: the attach operation takes no branch scope. */
	let canReplaceLibraryFile = $derived(onFirstFile && can('editor') && !activeBranch.id && !!currentMedia.from_library);
	/** The item whose file the server has lost, as found when it was shown (ADR-020 §5). */
	let missingId: string | null = $state(null);
	let fileMissing = $derived(onFirstFile && missingId === currentMedia.id);
	let canTag = $derived(onFirstFile && can('editor') && isImage && !referenceOnly && !fileMissing);
	/**
	 * Only the person's own image can be their profile photo, not one they are tagged in.
	 * A TIFF is not offered, but one already chosen (before #2038) can still be cleared.
	 */
	let canChooseProfile = $derived(
		onFirstFile &&
			can('editor') &&
			(isImage || !!currentMedia.profile_photo) &&
			!!profileOwnerId &&
			currentMedia.entity_type === 'person' &&
			currentMedia.entity_id === profileOwnerId
	);
	/** Any image on the person's page, theirs or one they are tagged in, can be edited into a photo of them. */
	let canEditPhoto = $derived(onFirstFile && can('editor') && isImage && !referenceOnly && !fileMissing && !!profileOwnerId && !!onEditPhoto);

	/** Show the item as missing its file if the server says so; any other failure is left as it is. */
	async function checkFile(id: string) {
		try {
			const missing = await api.isMediaFileMissing(id);
			if (missing && open && id === currentMedia.id) missingId = id;
		} catch {
			// The server could not be asked: nothing is known to be lost.
		}
	}
	// An image reports its own failure to load; a file offered as a link is checked when it is shown.
	$effect(() => {
		const id = currentMedia.id;
		if (!open) missingId = null;
		else if (!isImage && !referenceOnly) checkFile(id);
	});
	// Tagging belongs to one photo in one viewing: it stops when either changes.
	$effect(() => {
		if (tagEditor && (!open || tagEditor.mediaId !== currentMedia.id)) tagEditor = null;
	});
	/** The people tagged in the photo, as anyone who may see it sees them (#1846). */
	let shownTags: MediaTag[] = $state([]);
	let showTags = $state(true);
	// The photo's tags, read again when tagging stops; a reply for an earlier photo is dropped.
	$effect(() => {
		const id = currentMedia.id;
		shownTags = [];
		if (!open || !isImage || referenceOnly || tagEditor) return;
		let current = true;
		api.listMediaTags(id).then(
			(tags) => {
				if (current) shownTags = tags;
			},
			() => {
				// No names on the photo; tagging reports its own load failure.
			}
		);
		return () => {
			current = false;
		};
	});
	// The delete-everywhere confirmation is open: it names this item's owners.
	let confirmingDelete = $state(false);

	function goToPrevious() {
		// Moving on would drop the edit form, and an arrow key there moves the caret.
		if (editing || tagEditor || confirmingDelete) return;
		if (currentIndex > 0) {
			navigateTo(currentIndex - 1);
		}
	}

	function goToNext() {
		if (editing || tagEditor || confirmingDelete) return;
		if (currentIndex < allMedia.length - 1) {
			navigateTo(currentIndex + 1);
		}
	}

	function navigateTo(index: number) {
		const newMedia = allMedia[index];
		if (newMedia) {
			markError = null;
			retryMark = null;
			attachError = null;
			profileError = null;
			paged = { mediaId: '', index: 0 };
			Object.assign(media, newMedia);
		}
	}

	function handleKeydown(e: KeyboardEvent) {
		if (!open) return;
		// An arrow key in a text field, such as the link picker, moves the caret.
		if (e.target instanceof Element && e.target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"])')) return;
		if (e.key === 'ArrowLeft') {
			goToPrevious();
		} else if (e.key === 'ArrowRight') {
			goToNext();
		} else if (fileCount > 1 && (e.key === 'PageUp' || e.key === 'PageDown')) {
			e.preventDefault(); // they would scroll the details
			goToFile(fileIndex + (e.key === 'PageUp' ? -1 : 1));
		}
	}

	function formatFileSize(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
	}

	function formatDate(dateStr: string): string {
		return new Date(dateStr).toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'long',
			day: 'numeric'
		});
	}
</script>

<svelte:window onkeydown={handleKeydown} />

<Dialog.Root bind:open onOpenChange={(isOpen) => { if (!isOpen) onClose(); }}>
	<!--
		A phone gets the whole screen, opaque, so the page behind cannot be read (#1555).
		Width is capped from md up: an sm: cap from the base dialog would beat a max-md: one.
	-->
	<Dialog.Content
		showCloseButton={false}
		onEscapeKeydown={interceptClose}
		onInteractOutside={interceptClose}
		class="max-w-none sm:max-w-none md:max-w-[95vw] h-[90vh] grid-rows-[minmax(0,1fr)] p-0 bg-black/95 border-none max-md:inset-0 max-md:h-dvh max-md:translate-none max-md:rounded-none max-md:bg-black"
	>
		<div class="sr-only">
			<Dialog.Header>
				<Dialog.Title>Media lightbox - {mediaLabel(currentMedia)}</Dialog.Title>
			</Dialog.Header>
		</div>

		<!-- Close button -->
		<Button variant="ghost" size="icon" class="absolute top-4 right-4 z-10 rounded-full text-white hover:bg-white/20" onclick={requestClose} aria-label="Close lightbox">
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-6">
				<line x1="18" y1="6" x2="6" y2="18" />
				<line x1="6" y1="6" x2="18" y2="18" />
			</svg>
		</Button>

		<!-- Navigation buttons -->
		{#if !editing && !tagEditor && allMedia.length > 1 && currentIndex > 0}
			<Button variant="ghost" size="icon" class="nav-prev absolute top-1/2 left-4 z-10 -translate-y-1/2 rounded-full text-white hover:bg-white/20 h-12 w-12" onclick={goToPrevious} aria-label="Previous media">
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-6">
					<polyline points="15 18 9 12 15 6" />
				</svg>
			</Button>
		{/if}

		{#if !editing && !tagEditor && allMedia.length > 1 && currentIndex < allMedia.length - 1}
			<Button variant="ghost" size="icon" class="nav-next absolute top-1/2 right-4 z-10 -translate-y-1/2 rounded-full text-white hover:bg-white/20 h-12 w-12" onclick={goToNext} aria-label="Next media">
				<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-6">
					<polyline points="9 18 15 12 9 6" />
				</svg>
			</Button>
		{/if}

		<div class="lightbox-content" class:editing>
			{#snippet attachFileInput()}
				<input
					bind:this={attachInput}
					type="file"
					accept="image/jpeg,image/png,image/gif,image/webp,image/tiff,.tif,.tiff,application/pdf"
					class="sr-only"
					tabindex="-1"
					aria-hidden="true"
					onchange={attachFile}
				/>
			{/snippet}

			<div class="media-container">
				{#if !shownFile}
					<div class="document-preview">
						{#if fileError}
							<ActionError message={fileError} action={{ label: 'Retry', onclick: retryFiles }} />
						{:else}
							<p class="reference-note" role="status">Loading file...</p>
						{/if}
					</div>
				{:else if !shownFile.has_content}
					<div class="document-preview">
						<svg class="document-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
							<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
							<polyline points="14 2 14 8 20 8" />
						</svg>
						{#if shownPath}
							<p class="document-name">{shownPath}</p>
						{/if}
						<p class="reference-note">File not stored. This item only records where it was.</p>
						<!-- Mainline only: the attach operation takes no branch scope. -->
						{#if onFirstFile && can('editor') && !activeBranch.id}
							<div class="attach-action">
								{@render attachFileInput()}
								<Button
									variant="outline"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									aria-disabled={attaching}
									onclick={() => !attaching && attachInput?.click()}
									>{attaching ? 'Attaching…' : 'Attach file'}</Button
								>
								{#if attachError}
									<p class="mark-error" role="alert">{attachError}</p>
								{/if}
							</div>
						{/if}
					</div>
				{:else if fileMissing}
					<div class="document-preview" role="status">
						<svg class="document-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
							<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
							<polyline points="14 2 14 8 20 8" />
						</svg>
						<p class="document-name">{currentMedia.filename}</p>
						<p class="reference-note">
							The file is missing from the server. This item and its details are kept.
							{#if can('editor')}Uploading the same file again, to any record, brings it back.{/if}
						</p>
					</div>
				{:else if isBrowserImage(shownFile.mime_type)}
					<!-- A new element for each file, so that the last one is not shown while the next loads. -->
					{#key fileIndex}
						<img
							onerror={() => (onFirstFile ? checkFile(currentMedia.id) : loadFiles())}
							bind:this={imageEl}
							src={contentUrl}
							alt={shownLabel}
							class="media-image"
						/>
					{/key}
					{#if tagEditor && imageEl}
						<PhotoTagOverlay img={imageEl} editor={tagEditor} />
					{:else if onFirstFile && showTags && imageEl && shownTags.length > 0}
						<PhotoTagLabels img={imageEl} tags={shownTags} onNavigate={onClose} />
					{/if}
				{:else if shownFile.mime_type === 'application/pdf'}
					<div class="document-preview">
						<svg class="document-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
							<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
							<polyline points="14 2 14 8 20 8" />
							<line x1="16" y1="13" x2="8" y2="13" />
							<line x1="16" y1="17" x2="8" y2="17" />
							<polyline points="10 9 9 9 8 9" />
						</svg>
						<p class="document-name">{shownFile.filename}</p>
						<Button
							href={contentUrl}
							target="_blank"
							rel="noopener noreferrer"
						>
							<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
								<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
								<polyline points="7 10 12 15 17 10" />
								<line x1="12" y1="15" x2="12" y2="3" />
							</svg>
							View PDF
						</Button>
					</div>
				{:else}
					<div class="document-preview">
						<!-- A file the browser cannot draw, such as a TIFF scan, is previewed by its thumbnail (#2038). -->
						{#if shownFile.has_thumbnail}
							<img
								src={api.getMediaThumbnailUrl(currentMedia.id, currentMedia.from_library, fileIndex + 1)}
								alt={shownLabel}
								class="file-thumbnail"
							/>
						{:else}
							<svg class="document-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
								<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
								<polyline points="14 2 14 8 20 8" />
							</svg>
						{/if}
						<p class="document-name">{shownFile.filename}</p>
						<Button
							href={contentUrl}
							download={shownFile.filename}
						>
							<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
								<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
								<polyline points="7 10 12 15 17 10" />
								<line x1="12" y1="15" x2="12" y2="3" />
							</svg>
							Download File
						</Button>
					</div>
				{/if}
			</div>

			<div class="metadata-panel">
				<h3>{mediaLabel(currentMedia)}</h3>

				{#if fileCount > 1 && !editing && !tagEditor}
					<!-- aria-disabled, not disabled, keeps the focus on the button at either end. -->
					<div class="file-pager" role="group" aria-label="Files of this item">
						<Button
							bind:ref={previousFileButton}
							variant="ghost"
							size="icon"
							class="text-white hover:bg-white/20 hover:text-white aria-disabled:opacity-40"
							aria-label="Previous file"
							aria-keyshortcuts="PageUp"
							aria-disabled={onFirstFile}
							onclick={() => goToFile(fileIndex - 1)}
						>
							<ChevronLeft aria-hidden="true" />
						</Button>
						<p aria-live="polite">
							File {fileIndex + 1} of {fileCount}{#if fileTitle}<span class="file-title">{fileTitle}</span>{/if}
						</p>
						<Button
							variant="ghost"
							size="icon"
							class="text-white hover:bg-white/20 hover:text-white aria-disabled:opacity-40"
							aria-label="Next file"
							aria-keyshortcuts="PageDown"
							aria-disabled={fileIndex === fileCount - 1}
							onclick={() => goToFile(fileIndex + 1)}
						>
							<ChevronRight aria-hidden="true" />
						</Button>
					</div>
				{/if}

				<!-- Under the title, so it is in view on a phone, where the panel scrolls (#1550). -->
				{#if can('editor')}
					{#if editing}
						<form class="edit-form" onsubmit={saveEdit} aria-label="Edit details">
							<label class="edit-field">
								<span>Title{#if titleRequired} <span class="required">*</span>{/if}</span>
								<input bind:this={titleInput} type="text" bind:value={editTitle} required={titleRequired} aria-invalid={titleTooLong ? 'true' : undefined} />
							</label>
							{#if titleTooLong}
								<p class="mark-error" role="alert">{titleTooLong}</p>
							{/if}
							<label class="edit-field">
								<span>Description</span>
								<textarea bind:value={editDescription} rows="3"></textarea>
							</label>
							<label class="edit-field">
								<span>Type</span>
								<select bind:value={editMediaType}>
									{#if !editMediaType}
										<option value="" disabled>Not set</option>
									{/if}
									{#each MEDIA_TYPE_OPTIONS as option (option.value)}
										<option value={option.value}>{option.label}</option>
									{/each}
								</select>
							</label>
							{#if editError}
								<p class="mark-error" role="alert">{editError}</p>
							{/if}
							<div class="edit-buttons">
								<!-- Light on the dark panel, where the default fill would not show. -->
								<Button
									type="submit"
									size="sm"
									class="bg-white text-slate-900 hover:bg-white/90"
									aria-disabled={saving}
									disabled={titleMissing || !!titleTooLong}
									>{saving ? 'Saving…' : retrySave ? 'Try again' : 'Save'}</Button
								>
								<Button
									type="button"
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									disabled={saving}
									onclick={stopEdit}>Cancel</Button
								>
							</div>
						</form>
					{/if}
					<div class="privacy-action">
						<!-- One row, so the panel's 200px on a phone still shows Mark private (#1550). -->
						<div class="detail-buttons">
							{#if !editing && !tagEditor}
								<Button
									bind:ref={editButton}
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									onclick={startEdit}>Edit details</Button
								>
							{/if}
							<Button
								variant="outline"
								size="sm"
								class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
								aria-disabled={marking}
								onclick={() => setPrivate(!currentMedia.private)}
								>{currentMedia.private ? 'Unmark private' : 'Mark private'}</Button
							>
							<!-- After Mark private, which a phone keeps in view (#1550). Done waits for the box being edited to be saved or cancelled. -->
							{#if canTag && !editing && !tagEditor?.draft}
								<Button
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									onclick={() => (tagEditor ? (tagEditor = null) : startTagging())}
									>{tagEditor ? 'Done tagging' : 'Tag people'}</Button
								>
							{/if}
							{#if canChooseProfile && !editing && !tagEditor}
								<Button
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									aria-disabled={choosingProfile}
									onclick={() => setProfilePhoto(!currentMedia.profile_photo)}
									>{currentMedia.profile_photo ? 'Clear profile photo' : 'Make profile photo'}</Button
								>
							{/if}
							{#if canEditPhoto && !editing && !tagEditor}
								<Button
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									onclick={() => onEditPhoto?.(currentMedia)}>Edit photo</Button
								>
							{/if}
							<!-- The file shown is the server's own folder's; one attached here replaces it (ADR-020 §7). -->
							{#if canReplaceLibraryFile && !editing && !tagEditor}
								{@render attachFileInput()}
								<Button
									variant="outline"
									size="sm"
									class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
									aria-disabled={attaching}
									onclick={() => !attaching && attachInput?.click()}
									>{attaching ? 'Attaching…' : 'Attach file'}</Button
								>
							{/if}
						</div>
						{#if canReplaceLibraryFile && attachError}
							<p class="mark-error" role="alert">{attachError}</p>
						{/if}
						{#if profileError}
							<p class="mark-error" role="alert">{profileError}</p>
						{/if}
						{#if markError}
							<p class="mark-error" role="alert">{markError}</p>
						{/if}
						{#if retryMark !== null}
							<Button
								variant="outline"
								size="sm"
								class="border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
								aria-disabled={marking}
								onclick={() => retryMark !== null && setPrivate(retryMark)}
								>{retryMark ? 'Try again: mark private' : 'Try again: unmark private'}</Button
							>
						{/if}
					</div>
					{#if tagEditor}
						<PhotoTagPanel editor={tagEditor} />
					{/if}
				{/if}

				{#if !editing && !tagEditor}
					<MediaLinks
						media={currentMedia}
						onNavigate={onClose}
						{onUpdate}
						onDeleted={onDelete}
						bind:confirming={confirmingDelete}
					/>
				{/if}

				{#if onFirstFile && !tagEditor && shownTags.length > 0}
					<Button
						variant="outline"
						size="sm"
						class="mb-4 border-white/40 bg-transparent text-white hover:bg-white/20 hover:text-white"
						aria-pressed={showTags}
						onclick={() => (showTags = !showTags)}>{showTags ? 'Hide names' : 'Show names'}</Button
					>
				{/if}

				{#if currentMedia.description && !editing}
					<p class="description">{currentMedia.description}</p>
				{/if}

				<dl class="metadata-list">
					{#if shownFile?.has_content}
						<dt>Filename</dt>
						<dd>{shownFile.filename}</dd>

						<dt>Size</dt>
						<dd>{formatFileSize(shownFile.file_size)}</dd>
					{:else if shownFile}
						<dt>File</dt>
						<dd>Not stored (reference only)</dd>
					{/if}

					{#if currentMedia.media_type}
						<dt>Type</dt>
						<dd class="capitalize">{currentMedia.media_type}</dd>
					{/if}

					<dt>{referenceOnly || currentMedia.from_library ? 'Imported' : 'Uploaded'}</dt>
					<dd>{formatDate(currentMedia.created_at)}</dd>

					<dt>Privacy</dt>
					<dd>{currentMedia.private ? 'Private: viewers and visitors do not see it' : 'Not private'}</dd>
				</dl>

				{#if allMedia.length > 1}
					<div class="media-counter">
						{currentIndex + 1} of {allMedia.length}
					</div>
				{/if}
			</div>
		</div>
	</Dialog.Content>
</Dialog.Root>

<ConfirmDialog
	bind:open={discardOpen}
	title={DISCARD_EDITS_PROMPT}
	description="The changes you made in this form will be lost."
	confirmLabel="Discard"
	cancelLabel="Keep editing"
	onconfirm={onClose}
/>

<style>
.lightbox-content {
		display: flex;
		gap: 2rem;
		width: 100%;
		height: 100%;
		padding: 2rem;
	}

	.media-container {
		/* The tag layer is placed over the photo inside it. */
		position: relative;
		flex: 1;
		display: flex;
		align-items: center;
		justify-content: center;
		min-width: 0;
	}

	.media-image {
		max-width: 100%;
		max-height: calc(90vh - 4rem);
		object-fit: contain;
		border-radius: 4px;
	}

	.document-preview {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		padding: 3rem;
		background: rgba(255, 255, 255, 0.05);
		border-radius: 8px;
		text-align: center;
	}

	.document-icon {
		width: 4rem;
		height: 4rem;
		color: #94a3b8;
		margin-bottom: 1rem;
	}

	.file-thumbnail {
		max-width: 100%;
		max-height: 60vh;
		border-radius: 0.25rem;
		margin-bottom: 1rem;
	}

	.document-name {
		color: white;
		font-size: 1rem;
		margin: 0 0 1.5rem;
		word-break: break-word;
	}

	.reference-note {
		color: white;
		font-size: 0.875rem;
		margin: 0;
		max-width: 28rem;
	}

	.metadata-panel {
		width: 280px;
		flex-shrink: 0;
		background: rgba(255, 255, 255, 0.05);
		border-radius: 8px;
		padding: 1.5rem;
		color: white;
		overflow-y: auto;
	}

	.metadata-panel h3 {
		margin: 0 0 0.75rem;
		/* Not break-word: anywhere also narrows the dialog's sizing to fit (#1555). */
		overflow-wrap: anywhere;
		font-size: 1.125rem;
		font-weight: 600;
	}

	.file-pager {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		margin-bottom: 0.75rem;
	}

	.file-pager p {
		margin: 0;
		min-width: 0;
		text-align: center;
		font-size: 0.875rem;
	}

	.file-title {
		display: block;
		overflow-wrap: anywhere;
	}

	.description {
		margin: 0 0 1.5rem;
		color: rgb(255 255 255 / 0.8);
		font-size: 0.875rem;
		line-height: 1.5;
	}

	.metadata-list {
		margin: 0;
		display: grid;
		grid-template-columns: auto 1fr;
		gap: 0.5rem 1rem;
	}

	.metadata-list dt {
		color: rgb(255 255 255 / 0.65);
		font-size: 0.8125rem;
	}

	.metadata-list dd {
		margin: 0;
		font-size: 0.875rem;
		word-break: break-word;
	}

	.capitalize {
		text-transform: capitalize;
	}

	.privacy-action {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 0.5rem;
		margin-bottom: 1rem;
	}

	.edit-form {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		margin-bottom: 1rem;
	}

	.edit-field {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		font-size: 0.8125rem;
	}

	.edit-field input,
	.edit-field textarea,
	.edit-field select {
		width: 100%;
		min-width: 0;
		padding: 0.375rem 0.5rem;
		border: 1px solid rgb(255 255 255 / 0.4);
		border-radius: 6px;
		background: white;
		color: #0f172a;
		font-size: 0.875rem;
	}

	.edit-field textarea {
		resize: vertical;
	}

	.required {
		color: #fecaca;
	}

	.edit-buttons,
	.detail-buttons {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.attach-action {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 0.5rem;
		margin-top: 1.5rem;
	}

	.mark-error {
		margin: 0;
		color: #fecaca;
		font-size: 0.8125rem;
	}

	.media-counter {
		margin-top: 1.5rem;
		padding-top: 1rem;
		border-top: 1px solid rgba(255, 255, 255, 0.1);
		text-align: center;
		color: rgb(255 255 255 / 0.65);
		font-size: 0.875rem;
	}

	@media (max-width: 768px) {
		.lightbox-content {
			flex-direction: column;
			gap: 1rem;
			/* The top keeps a tall image clear of the close button (#1555). */
			padding: 4rem 1rem 1rem;
		}

		/* Shrink a tall image to the space left, rather than push the panel off the dialog. */
		.media-container {
			min-height: 0;
		}

		.media-image {
			max-height: 100%;
		}

		.metadata-panel {
			width: 100%;
			max-height: 200px;
		}

		/* The form needs more than the panel's 200px, so it takes the screen while open. */
		.lightbox-content.editing .media-container {
			display: none;
		}

		.lightbox-content.editing .metadata-panel {
			max-height: none;
			flex: 1;
		}

		.document-preview {
			padding: 1.5rem 1rem;
		}
	}
</style>
