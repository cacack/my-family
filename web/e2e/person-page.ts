import type { Locator, Page } from '@playwright/test';

/**
 * The person page's Birth or Death section. A check of the record's own date
 * or place reads it here, since the life timeline repeats both (#1031).
 */
export function recordSection(page: Page, title: 'Birth' | 'Death'): Locator {
	return page.locator('section', { has: page.getByRole('heading', { level: 2, name: title, exact: true }) });
}
