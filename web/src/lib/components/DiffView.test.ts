import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import DiffView from './DiffView.svelte';
import source from './DiffView.svelte?raw';

describe('DiffView', () => {
	it('shows a coordinate origin change in words (#1563)', () => {
		render(DiffView, {
			changes: {
				birth_place_origin: {
					old_value: { source: 'manual' },
					new_value: { source: 'geocoded', provider: 'Nominatim', precision: 'full' }
				}
			}
		});
		expect(screen.getByText('Entered by hand')).toBeDefined();
		expect(screen.getByText('Geocoded by Nominatim, full match')).toBeDefined();
	});

	it('keeps the blank line between several notes (#1941)', () => {
		render(DiffView, { changes: { notes: { old_value: 'One.', new_value: 'One.\n\nTwo.' } } });
		const value = screen.getByText((_text, el) => el?.textContent === 'One.\n\nTwo.' && el.tagName === 'SPAN');
		expect(value.className).toContain('new-value');
		// Component styles are blank in Vitest, so the rule is read from the source.
		expect(source).toMatch(/\.old-value,\s*\.new-value \{[^}]*white-space: pre-wrap/);
	});
});
