<script lang="ts">
	import { api, type MediaTag } from '#lib/api/client.js';
	import { faceCrop, tagBox, trackImage, type ImageSize } from '#lib/utils/photoTags.svelte.js';

	interface Props {
		mediaId: string;
		/** The item's `from_library`. */
		fromLibrary?: boolean;
		/** The box to crop to, in pixels of the original image. */
		tag: MediaTag;
		/** Called when the image cannot be loaded. */
		onerror?: () => void;
	}

	let { mediaId, fromLibrary, tag, onerror }: Props = $props();

	let img: HTMLImageElement | undefined = $state();
	/** The original image's size, which the box is measured in, once it has loaded. */
	let image: ImageSize | null = $state(null);
	let crop = $derived(image ? faceCrop(tagBox(tag, image), image) : null);

	// The original, not the thumbnail: the box is in its pixels, and only it tells their scale.
	$effect(() => {
		if (!img) return;
		return trackImage(img, (_, natural) => {
			if (natural) image = natural;
		});
	});
</script>

<!-- A photo cropped to one person's face (#1846), for their page. Until its size is known it fills the frame. -->
<div class="face-frame">
	<img
		bind:this={img}
		{onerror}
		src={api.getMediaContentUrl(mediaId, fromLibrary)}
		alt=""
		loading="lazy"
		class="face-image"
		class:cropped={crop}
		style:width={crop ? `${crop.width}%` : undefined}
		style:left={crop ? `${crop.left}%` : undefined}
		style:top={crop ? `${crop.top}%` : undefined}
	/>
</div>

<style>
	.face-frame {
		position: relative;
		width: 100%;
		height: 100%;
		overflow: hidden;
	}

	.face-image {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}

	/* Placed by the crop: the percentages are of the square frame's side. */
	.face-image.cropped {
		position: absolute;
		height: auto;
		max-width: none;
		object-fit: fill;
	}
</style>
