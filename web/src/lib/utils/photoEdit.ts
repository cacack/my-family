/**
 * Crop and rotate a photo in the browser, to save the result as a new image
 * (#1924). The crop box is in the rotated photo's own pixels, so what the
 * editor sees is what is saved.
 */
import { clampBox, type ImageSize, type TagBox } from './photoTags.svelte.js';

/** Clockwise quarter turns: 0, 90, 180 or 270 degrees. */
export type QuarterTurns = 0 | 1 | 2 | 3;

/** The turns after turning a quarter clockwise (1) or counterclockwise (-1). */
export function turn(turns: QuarterTurns, by: 1 | -1): QuarterTurns {
	return (((turns + by) % 4) + 4) % 4 as QuarterTurns;
}

/** The photo's size once turned. */
export function rotatedSize(image: ImageSize, turns: QuarterTurns): ImageSize {
	return turns % 2 === 0 ? image : { width: image.height, height: image.width };
}

/** The whole of an image, as a box. */
export function wholeBox(image: ImageSize): TagBox {
	return { left: 0, top: 0, width: image.width, height: image.height };
}

/**
 * The box after the photo it is on, of size `image`, turns a quarter
 * clockwise (1) or counterclockwise (-1): it keeps covering the same part.
 */
export function rotateBox(box: TagBox, image: ImageSize, by: 1 | -1): TagBox {
	return by === 1
		? { left: image.height - box.top - box.height, top: box.left, width: box.height, height: box.width }
		: { left: box.top, top: image.width - box.left - box.width, width: box.height, height: box.width };
}

/** The largest square centered in the box. */
export function squareBox(box: TagBox): TagBox {
	const side = Math.min(box.width, box.height);
	return {
		left: Math.round(box.left + (box.width - side) / 2),
		top: Math.round(box.top + (box.height - side) / 2),
		width: side,
		height: side
	};
}

/** The box moved to left, top, kept inside the image. */
export function moveBox(box: TagBox, left: number, top: number, image: ImageSize): TagBox {
	return clampBox({ ...box, left, top }, image);
}

/**
 * The box resized from its bottom right corner, kept inside the image and,
 * when square, as wide as it is tall.
 */
export function resizeBox(box: TagBox, width: number, height: number, image: ImageSize, square: boolean): TagBox {
	let w = Math.min(Math.max(width, 1), image.width - box.left);
	let h = Math.min(Math.max(height, 1), image.height - box.top);
	if (square) w = h = Math.min(w, h);
	return clampBox({ ...box, width: w, height: h }, image);
}

/** The part of a 2D canvas context renderEdit draws with. */
export type EditContext = Pick<CanvasRenderingContext2D, 'translate' | 'rotate' | 'drawImage'>;

/**
 * Draw the photo `source`, of size `image`, turned and then cropped to
 * `crop`, onto `canvas`, which takes the crop's size.
 */
export function renderEdit(
	canvas: { width: number; height: number; getContext(id: '2d'): EditContext | null },
	source: CanvasImageSource,
	image: ImageSize,
	turns: QuarterTurns,
	crop: TagBox
): void {
	canvas.width = crop.width;
	canvas.height = crop.height;
	const ctx = canvas.getContext('2d');
	if (!ctx) throw new Error('This browser cannot draw the edited photo');
	ctx.translate(-crop.left, -crop.top);
	// Turn about the origin, then shift the turned photo back to the origin.
	const shifts: Record<QuarterTurns, [number, number]> = {
		0: [0, 0],
		1: [image.height, 0],
		2: [image.width, image.height],
		3: [0, image.width]
	};
	ctx.translate(...shifts[turns]);
	ctx.rotate((turns * Math.PI) / 2);
	ctx.drawImage(source, 0, 0);
}

/**
 * The type the edited photo is saved as: a PNG stays one, keeping any
 * transparency; anything else is saved as a JPEG, which keeps a photo small.
 */
export function editedType(sourceType: string): 'image/png' | 'image/jpeg' {
	return sourceType === 'image/png' ? 'image/png' : 'image/jpeg';
}

/** The edited photo's file name: the original's, marked edited, with its new type's extension. */
export function editedFilename(original: string, type: 'image/png' | 'image/jpeg'): string {
	const base = original.replace(/\.[^/.]+$/, '') || 'photo';
	return `${base}-edited.${type === 'image/png' ? 'png' : 'jpg'}`;
}
