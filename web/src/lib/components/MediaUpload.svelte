<script lang="ts" module>
	/** The record kinds that own media, each of which takes an upload (#1538). */
	export type MediaOwnerType = 'person' | 'family' | 'source';
</script>

<script lang="ts">
	import { api, BROWSER_IMAGE_TYPES, isStaleVersion, type Media, type MediaType } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import ConflictError from './ConflictError.svelte';
	import PhotoEditDialog from './PhotoEditDialog.svelte';
	import { UPLOAD_MEDIA_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';
	import { mediaTitleTooLong } from '#lib/utils/mediaTitle.js';
	import { getAppConfig } from '#lib/stores/appConfig.svelte.js';

	interface Props {
		ownerType: MediaOwnerType;
		ownerId: string;
		onUpload?: (media: Media) => void;
	}

	let { ownerType, ownerId, onUpload }: Props = $props();

	type Uploader = (...args: Parameters<typeof api.uploadPersonMedia>) => Promise<Media>;
	const uploaders = {
		person: (...args) => api.uploadPersonMedia(...args),
		family: (...args) => api.uploadFamilyMedia(...args),
		source: (...args) => api.uploadSourceMedia(...args)
	} satisfies Record<MediaOwnerType, Uploader>;

	let file: File | null = $state(null);
	let title = $state('');
	let titleTooLong = $derived(mediaTitleTooLong(title));
	let description = $state('');
	let mediaType: MediaType = $state('photo');
	let dragOver = $state(false);
	let uploading = $state(false);
	let error: string | null = $state(null);
	let success = $state(false);

	// Conflict retry state
	let conflictError = $state(false);
	let retryAction: (() => Promise<void>) | null = $state(null);
	let retrying = $state(false);

	/** The server's upload limit (#1866), in bytes and as shown in megabytes. */
	let maxFileSize = $derived(getAppConfig().media_max_file_size);
	let maxFileSizeMB = $derived(maxFileSize === null ? null : Math.floor(maxFileSize / 1024 / 1024));
	/** TIFF scans upload too, but a browser cannot draw them to edit (#2038). */
	const ALLOWED_IMAGE_TYPES = [...BROWSER_IMAGE_TYPES, 'image/tiff'];
	const ALLOWED_DOCUMENT_TYPES = [
		'application/pdf',
		'application/msword',
		'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
		'text/plain'
	];
	const ALLOWED_TYPES = [...ALLOWED_IMAGE_TYPES, ...ALLOWED_DOCUMENT_TYPES];

	/**
	 * The file's type. Some systems report no type, or image/x-tiff, for a TIFF,
	 * so its extension decides then (#2087); the server checks the content.
	 */
	function fileType(f: File): string {
		const unrecognized = f.type === '' || f.type === 'image/x-tiff';
		return unrecognized && /\.tiff?$/i.test(f.name) ? 'image/tiff' : f.type;
	}

	/** The picked photo's object URL while it is open in the edit dialog (#1924). */
	let editUrl: string | null = $state(null);
	let editOpen = $state(false);
	/** A person's photo can be cropped and rotated before it is saved (#1924). */
	let canEdit = $derived(ownerType === 'person' && isEditableImage(file));

	function isEditableImage(f: File | null): boolean {
		// Only an image a browser can draw can be cropped and rotated.
		return !!f && BROWSER_IMAGE_TYPES.includes(fileType(f));
	}

	function validateFile(f: File): string | null {
		// Until the server's limit is known, the server alone checks the size (#1866).
		if (maxFileSize !== null && f.size > maxFileSize) {
			return `File is too large. Maximum size is ${maxFileSizeMB}MB. Your file is ${(f.size / 1024 / 1024).toFixed(1)}MB.`;
		}
		if (!ALLOWED_TYPES.includes(fileType(f))) {
			return 'File type not supported. Please upload an image (JPEG, PNG, GIF, WebP, TIFF) or document (PDF, Word, TXT).';
		}
		return null;
	}

	function handleFileSelect(e: Event) {
		const input = e.target as HTMLInputElement;
		if (input.files && input.files.length > 0) {
			selectFile(input.files[0]);
		}
	}

	function selectFile(f: File) {
		error = null;
		success = false;
		const validationError = validateFile(f);
		if (validationError) {
			error = validationError;
			file = null;
			return;
		}
		file = f;
		// Auto-set title to filename without extension if empty
		if (!title) {
			title = f.name.replace(/\.[^/.]+$/, '');
		}
		// Auto-detect media type based on file type
		if (ALLOWED_IMAGE_TYPES.includes(fileType(f))) {
			mediaType = 'photo';
		} else {
			mediaType = 'document';
		}
	}

	function handleDrop(e: DragEvent) {
		e.preventDefault();
		dragOver = false;
		if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
			selectFile(e.dataTransfer.files[0]);
		}
	}

	function handleDragOver(e: DragEvent) {
		e.preventDefault();
		dragOver = true;
	}

	function handleDragLeave() {
		dragOver = false;
	}

	function removeFile() {
		file = null;
		title = '';
		description = '';
		mediaType = 'photo';
		error = null;
		success = false;
	}

	async function uploadFile() {
		if (!file || !title.trim() || titleTooLong) return;

		uploading = true;
		error = null;
		success = false;

		try {
			const media = await uploaders[ownerType](
				ownerId,
				file,
				title.trim(),
				description.trim() || undefined,
				mediaType
			);
			success = true;
			conflictError = false;
			onUpload?.(media);
			// Reset form for next upload
			file = null;
			title = '';
			description = '';
			mediaType = 'photo';
		} catch (e) {
			if (isStaleVersion(e)) {
				conflictError = true;
				retryAction = () => uploadFile();
			} else {
				error = (e as { message?: string }).message || 'Upload failed. Please try again.';
			}
		} finally {
			uploading = false;
		}
	}

	function openEditor() {
		if (!file) return;
		editUrl = URL.createObjectURL(file);
		editOpen = true;
	}

	// The object URL is let go once the dialog closes.
	$effect(() => {
		if (editOpen || !editUrl) return;
		URL.revokeObjectURL(editUrl);
		editUrl = null;
	});

	/** The edited photo was saved in place of the one picked, which is not uploaded. */
	function handleEdited(media: Media) {
		editOpen = false;
		onUpload?.(media);
		removeFile();
		success = true;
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

	function formatFileSize(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
	}
</script>

<div class="media-upload">
	<h3>Upload Media</h3>

	<div
		class="dropzone"
		class:dragover={dragOver}
		class:has-file={file !== null}
		ondrop={handleDrop}
		ondragover={handleDragOver}
		ondragleave={handleDragLeave}
		role="region"
		aria-label={file ? `Selected file: ${file.name}` : 'File drop zone - drag and drop files here or use the browse button'}
	>
		{#if file}
			<div class="file-info">
				<svg class="file-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					{#if ALLOWED_IMAGE_TYPES.includes(fileType(file))}
						<rect x="3" y="3" width="18" height="18" rx="2" ry="2" />
						<circle cx="8.5" cy="8.5" r="1.5" />
						<polyline points="21 15 16 10 5 21" />
					{:else}
						<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
						<polyline points="14 2 14 8 20 8" />
					{/if}
				</svg>
				<div class="file-details">
					<span class="file-name">{file.name}</span>
					<span class="file-size">{formatFileSize(file.size)}</span>
				</div>
				<Button variant="destructive" size="icon-xs" onclick={removeFile} type="button" aria-label="Remove file">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="size-4">
						<line x1="18" y1="6" x2="6" y2="18" />
						<line x1="6" y1="6" x2="18" y2="18" />
					</svg>
				</Button>
			</div>
		{:else}
			<svg class="upload-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
				<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
				<polyline points="17 8 12 3 7 8" />
				<line x1="12" y1="3" x2="12" y2="15" />
			</svg>
			<p class="dropzone-text">Drag and drop a file here, or</p>
			<label class="file-label">
				<input
					type="file"
					accept="image/jpeg,image/png,image/gif,image/webp,image/tiff,.tif,.tiff,.pdf,.doc,.docx,.txt"
					onchange={handleFileSelect}
					hidden
				/>
				Browse Files
			</label>
			<p class="dropzone-hint">
				Images, PDFs, and documents{maxFileSizeMB === null ? '' : ` up to ${maxFileSizeMB}MB`}
			</p>
		{/if}
	</div>

	{#if file}
		<div class="upload-form">
			<label class="form-field">
				<span class="field-label">Title <span class="required">*</span></span>
				<input
					type="text"
					bind:value={title}
					placeholder="Enter a title for this media"
					required
					aria-invalid={titleTooLong ? 'true' : undefined}
				/>
			</label>
			{#if titleTooLong}
				<div class="message error-message" role="alert">{titleTooLong}</div>
			{/if}

			<label class="form-field">
				<span class="field-label">Description</span>
				<textarea bind:value={description} placeholder="Optional description" rows="2"></textarea>
			</label>

			<label class="form-field">
				<span class="field-label">Type</span>
				<select bind:value={mediaType}>
					{#each UPLOAD_MEDIA_TYPE_OPTIONS as option (option.value)}
						<option value={option.value}>{option.label}</option>
					{/each}
				</select>
			</label>

			<div class="upload-buttons">
				<Button
					onclick={uploadFile}
					disabled={uploading || !title.trim() || !!titleTooLong}
				>
					{#if uploading}
						<span class="spinner"></span>
						Uploading...
					{:else}
						Upload
					{/if}
				</Button>
				{#if canEdit}
					<Button variant="outline" onclick={openEditor} disabled={uploading}>Edit photo</Button>
				{/if}
			</div>
		</div>
	{/if}

	{#if editUrl && file}
		<PhotoEditDialog
			bind:open={editOpen}
			src={editUrl}
			mimeType={file.type}
			filename={file.name}
			personId={ownerId}
			title={title.trim() || file.name}
			onSaved={handleEdited}
		/>
	{/if}

	{#if conflictError}
		<ConflictError onRetry={handleRetry} {retrying} />
	{:else if error}
		<div class="message error-message" role="alert">{error}</div>
	{/if}

	{#if success}
		<div class="message success-message" role="status" aria-live="polite">Media uploaded successfully!</div>
	{/if}
</div>

<style>
	.media-upload {
		background: #f8fafc;
		border-radius: 8px;
		padding: 1rem;
		margin-bottom: 1.5rem;
	}

	h3 {
		margin: 0 0 1rem;
		font-size: 0.9375rem;
		font-weight: 600;
		color: #475569;
	}

	.dropzone {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		padding: 2rem;
		border: 2px dashed #cbd5e1;
		border-radius: 8px;
		background: white;
		transition: all 0.2s;
		cursor: pointer;
	}

	.dropzone.dragover {
		border-color: #3b82f6;
		background: #eff6ff;
	}

	.dropzone.has-file {
		padding: 1rem;
		cursor: default;
	}

	.upload-icon {
		width: 2.5rem;
		height: 2.5rem;
		color: var(--color-text-muted);
		margin-bottom: 0.75rem;
	}

	.dropzone-text {
		margin: 0 0 0.5rem;
		color: var(--color-text-muted);
		font-size: 0.875rem;
	}

	.dropzone-hint {
		margin: 0.5rem 0 0;
		color: var(--color-text-muted);
		font-size: 0.75rem;
	}

	:global(body.high-contrast) .dropzone-hint {
		color: var(--color-text-muted);
	}

	.file-label {
		display: inline-block;
		padding: 0.5rem 1rem;
		background: white;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		font-size: 0.875rem;
		font-weight: 500;
		color: #475569;
		cursor: pointer;
		transition: all 0.15s;
	}

	.file-label:hover {
		background: #f1f5f9;
		border-color: #94a3b8;
	}

	.file-info {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		width: 100%;
	}

	.file-icon {
		width: 2rem;
		height: 2rem;
		color: #3b82f6;
		flex-shrink: 0;
	}

	.file-details {
		flex: 1;
		min-width: 0;
	}

	.file-name {
		display: block;
		font-weight: 500;
		color: #1e293b;
		font-size: 0.875rem;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.file-size {
		color: var(--color-text-muted);
		font-size: 0.75rem;
	}

.upload-buttons {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-top: 0.5rem;
	}

	.upload-form {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		margin-top: 1rem;
	}

	.form-field {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
	}

	.field-label {
		font-size: 0.8125rem;
		font-weight: 500;
		color: #475569;
	}

	.required {
		color: #dc2626;
	}

	input[type="text"],
	textarea,
	select {
		padding: 0.5rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		background: white;
	}

	input[type="text"]:focus,
	textarea:focus,
	select:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	textarea {
		resize: vertical;
	}

	.spinner {
		width: 1rem;
		height: 1rem;
		border: 2px solid rgba(255, 255, 255, 0.3);
		border-top-color: white;
		border-radius: 50%;
		animation: spin 0.6s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	.message {
		margin-top: 0.75rem;
		padding: 0.625rem 0.875rem;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.error-message {
		background: #fef2f2;
		color: #dc2626;
		border: 1px solid #fecaca;
	}

	.success-message {
		background: #f0fdf4;
		color: #166534;
		border: 1px solid #86efac;
	}
</style>
