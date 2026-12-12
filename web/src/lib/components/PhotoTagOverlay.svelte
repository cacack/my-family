<script lang="ts">
	import { untrack } from 'svelte';
	import { tagBox, tagLabel, type TagBox, type PhotoTagEditor } from '#lib/utils/photoTags.svelte.js';

	interface Props {
		/** The photo the boxes are drawn on; the layer covers it exactly. */
		img: HTMLImageElement;
		editor: PhotoTagEditor;
	}

	let { img, editor }: Props = $props();

	/** Where the photo sits in its container, in screen pixels. */
	let frame = $state({ left: 0, top: 0, width: 0, height: 0 });
	let svg: SVGSVGElement | undefined = $state();
	let draftEl: SVGRectElement | undefined = $state();

	/**
	 * Follow the photo's place on screen, and read its original size once it
	 * has loaded. Only the layer's placement follows the screen: the boxes are
	 * in the image's own pixels (the viewBox), so a resize leaves them alone.
	 */
	$effect(() => {
		const measure = () => {
			frame = { left: img.offsetLeft, top: img.offsetTop, width: img.offsetWidth, height: img.offsetHeight };
			if (img.naturalWidth > 0 && img.naturalHeight > 0) {
				editor.image = { width: img.naturalWidth, height: img.naturalHeight };
			}
		};
		measure();
		img.addEventListener('load', measure);
		window.addEventListener('resize', measure);
		const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
		observer?.observe(img);
		return () => {
			img.removeEventListener('load', measure);
			window.removeEventListener('resize', measure);
			observer?.disconnect();
		};
	});

	// A box just drawn, added or picked takes the focus, so the keyboard can move it.
	$effect(() => {
		if (editor.draft) untrack(() => draftEl?.focus());
	});

	let image = $derived(editor.image);
	/** A screen pixel in image pixels, for marks that should look the same size at any zoom. */
	let pixel = $derived(image && frame.width > 0 ? image.width / frame.width : 1);
	let others = $derived(editor.tags.filter((t) => t.id !== editor.draft?.tag?.id));

	/** What a pointer drag is doing, from where, to which box. */
	let drag: { mode: 'draw' | 'move' | 'resize'; x: number; y: number; box: TagBox; drawn?: boolean } | null =
		null;

	/** A pointer's place on the photo, in image pixels, kept inside the image. */
	function point(e: PointerEvent): { x: number; y: number } {
		const rect = svg!.getBoundingClientRect();
		const size = image!;
		const x = ((e.clientX - rect.left) * size.width) / (rect.width || 1);
		const y = ((e.clientY - rect.top) * size.height) / (rect.height || 1);
		return { x: Math.min(Math.max(x, 0), size.width), y: Math.min(Math.max(y, 0), size.height) };
	}

	function begin(e: PointerEvent, mode: 'draw' | 'move' | 'resize') {
		if (e.button !== 0 || !image || editor.saving) return;
		// A drawn box would replace the one being edited; keep unsaved changes.
		if (mode === 'draw' && (editor.dirty || !editor.ready)) return;
		e.preventDefault();
		e.stopPropagation();
		const { x, y } = point(e);
		drag = { mode, x, y, box: { ...(editor.draft?.box ?? { left: x, top: y, width: 0, height: 0 }) } };
		svg?.setPointerCapture?.(e.pointerId);
	}

	function follow(e: PointerEvent) {
		if (!drag) return;
		const { x, y } = point(e);
		const dx = x - drag.x;
		const dy = y - drag.y;
		if (drag.mode === 'move') {
			editor.moveTo(drag.box.left + dx, drag.box.top + dy);
		} else if (drag.mode === 'resize') {
			editor.resizeTo(drag.box.width + dx, drag.box.height + dy);
		} else if (Math.abs(dx) >= 1 && Math.abs(dy) >= 1) {
			const box = { left: Math.min(x, drag.x), top: Math.min(y, drag.y), width: Math.abs(dx), height: Math.abs(dy) };
			// The drag's first pixel each way starts a new box; the rest sizes it.
			if (drag.drawn) editor.setBox(box);
			else editor.startNew(box);
			drag.drawn = true;
		}
	}

	function end(e: PointerEvent) {
		if (!drag) return;
		drag = null;
		svg?.releasePointerCapture?.(e.pointerId);
	}

	/** Arrow keys move the box; with Shift they resize it. A step is a hundredth of the photo. */
	function handleKeydown(e: KeyboardEvent) {
		if (!image) return;
		const step = { x: Math.max(1, Math.round(image.width / 100)), y: Math.max(1, Math.round(image.height / 100)) };
		const deltas: Record<string, [number, number]> = {
			ArrowLeft: [-step.x, 0],
			ArrowRight: [step.x, 0],
			ArrowUp: [0, -step.y],
			ArrowDown: [0, step.y]
		};
		const delta = deltas[e.key];
		if (!delta) return;
		// Not the lightbox's previous and next photo.
		e.preventDefault();
		e.stopPropagation();
		if (e.shiftKey) editor.resize(...delta);
		else editor.move(...delta);
	}
</script>

{#if image}
	<svg
		bind:this={svg}
		class="tag-layer"
		style:left="{frame.left}px"
		style:top="{frame.top}px"
		style:width="{frame.width}px"
		style:height="{frame.height}px"
		viewBox="0 0 {image.width} {image.height}"
		preserveAspectRatio="none"
		role="presentation"
		onpointerdown={(e) => begin(e, 'draw')}
		onpointermove={follow}
		onpointerup={end}
		onpointercancel={end}
	>
		{#each others as tag (tag.id)}
			{@const box = tagBox(tag, image)}
			<!-- Picked with a pointer here; the panel's list of names is the keyboard's way in. -->
			<rect
				class="tag-box"
				data-tag-id={tag.id}
				x={box.left}
				y={box.top}
				width={box.width}
				height={box.height}
				vector-effect="non-scaling-stroke"
				aria-hidden="true"
				onpointerdown={(e) => {
					if (e.button !== 0 || editor.dirty || !editor.ready) return;
					e.stopPropagation();
					editor.select(tag);
				}}
			>
				<title>{tagLabel(tag)}</title>
			</rect>
		{/each}
		{#if editor.draft}
			{@const box = editor.draft.box}
			{@const handle = 16 * pixel}
			<!-- An application, as the charts are: the arrow keys belong to it, not to the screen reader. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
			<rect
				bind:this={draftEl}
				class="tag-draft"
				x={box.left}
				y={box.top}
				width={box.width}
				height={box.height}
				vector-effect="non-scaling-stroke"
				tabindex="0"
				role="application"
				aria-roledescription="face box"
				aria-label="Box at {box.left}, {box.top}, {box.width} by {box.height} pixels. Arrow keys move it; Shift and arrow keys resize it."
				onkeydown={handleKeydown}
				onpointerdown={(e) => begin(e, 'move')}
			/>
			<rect
				class="tag-handle"
				x={box.left + box.width - handle / 2}
				y={box.top + box.height - handle / 2}
				width={handle}
				height={handle}
				vector-effect="non-scaling-stroke"
				aria-hidden="true"
				onpointerdown={(e) => begin(e, 'resize')}
			/>
		{/if}
	</svg>
{/if}

<style>
	.tag-layer {
		position: absolute;
		cursor: crosshair;
		/* The browser's own panning and zooming would steal a drag. */
		touch-action: none;
	}

	.tag-box,
	.tag-draft {
		fill: transparent;
		stroke-width: 2px;
	}

	.tag-box {
		stroke: #fff;
		cursor: pointer;
	}

	.tag-draft {
		stroke: #facc15;
		stroke-width: 3px;
		cursor: move;
	}

	.tag-draft:focus-visible {
		outline: none;
		stroke: #fde047;
		stroke-dasharray: 6 3;
	}

	.tag-handle {
		fill: #facc15;
		stroke: #000;
		stroke-width: 1px;
		cursor: nwse-resize;
	}
</style>
