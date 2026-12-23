/**
 * Keyboard Shortcut Registry
 *
 * Defines all keyboard shortcuts and their metadata. Shortcuts use vim-style
 * sequences (e.g., `g h` for "go home") to avoid conflicts with browser defaults.
 */

import type { Role } from '#lib/stores/access.svelte.js';

/**
 * Represents a keyboard shortcut definition
 */
export interface Shortcut {
	/** Key sequence to trigger the shortcut (e.g., ['g', 'h'] for "g h") */
	keys: string[];
	/** Unique action identifier used for handler lookup */
	action: string;
	/** Human-readable description for help overlay */
	description: string;
	/** Context where this shortcut is active */
	context: ShortcutContext;
	/**
	 * Leads to a page a visitor is refused (the change log, ADR-008 §4), so a
	 * visitor can neither use it nor see it listed, like a `signedIn` NavLink.
	 * The lookup helpers do not apply this; every consumer filters with
	 * `availableTo`.
	 */
	signedIn?: boolean;
	/**
	 * Changes data, so a role below it (ADR-007) can neither use it nor see it
	 * listed, like a `minRole` NavLink. Filtered by `availableTo`, as above.
	 */
	minRole?: Role;
}

/**
 * Available shortcut contexts
 */
export type ShortcutContext =
	| 'global'
	| 'tree'
	| 'pedigree'
	| 'descendancy'
	| 'person-detail'
	| 'family-detail'
	| 'search';

/**
 * Default keyboard shortcuts
 *
 * Design decisions:
 * - Vim-style sequences (g + key) avoid conflicts with browser shortcuts
 * - Single keys (/, ?, Escape) follow common conventions
 * - No Ctrl/Cmd combinations (reserved by browsers)
 * - No F1-F12 keys (reserved by system)
 */
export const DEFAULT_SHORTCUTS: Shortcut[] = [
	// Navigation shortcuts (global)
	{
		keys: ['g', 'h'],
		action: 'go-home',
		description: 'Go to home',
		context: 'global'
	},
	{
		// "a" for ancestors: "t" is snapshots, "f" is families, and "r" alone resets a chart.
		keys: ['g', 'a'],
		action: 'go-tree',
		description: 'Go to family tree',
		context: 'global'
	},
	{
		keys: ['g', 'p'],
		action: 'go-people',
		description: 'Go to people list',
		context: 'global'
	},
	{
		keys: ['g', 'f'],
		action: 'go-families',
		description: 'Go to families list',
		context: 'global'
	},
	{
		keys: ['g', 's'],
		action: 'go-sources',
		description: 'Go to sources',
		context: 'global'
	},
	{
		keys: ['g', 'e'],
		action: 'go-evidence',
		description: 'Go to evidence analysis',
		context: 'global'
	},
	{
		// "t" for tags: snapshots are the git-inspired workflow's tags.
		keys: ['g', 't'],
		action: 'go-snapshots',
		description: 'Go to research snapshots',
		context: 'global',
		signedIn: true
	},
	{
		keys: ['g', '/'],
		action: 'go-search',
		description: 'Go to advanced search',
		context: 'global'
	},

	// Search shortcuts (global)
	{
		keys: ['/'],
		action: 'focus-search',
		description: 'Focus search box',
		context: 'global'
	},

	// Help shortcuts (global)
	{
		keys: ['?'],
		action: 'show-help',
		description: 'Show keyboard shortcuts help',
		context: 'global'
	},

	// Modal/cancel shortcuts (global)
	{
		keys: ['Escape'],
		action: 'close-modal',
		description: 'Close modal or cancel action',
		context: 'global'
	},

	// Unified Family Tree chart navigation & zoom shortcuts
	{
		keys: ['ArrowUp'],
		action: 'navigate-parent',
		description: 'Navigate to parent',
		context: 'tree'
	},
	{
		keys: ['ArrowDown'],
		action: 'navigate-first-child',
		description: 'Navigate to first child',
		context: 'tree'
	},
	{
		keys: ['ArrowLeft'],
		action: 'navigate-prev-sibling',
		description: 'Navigate to previous relative',
		context: 'tree'
	},
	{
		keys: ['ArrowRight'],
		action: 'navigate-next-sibling',
		description: 'Navigate to next relative',
		context: 'tree'
	},
	{
		keys: ['Home'],
		action: 'navigate-root',
		description: 'Navigate to root person',
		context: 'tree'
	},
	{
		keys: ['Enter'],
		action: 'view-person-detail',
		description: 'View selected person details',
		context: 'tree'
	},
	{
		keys: ['+'],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'tree'
	},
	{
		keys: ['='],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'tree'
	},
	{
		keys: ['-'],
		action: 'zoom-out',
		description: 'Zoom out',
		context: 'tree'
	},
	{
		keys: ['r'],
		action: 'reset-view',
		description: 'Reset view to center',
		context: 'tree'
	},

	// Pedigree chart navigation shortcuts
	{
		keys: ['ArrowUp'],
		action: 'navigate-father',
		description: 'Navigate to father',
		context: 'pedigree'
	},
	{
		keys: ['ArrowDown'],
		action: 'navigate-root',
		description: 'Navigate to root person',
		context: 'pedigree'
	},
	{
		keys: ['ArrowLeft'],
		action: 'navigate-mother',
		description: 'Navigate to mother',
		context: 'pedigree'
	},
	{
		keys: ['Enter'],
		action: 'view-person-detail',
		description: 'View selected person details',
		context: 'pedigree'
	},

	// Pedigree chart zoom shortcuts
	{
		keys: ['+'],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'pedigree'
	},
	{
		keys: ['='],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'pedigree'
	},
	{
		keys: ['-'],
		action: 'zoom-out',
		description: 'Zoom out',
		context: 'pedigree'
	},
	{
		keys: ['r'],
		action: 'reset-view',
		description: 'Reset view to center',
		context: 'pedigree'
	},

	// Descendancy chart navigation shortcuts
	{
		keys: ['ArrowDown'],
		action: 'navigate-first-child',
		description: 'Navigate to first child',
		context: 'descendancy'
	},
	{
		keys: ['ArrowUp'],
		action: 'navigate-parent',
		description: 'Navigate to parent',
		context: 'descendancy'
	},
	{
		keys: ['ArrowLeft'],
		action: 'navigate-prev-sibling',
		description: 'Navigate to previous sibling',
		context: 'descendancy'
	},
	{
		keys: ['ArrowRight'],
		action: 'navigate-next-sibling',
		description: 'Navigate to next sibling',
		context: 'descendancy'
	},
	{
		// Every arrow already moves the selection, so the root gets Home.
		keys: ['Home'],
		action: 'navigate-root',
		description: 'Navigate to root person',
		context: 'descendancy'
	},
	{
		keys: ['Enter'],
		action: 'view-person-detail',
		description: 'View selected person details',
		context: 'descendancy'
	},

	// Descendancy chart zoom shortcuts
	{
		keys: ['+'],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'descendancy'
	},
	{
		keys: ['='],
		action: 'zoom-in',
		description: 'Zoom in',
		context: 'descendancy'
	},
	{
		keys: ['-'],
		action: 'zoom-out',
		description: 'Zoom out',
		context: 'descendancy'
	},
	{
		keys: ['r'],
		action: 'reset-view',
		description: 'Reset view to center',
		context: 'descendancy'
	},

	// Person detail page shortcuts
	{
		keys: ['e'],
		action: 'edit',
		description: 'Enter edit mode',
		context: 'person-detail',
		minRole: 'editor'
	},
	{
		keys: ['s'],
		action: 'save',
		description: 'Save changes',
		context: 'person-detail',
		minRole: 'editor'
	},
	{
		keys: ['Escape'],
		action: 'cancel',
		description: 'Cancel edit / exit edit mode',
		context: 'person-detail',
		minRole: 'editor'
	},

	// Family detail page shortcuts
	{
		keys: ['e'],
		action: 'edit',
		description: 'Enter edit mode',
		context: 'family-detail',
		minRole: 'editor'
	},
	{
		keys: ['s'],
		action: 'save',
		description: 'Save changes',
		context: 'family-detail',
		minRole: 'editor'
	},
	{
		keys: ['Escape'],
		action: 'cancel',
		description: 'Cancel edit / exit edit mode',
		context: 'family-detail',
		minRole: 'editor'
	}
];

/**
 * Get all shortcuts for a specific context
 *
 * @param context - The context to filter by
 * @returns Array of shortcuts active in the given context, not filtered by
 * viewer (see `availableTo`)
 */
export function getShortcutsForContext(context: ShortcutContext): Shortcut[] {
	return DEFAULT_SHORTCUTS.filter(
		(shortcut) => shortcut.context === context || shortcut.context === 'global'
	);
}

/**
 * Get all global shortcuts
 *
 * @returns Array of global shortcuts, not filtered by viewer (see `availableTo`)
 */
export function getGlobalShortcuts(): Shortcut[] {
	return DEFAULT_SHORTCUTS.filter((shortcut) => shortcut.context === 'global');
}

/**
 * Whether a shortcut is offered to the viewer: not one whose `minRole` `can`
 * refuses, nor one marked `signedIn` when `visitor`. The same rule as `navFor`.
 */
export function availableTo(
	shortcut: Shortcut,
	can: (role: Role) => boolean,
	visitor = false
): boolean {
	return (!shortcut.minRole || can(shortcut.minRole)) && !(visitor && shortcut.signedIn);
}

/**
 * Format a key sequence for display (e.g., ['g', 'h'] -> "g h")
 *
 * @param keys - Array of key names
 * @returns Formatted string for display
 */
export function formatKeySequence(keys: string[]): string {
	return keys.join(' ');
}

/** Spoken names for the keys a chart hint lists; other keys read as themselves. */
const KEY_LABELS: Record<string, string> = {
	ArrowUp: 'Up',
	ArrowDown: 'Down',
	ArrowLeft: 'Left',
	ArrowRight: 'Right'
};

/**
 * The name a hint or aria-label uses for a key (e.g. `ArrowUp` -> "Up")
 */
export function keyLabel(key: string): string {
	return KEY_LABELS[key] ?? key;
}

/**
 * Describe every key of one context, for a chart's aria-label and on-page
 * hint, so they list exactly what the `?` dialog's group lists (#1123).
 * Keys sharing an action are joined: "+ or =: zoom in".
 *
 * @param context - The context whose own shortcuts (not the global ones) to describe
 * @returns e.g. "Up: navigate to father; Down: navigate to root person; ..."
 */
export function describeContextKeys(context: ShortcutContext): string {
	const byAction = new Map<string, { keys: string[]; description: string }>();
	for (const shortcut of DEFAULT_SHORTCUTS.filter((s) => s.context === context)) {
		const keys = formatKeySequence(shortcut.keys.map(keyLabel));
		const entry = byAction.get(shortcut.action);
		if (entry) {
			entry.keys.push(keys);
		} else {
			byAction.set(shortcut.action, { keys: [keys], description: shortcut.description });
		}
	}
	return [...byAction.values()]
		.map(
			({ keys, description }) =>
				`${keys.join(' or ')}: ${description.charAt(0).toLowerCase()}${description.slice(1)}`
		)
		.join('; ');
}

/**
 * Check if two key sequences match
 *
 * @param sequence - The sequence to check
 * @param shortcutKeys - The shortcut's key sequence
 * @returns True if sequences match
 */
export function sequenceMatches(sequence: string[], shortcutKeys: string[]): boolean {
	if (sequence.length !== shortcutKeys.length) {
		return false;
	}
	return sequence.every((key, index) => key === shortcutKeys[index]);
}

/**
 * Check if a sequence could be the start of a shortcut
 *
 * @param sequence - The partial sequence to check
 * @param shortcuts - Array of shortcuts to check against
 * @returns True if sequence could lead to a valid shortcut
 */
export function isPartialMatch(sequence: string[], shortcuts: Shortcut[]): boolean {
	if (sequence.length === 0) {
		return false;
	}
	return shortcuts.some((shortcut) => {
		if (sequence.length >= shortcut.keys.length) {
			return false;
		}
		return sequence.every((key, index) => key === shortcut.keys[index]);
	});
}
