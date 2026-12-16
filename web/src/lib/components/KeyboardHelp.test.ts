import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, within } from '@testing-library/svelte';
import KeyboardHelp from './KeyboardHelp.svelte';
import { auth } from '#lib/stores/access.svelte.js';
import { signInAs } from '#lib/test/roles.js';

describe('KeyboardHelp', () => {
	// The list scrolls inside the dialog; without a Tab stop of its own a
	// keyboard user cannot reach the lower groups (#1104).
	it('makes the scrolling shortcut list a named Tab stop', () => {
		render(KeyboardHelp, { open: true, onClose: () => {} });

		const list = screen.getByRole('region', { name: 'Shortcut list' });
		expect(list.getAttribute('tabindex')).toBe('0');
		expect(list.textContent).toContain('Family Detail');
	});

	// A visitor is refused the change log, so the snapshots shortcut is not
	// listed for them (#1530).
	describe('the research snapshots shortcut', () => {
		afterEach(() => {
			auth.phase = 'loading';
		});

		it('is listed for a signed-in user', () => {
			auth.phase = 'signed-in';
			render(KeyboardHelp, { open: true, onClose: () => {} });
			expect(screen.getByText('Go to research snapshots')).toBeTruthy();
		});

		it('is not listed for a visitor', () => {
			auth.phase = 'visitor';
			render(KeyboardHelp, { open: true, onClose: () => {} });
			expect(screen.queryByText('Go to research snapshots')).toBeNull();
			expect(screen.getByText('Go to people list')).toBeTruthy();
		});
	});

	// A viewer cannot edit, so the detail pages' edit, save and cancel keys do
	// nothing for them and are not listed, like the Edit buttons (#1684).
	describe('the edit shortcuts', () => {
		function detailGroup(title: string): HTMLElement {
			return screen.getByRole('heading', { name: title }).closest('section')!;
		}

		it('are not listed for a viewer', () => {
			signInAs('viewer');
			render(KeyboardHelp, { open: true, onClose: () => {} });
			expect(screen.queryByText('Enter edit mode')).toBeNull();
			expect(screen.queryByText('Save changes')).toBeNull();
			expect(screen.queryByText('Cancel edit / exit edit mode')).toBeNull();
			expect(screen.getByText('Go to people list')).toBeTruthy();
		});

		it.each(['Person Detail', 'Family Detail'])('are listed under %s for an editor', (title) => {
			signInAs('editor');
			render(KeyboardHelp, { open: true, onClose: () => {} });
			const group = within(detailGroup(title));
			expect(group.getByText('Enter edit mode')).toBeTruthy();
			expect(group.getByText('Save changes')).toBeTruthy();
			expect(group.getByText('Cancel edit / exit edit mode')).toBeTruthy();
		});
	});
});
