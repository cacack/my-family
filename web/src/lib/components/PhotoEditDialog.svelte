<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type Media } from '#lib/api/client.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { clampBox, type ImageSize, type TagBox } from '#lib/utils/photoTags.svelte.js';
	import { mediaTitleTooLong } from '#lib/utils/mediaTitle.js';
	import {
		editedFilename,
		editedType,
		moveBox,
		renderEdit,
		resizeBox,
		rotateBox,
		rotatedSize,
		squareBox,
		turn,
		wholeBox,
		type QuarterTurns
	} from '#lib/utils/photoEdit.js';

	interface Props {
		open: boolean;
		/** The photo to edit: a picked file's object URL, or an item's content URL. */
		src: string;
		/** The photo's type and file name, which the saved copy's follow. */
		mimeType: string;
		filename: string;
		/** The person the saved copy is added to. */
		personId: string;
		/** The saved copy's title, until the editor changes it. */
		title: string;
		/** Whether the copy starts marked private: a private original's does, as does one another record owns. */
		private?: boolean;
		/** Where the crop starts, in the photo's own pixels: the person's face box in a group photo (#1845). */
		startBox?: { left: number; top: number; width?: number; height?: number };
		/** Called with the saved copy. */
		onSaved: (media: Media) => void;
	}

	let {
		open = $bindable(),
		src,
		mimeType,
		filename,
		personId,
		title: initialTitle,
		private: initialPrivate = false,
		startBox,
		onSaved
	}: Props = $props();

	let title = $state(untrack(() => initialTitle));
	let markPrivate = $state(untrack(() => initialPrivate));
	let makeProfilePhoto = $state(false);
	let saving = $state(false);
	let error: string | null = $state(null);

	let imageEl: HTMLImageElement | undefined = $state();
	let svg: SVGSVGElement | undefined = $state();
	/** The photo's own size, once it has loaded. */
	let natural: ImageSize | null = $state(null);
	let turns: QuarterTurns = $state(0);
	let square = $state(false);
	/** The crop, in the turned photo's pixels. */
	let crop: TagBox = $state({ left: 0, top: 0, width: 1, height: 1 });

	let shown = $derived(natural ? rotatedSize(natural, turns) : null);
	/** The resize handle's side, in the turned photo's pixels. */
	let handle = $derived(shown ? Math.max(shown.width, shown.height) / 30 : 0);
	let titleMissing = $derived(!title.trim());
	let titleTooLong = $derived(mediaTitleTooLong(title));

	/** The crop to start from: the start box when there is one, else the whole photo. */
	function startCrop(image: ImageSize): TagBox {
		if (!startBox) return wholeBox(image);
		return clampBox(
			{
				left: startBox.left,
				top: startBox.top,
				width: startBox.width ?? image.width - startBox.left,
				height: startBox.height ?? image.height - startBox.top
			},
			image
		);
	}

	function handleLoad() {
		if (!imageEl?.naturalWidth || !imageEl.naturalHeight) return;
		natural = { width: imageEl.naturalWidth, height: imageEl.naturalHeight };
		reset();
	}

	function reset() {
		if (!natural) return;
		turns = 0;
		square = false;
		crop = startCrop(natural);
	}

	/** Turn the photo a quarter; the crop turns with it, covering the same part. */
	function rotate(by: 1 | -1) {
		if (!shown) return;
		crop = rotateBox(crop, shown, by);
		turns = turn(turns, by);
	}

	function setSquare(on: boolean) {
		square = on;
		if (on) crop = squareBox(crop);
	}

	/** What a pointer drag is doing, from where, to which crop. */
	let drag: { mode: 'move' | 'resize'; x: number; y: number; box: TagBox } | null = null;

	/** A pointer's place on the turned photo, in its pixels. */
	function point(e: PointerEvent): { x: number; y: number } {
		const rect = svg!.getBoundingClientRect();
		return {
			x: ((e.clientX - rect.left) * shown!.width) / (rect.width || 1),
			y: ((e.clientY - rect.top) * shown!.height) / (rect.height || 1)
		};
	}

	function begin(e: PointerEvent, mode: 'move' | 'resize') {
		if (e.button !== 0 || !shown || saving) return;
		e.preventDefault();
		e.stopPropagation();
		drag = { mode, ...point(e), box: { ...crop } };
		svg?.setPointerCapture?.(e.pointerId);
	}

	function follow(e: PointerEvent) {
		if (!drag || !shown) return;
		const { x, y } = point(e);
		const dx = x - drag.x;
		const dy = y - drag.y;
		crop =
			drag.mode === 'move'
				? moveBox(drag.box, drag.box.left + dx, drag.box.top + dy, shown)
				: resizeBox(drag.box, drag.box.width + dx, drag.box.height + dy, shown, square);
	}

	function end(e: PointerEvent) {
		if (!drag) return;
		drag = null;
		svg?.releasePointerCapture?.(e.pointerId);
	}

	/** Arrow keys move the crop; with Shift they resize it. A step is a hundredth of the photo. */
	function handleKeydown(e: KeyboardEvent) {
		if (!shown) return;
		const step = {
			x: Math.max(1, Math.round(shown.width / 100)),
			y: Math.max(1, Math.round(shown.height / 100))
		};
		const deltas: Record<string, [number, number]> = {
			ArrowLeft: [-step.x, 0],
			ArrowRight: [step.x, 0],
			ArrowUp: [0, -step.y],
			ArrowDown: [0, step.y]
		};
		const delta = deltas[e.key];
		if (!delta) return;
		e.preventDefault();
		const [dx, dy] = delta;
		crop = e.shiftKey
			? resizeBox(crop, crop.width + dx, crop.height + dy, shown, square)
			: moveBox(crop, crop.left + dx, crop.top + dy, shown);
	}

	/**
	 * Draw the turned, cropped photo and upload it as a new item of the
	 * person (#1924): the original and its file are left as they are.
	 */
	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (saving || titleMissing || titleTooLong || !natural || !imageEl) return;
		saving = true;
		error = null;
		try {
			const type = editedType(mimeType);
			const canvas = document.createElement('canvas');
			renderEdit(canvas, imageEl, natural, turns, crop);
			const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, type, 0.92));
			if (!blob) throw new Error('This browser could not save the edited photo');
			const file = new File([blob], editedFilename(filename, type), { type });
			const media = await api.uploadPersonMedia(personId, file, title.trim(), undefined, 'photo', {
				private: markPrivate,
				profilePhoto: makeProfilePhoto
			});
			onSaved(media);
			open = false;
		} catch (e) {
			error = (e as { message?: string }).message || 'Failed to save the edited photo';
		} finally {
			saving = false;
		}
	}

	/** The photo's display box inside the turned frame, as percentages of the frame. */
	let photoStyle = $derived.by(() => {
		if (!shown || turns % 2 === 0) return { width: '100%', height: '100%' };
		return {
			width: `${(shown.height / shown.width) * 100}%`,
			height: `${(shown.width / shown.height) * 100}%`
		};
	});
</script>

<Dialog.Root bind:open>
	<Dialog.Content
		class="sm:max-w-3xl max-h-[95dvh] overflow-y-auto"
		onInteractOutside={(e) => saving && e.preventDefault()}
		onEscapeKeydown={(e) => saving && e.preventDefault()}
		showCloseButton={!saving}
	>
		<Dialog.Header>
			<Dialog.Title>Edit photo</Dialog.Title>
			<Dialog.Description>
				Crop and rotate the photo, then save it as a new photo of this person. The original is not changed.
			</Dialog.Description>
		</Dialog.Header>

		<form class="photo-edit" onsubmit={save} aria-label="Edit photo">
			<div class="toolbar" role="group" aria-label="Crop and rotate">
				<Button type="button" variant="outline" size="sm" disabled={!natural} onclick={() => rotate(-1)}>
					Rotate left
				</Button>
				<Button type="button" variant="outline" size="sm" disabled={!natural} onclick={() => rotate(1)}>
					Rotate right
				</Button>
				<Button type="button" variant="outline" size="sm" aria-pressed={!square} disabled={!natural} onclick={() => setSquare(false)}>
					Free crop
				</Button>
				<Button type="button" variant="outline" size="sm" aria-pressed={square} disabled={!natural} onclick={() => setSquare(true)}>
					Square crop
				</Button>
				<Button type="button" variant="ghost" size="sm" disabled={!natural} onclick={reset}>Reset</Button>
			</div>

			<div class="stage">
				<div
					class="frame"
					style:aspect-ratio={shown ? `${shown.width} / ${shown.height}` : '4 / 3'}
					style:width={shown ? `min(100%, calc(55dvh * ${shown.width / shown.height}))` : '100%'}
				>
					<img
						bind:this={imageEl}
						{src}
						alt={initialTitle}
						class="photo"
						style:width={photoStyle.width}
						style:height={photoStyle.height}
						style:transform="translate(-50%, -50%) rotate({turns * 90}deg)"
						onload={handleLoad}
						onerror={() => (error = 'The photo could not be loaded')}
					/>
					{#if shown}
						<!-- svelte-ignore a11y_no_static_element_interactions -->
						<svg
							bind:this={svg}
							class="crop-layer"
							viewBox="0 0 {shown.width} {shown.height}"
							preserveAspectRatio="none"
							onpointermove={follow}
							onpointerup={end}
							onpointercancel={end}
						>
							<!-- What the crop leaves out is dimmed: the live preview of the saved photo. -->
							<path
								class="shade"
								fill-rule="evenodd"
								d="M0 0H{shown.width}V{shown.height}H0Z M{crop.left} {crop.top}h{crop.width}v{crop.height}h{-crop.width}Z"
							/>
							<!-- An application, as the face box is: the arrow keys belong to it. -->
							<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
							<rect
								class="crop-box"
								x={crop.left}
								y={crop.top}
								width={crop.width}
								height={crop.height}
								vector-effect="non-scaling-stroke"
								tabindex="0"
								role="application"
								aria-roledescription="crop box"
								aria-label="Crop at {crop.left}, {crop.top}, {crop.width} by {crop.height} pixels. Arrow keys move it; Shift and arrow keys resize it."
								onkeydown={handleKeydown}
								onpointerdown={(e) => begin(e, 'move')}
							/>
							<rect
								class="crop-handle"
								x={crop.left + crop.width - handle / 2}
								y={crop.top + crop.height - handle / 2}
								width={handle}
								height={handle}
								vector-effect="non-scaling-stroke"
								aria-hidden="true"
								onpointerdown={(e) => begin(e, 'resize')}
							/>
						</svg>
					{/if}
				</div>
			</div>
			{#if natural}
				<p class="size-note" aria-live="polite">Saved photo: {crop.width} by {crop.height} pixels</p>
			{/if}

			<label class="field">
				<span>Title <span class="required">*</span></span>
				<input type="text" bind:value={title} required aria-invalid={titleTooLong ? 'true' : undefined} />
			</label>
			{#if titleTooLong}
				<p class="error" role="alert">{titleTooLong}</p>
			{/if}
			<label class="check">
				<input type="checkbox" bind:checked={makeProfilePhoto} />
				Make it this person's profile photo
			</label>
			<label class="check">
				<input type="checkbox" bind:checked={markPrivate} />
				Mark private
			</label>

			{#if error}
				<p class="error" role="alert">{error}</p>
			{/if}

			<Dialog.Footer>
				<Button type="button" variant="outline" disabled={saving} onclick={() => (open = false)}>Cancel</Button>
				<Button type="submit" disabled={titleMissing || !!titleTooLong || !natural} aria-disabled={saving}>
					{saving ? 'Saving…' : 'Save as new photo'}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<style>
	.photo-edit {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		min-width: 0;
	}

	.toolbar {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.stage {
		display: flex;
		justify-content: center;
		background: #0f172a;
		border-radius: 6px;
		padding: 0.5rem;
	}

	.frame {
		position: relative;
		max-width: 100%;
		overflow: hidden;
	}

	.photo {
		position: absolute;
		left: 50%;
		top: 50%;
		max-width: none;
		user-select: none;
		pointer-events: none;
	}

	.crop-layer {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		/* The browser's own panning and zooming would steal a drag. */
		touch-action: none;
	}

	.shade {
		fill: rgb(0 0 0 / 0.55);
		pointer-events: none;
	}

	.crop-box {
		fill: transparent;
		stroke: #facc15;
		stroke-width: 3px;
		cursor: move;
	}

	.crop-box:focus-visible {
		outline: none;
		stroke: #fde047;
		stroke-dasharray: 6 3;
	}

	.crop-handle {
		fill: #facc15;
		stroke: #000;
		stroke-width: 1px;
		cursor: nwse-resize;
	}

	.size-note {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		font-size: 0.875rem;
	}

	.field input {
		padding: 0.375rem 0.5rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.check {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.875rem;
	}

	.required,
	.error {
		color: #dc2626;
	}

	.error {
		margin: 0;
		font-size: 0.875rem;
	}
</style>
