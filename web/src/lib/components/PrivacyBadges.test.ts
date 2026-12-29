import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import PrivacyBadges from './PrivacyBadges.svelte';

describe('PrivacyBadges', () => {
	it('names a living person and a private record', () => {
		render(PrivacyBadges, { props: { marks: { living: true, private: true } } });
		expect(screen.getByRole('img', { name: 'Living person' }).textContent).toContain('Living');
		expect(screen.getByRole('img', { name: 'Private person' }).textContent).toContain('Private');
	});

	it.each([
		['living', { living: true }, 'Living person'],
		['private', { private: true }, 'Private person'],
		['placeholder', { redacted: true }, 'Details hidden']
	])('shows one badge for a %s person', (_kind, marks, name) => {
		render(PrivacyBadges, { props: { marks } });
		expect(screen.getAllByRole('img').map((badge) => badge.getAttribute('aria-label'))).toEqual([name]);
	});

	it('renders nothing for a person whose marks are missing', () => {
		const { container } = render(PrivacyBadges, { props: { marks: undefined } });
		expect(container.querySelector('.privacy-badges')).toBeNull();
	});

	it('names the private record by its noun', () => {
		render(PrivacyBadges, { props: { private: true, noun: 'family' } });
		expect(screen.getByRole('img', { name: 'Private family' })).toBeDefined();
		expect(screen.queryByRole('img', { name: 'Living person' })).toBeNull();
	});

	it('shows only "Details hidden" on a placeholder', () => {
		render(PrivacyBadges, { props: { marks: { redacted: true, living: true, private: true } } });
		expect(screen.getByRole('img', { name: 'Details hidden' }).textContent).toContain('Details hidden');
		expect(screen.queryByRole('img', { name: 'Living person' })).toBeNull();
		expect(screen.queryByRole('img', { name: 'Private person' })).toBeNull();
	});

	it('renders nothing for an unprotected record', () => {
		const { container } = render(PrivacyBadges, { props: { marks: { living: false } } });
		expect(container.querySelector('.privacy-badges')).toBeNull();
	});
});
