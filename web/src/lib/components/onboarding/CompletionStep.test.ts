import { describe, it, expect, vi } from 'vitest';
import { render } from '@testing-library/svelte';
import CompletionStep from './CompletionStep.svelte';
import { signInAs } from '#lib/test/roles.js';

describe('CompletionStep', () => {
	it.each([
		['owner', ['/import', '/export']],
		['editor', ['/export']],
		['viewer', []]
	] as const)('offers %s the import and export pages that role can use', (role, expected) => {
		signInAs(role);
		const { container } = render(CompletionStep, { completionData: {}, onFinish: vi.fn() });
		const hrefs = [...container.querySelectorAll('.feature-card')].map((a) => a.getAttribute('href'));
		expect(hrefs.filter((h) => h === '/import' || h === '/export')).toEqual(expected);
	});
});
