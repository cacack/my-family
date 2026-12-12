import {
	api,
	isStaleVersion,
	type MediaTag,
	type MediaTagUpdate,
	type PersonSummary
} from '#lib/api/client.js';

/** A box on a photo, in pixels of the original image (ADR-015), every side given. */
export interface TagBox {
	left: number;
	top: number;
	width: number;
	height: number;
}

/** The size of the original image, in pixels. */
export interface ImageSize {
	width: number;
	height: number;
}

/** The box being drawn or edited: a new one (`tag` null) or a saved tag's. */
export interface TagDraft {
	tag: MediaTag | null;
	box: TagBox;
	/** The person in the box, or null for an unknown face. */
	person: PersonSummary | null;
}

/** What a tag shows as its person: their name, a hidden person, or an unknown face. */
export function tagLabel(tag: Pick<MediaTag, 'person_id' | 'person_name' | 'redacted'>): string {
	if (!tag.person_id) return 'Unknown face';
	return tag.person_name || 'Hidden person';
}

/** A tag's person as the person picker shows it, or null for an unknown face. */
function tagPerson(tag: MediaTag): PersonSummary | null {
	if (!tag.person_id) return null;
	return { id: tag.person_id, given_name: tagLabel(tag), surname: '', redacted: tag.redacted };
}

/** A tag's box with every side given: a missing size runs to the image's edge. */
export function tagBox(tag: MediaTag, image: ImageSize): TagBox {
	return {
		left: tag.left,
		top: tag.top,
		width: tag.width ?? image.width - tag.left,
		height: tag.height ?? image.height - tag.top
	};
}

/** Keep a box inside the image, at least one pixel each way. */
export function clampBox(box: TagBox, image: ImageSize): TagBox {
	const width = Math.round(Math.min(Math.max(box.width, 1), image.width));
	const height = Math.round(Math.min(Math.max(box.height, 1), image.height));
	return {
		left: Math.round(Math.min(Math.max(box.left, 0), image.width - width)),
		top: Math.round(Math.min(Math.max(box.top, 0), image.height - height)),
		width,
		height
	};
}

/** Where an image sits in its container, in screen pixels. */
export interface ImageFrame {
	left: number;
	top: number;
	width: number;
	height: number;
}

/**
 * Follow where `img` sits in its container, and its original size once it has
 * loaded, calling `measure` now and on each change. Returns the cleanup.
 */
export function trackImage(img: HTMLImageElement, measure: (frame: ImageFrame, image: ImageSize | null) => void): () => void {
	const update = () =>
		measure(
			{ left: img.offsetLeft, top: img.offsetTop, width: img.offsetWidth, height: img.offsetHeight },
			img.naturalWidth > 0 && img.naturalHeight > 0 ? { width: img.naturalWidth, height: img.naturalHeight } : null
		);
	update();
	img.addEventListener('load', update);
	window.addEventListener('resize', update);
	const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(update);
	observer?.observe(img);
	return () => {
		img.removeEventListener('load', update);
		window.removeEventListener('resize', update);
		observer?.disconnect();
	};
}

/** A box's place and size as percentages of the image, for a layer laid over it. */
export function boxPercent(box: TagBox, image: ImageSize): TagBox {
	return {
		left: (box.left / image.width) * 100,
		top: (box.top / image.height) * 100,
		width: (box.width / image.width) * 100,
		height: (box.height / image.height) * 100
	};
}

/** How much room a face crop leaves around the box, as a share of its longer side. */
const FACE_MARGIN = 0.2;

/**
 * Where to put the whole image in a square frame so the frame shows the box
 * (#1846): the image's width and its left and top offsets, as percentages of
 * the frame's side. The square is the box's longer side plus a margin each
 * way, centered on the box and kept inside the image where it fits.
 */
export function faceCrop(box: TagBox, image: ImageSize): { width: number; left: number; top: number } {
	const side = Math.max(box.width, box.height) * (1 + 2 * FACE_MARGIN);
	if (side <= 0) return { width: 100, left: 0, top: 0 }; // A degenerate box: show the whole photo.
	const start = (center: number, length: number) =>
		side >= length ? (length - side) / 2 : Math.min(Math.max(center - side / 2, 0), length - side);
	const x = start(box.left + box.width / 2, image.width);
	const y = start(box.top + box.height / 2, image.height);
	return { width: (image.width / side) * 100, left: (-x / side) * 100, top: (-y / side) * 100 };
}

/**
 * Drawing, moving and relinking the boxes on one photo (#1845). Boxes are
 * kept in pixels of the original image, so the size the photo is shown at
 * never changes them. One box is edited at a time, as a draft that Save
 * writes and Cancel drops.
 */
export class PhotoTagEditor {
	tags: MediaTag[] = $state([]);
	/** The original image's size, once it has loaded. */
	image: ImageSize | null = $state(null);
	draft: TagDraft | null = $state(null);
	loading = $state(false);
	/** Whether the tags have been listed; until then a new box could duplicate one. */
	loaded = $state(false);
	saving = $state(false);
	error: string | null = $state(null);

	constructor(readonly mediaId: string) {}

	async load() {
		this.loading = true;
		this.error = null;
		try {
			this.tags = await api.listMediaTags(this.mediaId);
			this.loaded = true;
		} catch (e) {
			this.loaded = false;
			this.error = (e as { message?: string }).message || 'Failed to load the tags';
		} finally {
			this.loading = false;
		}
	}

	/** Whether boxes can be drawn and edited: the image's size is known and the tags are listed. */
	get ready(): boolean {
		return this.image !== null && this.loaded && !this.loading;
	}

	/** Start a new box: `box` where one was drawn, else a fifth of the image in its middle. */
	startNew(box?: TagBox) {
		if (!this.ready || !this.image) return;
		const { width, height } = this.image;
		const size = { width: width / 5, height: height / 5 };
		this.draft = {
			tag: null,
			box: clampBox(box ?? { left: (width - size.width) / 2, top: (height - size.height) / 2, ...size }, this.image),
			person: null
		};
		this.error = null;
	}

	select(tag: MediaTag) {
		if (!this.ready || !this.image) return;
		this.draft = { tag, box: tagBox(tag, this.image), person: tagPerson(tag) };
		this.error = null;
	}

	cancel() {
		this.draft = null;
		this.error = null;
	}

	setBox(box: TagBox) {
		if (!this.draft || !this.image) return;
		this.draft.box = clampBox(box, this.image);
	}

	/** Put the box's top-left corner at left, top, keeping its size inside the image. */
	moveTo(left: number, top: number) {
		if (!this.draft) return;
		this.setBox({ ...this.draft.box, left, top });
	}

	/** Move the box by dx, dy pixels. */
	move(dx: number, dy: number) {
		if (!this.draft) return;
		this.moveTo(this.draft.box.left + dx, this.draft.box.top + dy);
	}

	/** Size the box from its top-left corner, stopping at the image's edge. */
	resizeTo(width: number, height: number) {
		if (!this.draft || !this.image) return;
		const { box } = this.draft;
		this.setBox({
			...box,
			width: Math.min(width, this.image.width - box.left),
			height: Math.min(height, this.image.height - box.top)
		});
	}

	/** Grow or shrink the box by dw, dh pixels. */
	resize(dw: number, dh: number) {
		if (!this.draft) return;
		this.resizeTo(this.draft.box.width + dw, this.draft.box.height + dh);
	}

	setPerson(person: PersonSummary | null) {
		if (this.draft) this.draft.person = person;
	}

	/**
	 * The fields Save would change on a saved tag; empty when nothing changed.
	 * A tag saved with no size keeps none while its box still reaches the image's edge.
	 */
	private changes(draft: TagDraft & { tag: MediaTag }): Omit<MediaTagUpdate, 'version'> {
		const { box, tag } = draft;
		const changes: Omit<MediaTagUpdate, 'version'> = {};
		if (box.left !== tag.left) changes.left = box.left;
		if (box.top !== tag.top) changes.top = box.top;
		const image = this.image;
		const width = tag.width == null && image && box.left + box.width === image.width ? null : box.width;
		const height = tag.height == null && image && box.top + box.height === image.height ? null : box.height;
		if (width !== (tag.width ?? null)) changes.width = width;
		if (height !== (tag.height ?? null)) changes.height = height;
		const personId = draft.person?.id ?? null;
		if (personId !== (draft.tag.person_id ?? null)) changes.person_id = personId;
		return changes;
	}

	/** Whether the draft holds anything not saved. */
	get dirty(): boolean {
		const draft = this.draft;
		if (!draft) return false;
		if (!draft.tag) return true;
		return Object.keys(this.changes({ ...draft, tag: draft.tag })).length > 0;
	}

	/** Save the draft. True when it was saved, or there was nothing to save. */
	async save(): Promise<boolean> {
		const draft = this.draft;
		if (!draft || this.saving) return false;
		this.saving = true;
		this.error = null;
		try {
			if (draft.tag) {
				const changes = this.changes({ ...draft, tag: draft.tag });
				if (Object.keys(changes).length > 0) {
					const saved = await api.updateMediaTag(this.mediaId, draft.tag.id, {
						...changes,
						version: draft.tag.version
					});
					this.tags = this.tags.map((t) => (t.id === saved.id ? saved : t));
				}
			} else {
				const saved = await api.createMediaTag(this.mediaId, {
					...draft.box,
					...(draft.person ? { person_id: draft.person.id } : {})
				});
				this.tags = [...this.tags, saved];
			}
			this.draft = null;
			return true;
		} catch (e) {
			await this.fail(e, 'Failed to save the tag');
			return false;
		} finally {
			this.saving = false;
		}
	}

	/** Remove the saved tag being edited. */
	async remove(): Promise<boolean> {
		const tag = this.draft?.tag;
		if (!tag || this.saving) return false;
		this.saving = true;
		this.error = null;
		try {
			await api.deleteMediaTag(this.mediaId, tag.id, tag.version);
			this.tags = this.tags.filter((t) => t.id !== tag.id);
			this.draft = null;
			return true;
		} catch (e) {
			await this.fail(e, 'Failed to remove the tag');
			return false;
		} finally {
			this.saving = false;
		}
	}

	/**
	 * Report a failed save. A tag changed elsewhere reloads the tags and drops
	 * the draft, whose version is stale, so the box shown is the one saved.
	 */
	private async fail(e: unknown, fallback: string) {
		if (isStaleVersion(e)) {
			this.draft = null;
			await this.load();
			// A failed reload keeps its own error: the tags shown were not reloaded.
			this.error ??= 'This tag was changed elsewhere and has been reloaded.';
		} else {
			this.error = (e as { message?: string }).message || fallback;
		}
	}
}
