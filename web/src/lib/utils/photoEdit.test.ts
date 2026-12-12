import { describe, expect, it } from 'vitest';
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
	type EditContext,
	type QuarterTurns
} from './photoEdit.js';

const image = { width: 400, height: 300 };

describe('turn', () => {
	it('wraps both ways', () => {
		expect(turn(3, 1)).toBe(0);
		expect(turn(0, -1)).toBe(3);
		expect(turn(1, 1)).toBe(2);
	});
});

describe('rotatedSize', () => {
	it('swaps the sides on a quarter turn only', () => {
		expect(rotatedSize(image, 0)).toEqual(image);
		expect(rotatedSize(image, 1)).toEqual({ width: 300, height: 400 });
		expect(rotatedSize(image, 2)).toEqual(image);
		expect(rotatedSize(image, 3)).toEqual({ width: 300, height: 400 });
	});
});

describe('rotateBox', () => {
	const box = { left: 10, top: 20, width: 100, height: 50 };

	it('keeps covering the same part of the photo', () => {
		// The box's top left corner, (10, 20), turns clockwise to (300 - 20, 10):
		// the new top right corner.
		expect(rotateBox(box, image, 1)).toEqual({ left: 230, top: 10, width: 50, height: 100 });
		// Counterclockwise, it goes to (20, 400 - 10): the new bottom left corner.
		expect(rotateBox(box, image, -1)).toEqual({ left: 20, top: 290, width: 50, height: 100 });
	});

	it('is undone by turning back', () => {
		const turned = rotateBox(box, image, 1);
		expect(rotateBox(turned, rotatedSize(image, 1), -1)).toEqual(box);
	});

	it('keeps the whole photo whole', () => {
		expect(rotateBox(wholeBox(image), image, 1)).toEqual(wholeBox(rotatedSize(image, 1)));
	});
});

describe('squareBox', () => {
	it('centers the largest square in the box', () => {
		expect(squareBox({ left: 0, top: 0, width: 400, height: 300 })).toEqual({ left: 50, top: 0, width: 300, height: 300 });
		expect(squareBox({ left: 10, top: 10, width: 50, height: 90 })).toEqual({ left: 10, top: 30, width: 50, height: 50 });
	});
});

describe('moveBox', () => {
	it('keeps the box inside the photo', () => {
		const box = { left: 0, top: 0, width: 100, height: 100 };
		expect(moveBox(box, 350, -20, image)).toEqual({ left: 300, top: 0, width: 100, height: 100 });
		expect(moveBox(box, 50, 60, image)).toEqual({ left: 50, top: 60, width: 100, height: 100 });
	});
});

describe('resizeBox', () => {
	const box = { left: 300, top: 100, width: 50, height: 50 };

	it('stops at the photo edge, keeping the corner it grows from', () => {
		expect(resizeBox(box, 500, 500, image, false)).toEqual({ left: 300, top: 100, width: 100, height: 200 });
	});

	it('stays square when square', () => {
		expect(resizeBox(box, 500, 500, image, true)).toEqual({ left: 300, top: 100, width: 100, height: 100 });
		expect(resizeBox(box, 80, 30, image, true)).toEqual({ left: 300, top: 100, width: 30, height: 30 });
	});

	it('is at least a pixel each way', () => {
		expect(resizeBox(box, -10, 0, image, false)).toEqual({ left: 300, top: 100, width: 1, height: 1 });
	});
});

describe('renderEdit', () => {
	/** A canvas whose context records what it is asked to do. */
	function recordingCanvas() {
		const calls: unknown[][] = [];
		const ctx: EditContext = {
			translate: (...args) => void calls.push(['translate', ...args]),
			rotate: (...args) => void calls.push(['rotate', ...args]),
			drawImage: ((...args: unknown[]) => void calls.push(['drawImage', ...args.slice(1)])) as EditContext['drawImage']
		};
		return { canvas: { width: 0, height: 0, getContext: () => ctx }, calls };
	}

	/** Where the drawing puts a point of the photo, applying calls in order. */
	function place(calls: unknown[][], x: number, y: number): [number, number] {
		// Canvas transforms apply to the drawing last-called first.
		let p: [number, number] = [x, y];
		for (const call of [...calls].reverse()) {
			if (call[0] === 'rotate') {
				const a = call[1] as number;
				p = [p[0] * Math.cos(a) - p[1] * Math.sin(a), p[0] * Math.sin(a) + p[1] * Math.cos(a)];
			} else if (call[0] === 'translate') {
				p = [p[0] + (call[1] as number), p[1] + (call[2] as number)];
			}
		}
		return p;
	}

	it.each([0, 1, 2, 3] as QuarterTurns[])('puts the crop at the canvas origin at %i quarter turns', (turns) => {
		// The photo's top left pixel, turned, is at the corner rotateBox says.
		let corner = { left: 0, top: 0, width: 1, height: 1 };
		let size = image;
		for (let i = 0; i < turns; i++) {
			corner = rotateBox(corner, size, 1);
			size = rotatedSize(size, 1);
		}
		const { canvas, calls } = recordingCanvas();
		renderEdit(canvas, {} as CanvasImageSource, image, turns, corner);
		expect(canvas.width).toBe(1);
		expect(canvas.height).toBe(1);
		const drawn = calls.filter((c) => c[0] !== 'drawImage');
		// The pixel's center lands in the middle of the one-pixel canvas.
		const [x, y] = place(drawn, 0.5, 0.5);
		expect(x).toBeCloseTo(0.5);
		expect(y).toBeCloseTo(0.5);
		expect(calls.at(-1)).toEqual(['drawImage', 0, 0]);
	});

	it('refuses a canvas it cannot draw on', () => {
		expect(() => renderEdit({ width: 0, height: 0, getContext: () => null }, {} as CanvasImageSource, image, 0, wholeBox(image))).toThrow();
	});
});

describe('editedType and editedFilename', () => {
	it('keeps a PNG one and saves anything else as a JPEG', () => {
		expect(editedType('image/png')).toBe('image/png');
		expect(editedType('image/webp')).toBe('image/jpeg');
		expect(editedFilename('grandma.png', 'image/png')).toBe('grandma-edited.png');
		expect(editedFilename('scan.tiff', 'image/jpeg')).toBe('scan-edited.jpg');
		expect(editedFilename('', 'image/jpeg')).toBe('photo-edited.jpg');
	});
});
