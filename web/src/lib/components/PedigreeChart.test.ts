import { afterAll, beforeAll, describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, cleanup } from '@testing-library/svelte';
import PedigreeChart from './PedigreeChart.svelte';
import type { PedigreeNode } from '#lib/api/client.js';
import { cardTextWidth, FIT_SCALE_RANGE, MIN_CARD_FONT_PX } from '#lib/utils/chart.js';
import { setFontSize, setReducedMotion } from '#lib/stores/accessibilitySettings.svelte.js';
import { mockTextLength } from '#lib/test/textLength.js';
import * as d3 from 'd3';

// Card labels are cut to their measured width (#1213)
let restoreTextLength: () => void;
beforeAll(() => {
	restoreTextLength = mockTextLength();
});
afterAll(() => restoreTextLength());

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/** Every element of `first` comes before every element of `second` in the document. */
function allPrecede(first: Element[], second: Element[]): boolean {
	return first.every((a) =>
		second.every((b) => Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING))
	);
}

/** A text's font size as drawn: its own size times the chart's content scale. */
function drawnFontSize(container: Element, selector: string): number {
	const content = container.querySelector('.chart-content');
	const scale = Number(content?.getAttribute('transform')?.match(/scale\(([^)]+)\)/)?.[1] ?? 1);
	return parseFloat(container.querySelector(selector)?.getAttribute('font-size') ?? '') * scale;
}

// Mock data for tests
const mockSinglePerson: PedigreeNode = {
	id: '1',
	given_name: 'John',
	surname: 'Doe',
	gender: 'male',
	birth_date: { year: 1950 },
	death_date: { year: 2020 }
};

const mockPersonWithParents: PedigreeNode = {
	id: '1',
	given_name: 'John',
	surname: 'Doe',
	gender: 'male',
	birth_date: { year: 1950 },
	father: {
		id: '2',
		given_name: 'Robert',
		surname: 'Doe',
		gender: 'male',
		birth_date: { year: 1920 }
	},
	mother: {
		id: '3',
		given_name: 'Mary',
		surname: 'Smith',
		gender: 'female',
		birth_date: { year: 1925 }
	}
};

const mockThreeGenerations: PedigreeNode = {
	id: '1',
	given_name: 'John',
	surname: 'Doe',
	gender: 'male',
	birth_date: { year: 1980 },
	father: {
		id: '2',
		given_name: 'Robert',
		surname: 'Doe',
		gender: 'male',
		birth_date: { year: 1950 },
		father: {
			id: '4',
			given_name: 'William',
			surname: 'Doe',
			gender: 'male',
			birth_date: { year: 1920 }
		},
		mother: {
			id: '5',
			given_name: 'Elizabeth',
			surname: 'Johnson',
			gender: 'female',
			birth_date: { year: 1925 }
		}
	},
	mother: {
		id: '3',
		given_name: 'Mary',
		surname: 'Smith',
		gender: 'female',
		birth_date: { year: 1955 }
	}
};

const mockFourGenerations: PedigreeNode = {
	id: '1',
	given_name: 'John',
	surname: 'Doe',
	gender: 'male',
	birth_date: { year: 1980 },
	father: {
		id: '2',
		given_name: 'Robert',
		surname: 'Doe',
		gender: 'male',
		birth_date: { year: 1950 },
		father: {
			id: '4',
			given_name: 'William',
			surname: 'Doe',
			gender: 'male',
			birth_date: { year: 1920 },
			father: {
				id: '8',
				given_name: 'James',
				surname: 'Doe',
				gender: 'male',
				birth_date: { year: 1890 }
			},
			mother: {
				id: '9',
				given_name: 'Sarah',
				surname: 'Williams',
				gender: 'female',
				birth_date: { year: 1895 }
			}
		},
		mother: {
			id: '5',
			given_name: 'Elizabeth',
			surname: 'Johnson',
			gender: 'female',
			birth_date: { year: 1925 }
		}
	},
	mother: {
		id: '3',
		given_name: 'Mary',
		surname: 'Smith',
		gender: 'female',
		birth_date: { year: 1955 }
	}
};

describe('PedigreeChart', () => {
	beforeEach(() => {
		// Reset DOM
		document.body.innerHTML = '';
	});

	afterEach(() => {
		// Clean up component and DOM
		cleanup();
	});

	it('renders the component container', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const chartContainer = container.querySelector('.pedigree-chart');
		expect(chartContainer).not.toBeNull();
	});

	it('creates an SVG element', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const svg = container.querySelector('svg');
		expect(svg).not.toBeNull();
	});

	it('renders person nodes for single person', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const nodes = container.querySelectorAll('.node');
		expect(nodes.length).toBe(1);
	});

	it('marks a living or private ancestor with named images (#1413)', () => {
		const data: PedigreeNode = {
			...mockPersonWithParents,
			living: true,
			father: { ...mockPersonWithParents.father!, living: false, private: true },
			mother: { ...mockPersonWithParents.mother!, living: false }
		};
		const { container } = render(PedigreeChart, { props: { data } });
		const nodes = [...container.querySelectorAll('.node')];
		const marks = (name: string) => {
			const node = nodes.find((n) => n.querySelector(':scope > title')?.textContent?.startsWith(name));
			return [...(node?.querySelectorAll('.privacy-marker [role="img"]') ?? [])].map((m) =>
				m.getAttribute('aria-label')
			);
		};
		expect(marks('John Doe')).toEqual(['Living person']);
		expect(marks('Robert Doe')).toEqual(['Private person']);
		expect(marks('Mary Smith')).toEqual([]);
		const title = nodes.map((n) => n.querySelector(':scope > title')?.textContent);
		expect(title).toContain('John Doe, Living person');
	});

	it('draws a placeholder ancestor with its own mark and no dates (#1466)', () => {
		const data: PedigreeNode = {
			...mockPersonWithParents,
			mother: { id: mockPersonWithParents.mother!.id, given_name: 'Living', gender: 'female', living: true, redacted: true }
		};
		const { container } = render(PedigreeChart, { props: { data } });
		const node = [...container.querySelectorAll('.node')].find(
			(n) => n.querySelector(':scope > title')?.textContent?.startsWith('Living')
		);
		expect(node?.querySelector(':scope > title')?.textContent).toBe('Living, Details hidden');
		expect(
			[...(node?.querySelectorAll('.privacy-marker [role="img"]') ?? [])].map((m) => m.getAttribute('aria-label'))
		).toEqual(['Details hidden']);
		expect(node?.querySelector('.dates')?.textContent).toBe('');
	});

	it('renders nodes for person with parents', () => {
		const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
		const nodes = container.querySelectorAll('.node');
		expect(nodes.length).toBe(3); // Person + 2 parents
	});

	it('renders correct number of nodes for three generations', () => {
		const { container } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
		const nodes = container.querySelectorAll('.node');
		expect(nodes.length).toBe(5); // 1 + 2 + 2 (grandparents on father's side only)
	});

	it('renders link paths for relationships', () => {
		const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
		const links = container.querySelectorAll('.link');
		expect(links.length).toBe(2); // 2 links to parents
	});

	it('uses correct fill color for male nodes', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const rect = container.querySelector('.node rect');
		expect(rect?.getAttribute('fill')).toBe('#dbeafe'); // Blue for male
	});

	it('uses correct fill color for female nodes', () => {
		const mockFemale: PedigreeNode = {
			id: '1',
			given_name: 'Jane',
			surname: 'Doe',
			gender: 'female'
		};
		const { container } = render(PedigreeChart, { props: { data: mockFemale } });
		const rect = container.querySelector('.node rect');
		expect(rect?.getAttribute('fill')).toBe('#fce7f3'); // Pink for female
	});

	it('supports different layout modes', () => {
		const { container: compactContainer } = render(PedigreeChart, {
			props: { data: mockSinglePerson, layout: 'compact' }
		});
		const compactRect = compactContainer.querySelector('.node rect');
		expect(compactRect?.getAttribute('width')).toBe('120'); // Compact card width

		document.body.innerHTML = '';

		const { container: wideContainer } = render(PedigreeChart, {
			props: { data: mockSinglePerson, layout: 'wide' }
		});
		const wideRect = wideContainer.querySelector('.node rect');
		expect(wideRect?.getAttribute('width')).toBe('160'); // Wide card width
	});

	it('keeps at least 8px between cards of different families in compact layout', () => {
		const person = (id: string, father?: PedigreeNode, mother?: PedigreeNode): PedigreeNode => ({
			id,
			given_name: id,
			surname: 'Doe',
			father,
			mother
		});
		// Both grandparent couples: the father's mother and mother's father sit side by side
		const data = person(
			'1',
			person('2', person('4'), person('5')),
			person('3', person('6'), person('7'))
		);
		const { container } = render(PedigreeChart, { props: { data, layout: 'compact' } });

		const rows = new Map<number, number[]>();
		for (const node of container.querySelectorAll('.node')) {
			const [, x, y] = node.getAttribute('transform')!.match(/translate\(([-\d.]+),([-\d.]+)\)/)!;
			rows.set(Number(y), [...(rows.get(Number(y)) ?? []), Number(x)]);
		}
		const cardWidth = Number(container.querySelector('.node rect')!.getAttribute('width'));
		const gaps = [...rows.values()].flatMap((xs) =>
			xs
				.sort((a, b) => a - b)
				.slice(1)
				.map((x, i) => x - xs[i] - cardWidth)
		);
		expect(gaps.length).toBeGreaterThan(0);
		expect(Math.min(...gaps)).toBeGreaterThanOrEqual(8);
	});

	it('renders name text in nodes', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const texts = container.querySelectorAll('.node text');
		const textContents = Array.from(texts).map((t) => t.textContent);
		expect(textContents).toContain('John');
		expect(textContents).toContain('Doe');
	});

	it('renders birth-death dates', () => {
		const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
		const texts = container.querySelectorAll('.node text');
		const textContents = Array.from(texts).map((t) => t.textContent);
		expect(textContents).toContain('1950 - 2020');
	});

	it('renders BC years as "N BC", never as negative numbers (#1066)', () => {
		const bcPerson: PedigreeNode = {
			...mockSinglePerson,
			birth_date: { year: -1850 },
			death_date: { year: -1790 }
		};
		const { container } = render(PedigreeChart, { props: { data: bcPerson } });
		const textContents = Array.from(container.querySelectorAll('.node text')).map(
			(t) => t.textContent
		);
		expect(textContents).toContain('1850 BC - 1790 BC');
		expect(textContents.join(' ')).not.toContain('-1850');
	});

	it('calls onPersonClick when node is clicked', async () => {
		const clickHandler = vi.fn();
		const { container } = render(PedigreeChart, {
			props: { data: mockSinglePerson, onPersonClick: clickHandler }
		});

		const node = container.querySelector('.node');
		expect(node).not.toBeNull();

		// Simulate click event
		node?.dispatchEvent(new MouseEvent('click', { bubbles: true }));

		expect(clickHandler).toHaveBeenCalledWith('1');
	});

	it('truncates long names with ellipsis', () => {
		const longNamePerson: PedigreeNode = {
			id: '1',
			given_name: 'Alexander-Christopher-William',
			surname: 'Van-Der-Berg-Smith-Johnson'
		};
		const { container } = render(PedigreeChart, { props: { data: longNamePerson } });
		const texts = container.querySelectorAll('.node text');
		const textContents = Array.from(texts).map((t) => t.textContent);
		// Should be truncated with an ellipsis
		const truncatedTexts = textContents.filter((t) => t?.endsWith('…'));
		expect(truncatedTexts.length).toBeGreaterThan(0);
	});

	it('fits a 22-character unbroken given name and surname inside the card (#1213)', () => {
		const person: PedigreeNode = { id: '1', given_name: 'MWOLLSTONECRAFTWHEWELL', surname: 'MWOLLSTONECRAFTWHEWELL' };
		const { container } = render(PedigreeChart, { props: { data: person } });
		const width = Number(container.querySelector('.node-card')!.getAttribute('width'));
		const lines = Array.from(container.querySelectorAll('.node text')).slice(0, 2) as SVGTextElement[];
		for (const line of lines) {
			expect(line.textContent).toMatch(/…$/);
			expect(line.getComputedTextLength()).toBeLessThanOrEqual(cardTextWidth(width));
		}
		expect(container.querySelector('.node title')?.textContent).toBe('MWOLLSTONECRAFTWHEWELL MWOLLSTONECRAFTWHEWELL');
	});

	it('shows the profile photo on the card, and a silhouette when there is none (#1871)', () => {
		const person: PedigreeNode = {
			id: '1',
			given_name: 'Ann',
			surname: 'Lee',
			profile_photo_id: 'photo-1'
		};
		const { container } = render(PedigreeChart, { props: { data: person } });
		const image = container.querySelector('.node [data-testid="card-photo-image"]');
		expect(image?.getAttribute('href')).toContain('/media/photo-1/thumbnail');
		expect(container.querySelector('.node .card-photo path')).not.toBeNull();

		const { container: none } = render(PedigreeChart, { props: { data: { id: '2', given_name: 'Bo' } } });
		expect(none.querySelector('.node .card-photo path')).not.toBeNull();
		expect(none.querySelector('[data-testid="card-photo-image"]')).toBeNull();
	});

	it('truncates at a word boundary and shows the full name as a tooltip', () => {
		const person: PedigreeNode = {
			id: '1',
			given_name: 'Beatrice Mary Victoria',
			surname: 'Saxe-Coburg'
		};
		const { container } = render(PedigreeChart, { props: { data: person } });
		expect(container.querySelector('.node text.given-name')?.textContent).toBe('Beatrice…');
		expect(container.querySelector('.node title')?.textContent).toBe(
			'Beatrice Mary Victoria Saxe-Coburg'
		);
	});

	it('leaves the surname line blank when there is no surname', () => {
		const person: PedigreeNode = { id: '1', given_name: 'Ælfgifu', surname: '' };
		const { container } = render(PedigreeChart, { props: { data: person } });
		const texts = Array.from(container.querySelectorAll('.node text')).map((t) => t.textContent);
		expect(texts).toContain('Ælfgifu');
		expect(texts).not.toContain('?');
		expect(container.querySelector('.node title')?.textContent).toBe('Ælfgifu');
	});

	it('leaves the given-name line blank when there is no given name', () => {
		const person: PedigreeNode = { id: '1', given_name: '', surname: 'Tudor' };
		const { container } = render(PedigreeChart, { props: { data: person } });
		const texts = Array.from(container.querySelectorAll('.node text')).map((t) => t.textContent);
		expect(texts.slice(0, 2)).toEqual(['', 'Tudor']);
		expect(texts).not.toContain('?');
		expect(container.querySelector('.node title')?.textContent).toBe('Tudor');
	});

	it('reads Unknown when there is no name at all', () => {
		const person: PedigreeNode = { id: '1', given_name: '', surname: '' };
		const { container } = render(PedigreeChart, { props: { data: person } });
		const texts = Array.from(container.querySelectorAll('.node text')).map((t) => t.textContent);
		expect(texts.slice(0, 2)).toEqual(['Unknown', '']);
		expect(texts).not.toContain('?');
	});

	it('handles missing dates gracefully', () => {
		const noDatesPerson: PedigreeNode = {
			id: '1',
			given_name: 'Unknown',
			surname: 'Person'
		};
		const { container } = render(PedigreeChart, { props: { data: noDatesPerson } });
		const texts = container.querySelectorAll('.node text');
		// Date line should be empty or not present
		const textContents = Array.from(texts).map((t) => t.textContent?.trim());
		const nonEmptyTexts = textContents.filter((t) => t && t.length > 0);
		expect(nonEmptyTexts).toContain('Unknown');
		expect(nonEmptyTexts).toContain('Person');
	});

	it('renders with birth only date format', () => {
		const birthOnlyPerson: PedigreeNode = {
			id: '1',
			given_name: 'Test',
			surname: 'Person',
			birth_date: { year: 1990 }
		};
		const { container } = render(PedigreeChart, { props: { data: birthOnlyPerson } });
		const texts = container.querySelectorAll('.node text');
		const textContents = Array.from(texts).map((t) => t.textContent);
		expect(textContents).toContain('b. 1990');
	});

	// Collapse/Expand functionality tests
	describe('collapse/expand functionality', () => {
		it('renders collapse toggle buttons on nodes with ancestors', () => {
			const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			const toggleButtons = container.querySelectorAll('.collapse-toggle');
			// Root node (John) has ancestors, so should have a toggle
			expect(toggleButtons.length).toBe(1);
		});

		it('gives each toggle a touch target bigger than the drawn button', () => {
			const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			const hit = container.querySelector('.collapse-toggle .toggle-hit-area');
			const button = container.querySelector('.collapse-toggle .toggle-button');
			// 28 chart units stay at least 24px across at the smallest initial zoom
			const [minFit] = FIT_SCALE_RANGE;
			expect(Number(hit?.getAttribute('r')) * 2 * minFit).toBeGreaterThanOrEqual(24);
			expect(Number(hit?.getAttribute('r'))).toBeGreaterThan(Number(button?.getAttribute('r')));
		});

		it('does not render collapse toggle on nodes without ancestors', () => {
			const { container } = render(PedigreeChart, { props: { data: mockSinglePerson } });
			const toggleButtons = container.querySelectorAll('.collapse-toggle');
			expect(toggleButtons.length).toBe(0);
		});

		it('shows minus sign by default for expanded branches', () => {
			const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			const toggleText = container.querySelector('.toggle-text');
			expect(toggleText?.textContent).toBe('-');
		});

		it('renders multiple toggle buttons for multi-generation trees', () => {
			const { container } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			const toggleButtons = container.querySelectorAll('.collapse-toggle');
			// Root has ancestors, father has ancestors (2 grandparents)
			// Root (1 toggle) + Father (1 toggle) = 2 toggles
			expect(toggleButtons.length).toBe(2);
		});

		it('collapses branch when toggle is clicked', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Initial state: 5 nodes (John, Robert, Mary, William, Elizabeth)
			let nodes = container.querySelectorAll('.node');
			expect(nodes.length).toBe(5);

			// Call toggleCollapse on the father (Robert) to collapse his ancestors
			component.toggleCollapse('2');

			// Wait for debounce (50ms) + animation (300ms) + buffer
			await new Promise(resolve => setTimeout(resolve, 100));

			// After collapsing Robert's ancestors, check that collapsed state works
			expect(component.isCollapsed('2')).toBe(true);

			// The nodeMap should reflect the collapsed state
			expect(component.hasNode('4')).toBe(false); // William should not be in visible nodes
			expect(component.hasNode('5')).toBe(false); // Elizabeth should not be in visible nodes
			expect(component.hasNode('2')).toBe(true); // Robert should still be visible
		});

		it('expands branch when collapsed toggle is clicked', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Collapse first
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			expect(component.isCollapsed('2')).toBe(true);
			expect(component.hasNode('4')).toBe(false);

			// Expand again
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Should be expanded - grandparents visible again
			expect(component.isCollapsed('2')).toBe(false);
			expect(component.hasNode('4')).toBe(true); // William back in tree
			expect(component.hasNode('5')).toBe(true); // Elizabeth back in tree
		});

		it('shows ancestor count badge when collapsed', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Collapse the father's ancestors
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Should show ancestor badge
			const badge = container.querySelector('.ancestor-badge');
			expect(badge).not.toBeNull();

			// Badge should show +2 (William and Elizabeth)
			const badgeText = badge?.querySelector('text');
			expect(badgeText?.textContent).toBe('+2');

			// The fit policy's minimum scale assumes no chart text is smaller than this
			for (const text of container.querySelectorAll('text')) {
				expect(parseFloat(text.getAttribute('font-size') ?? '')).toBeGreaterThanOrEqual(MIN_CARD_FONT_PX);
			}
		});

		it('shows correct ancestor count for deeper trees', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockFourGenerations } });

			// Collapse William's ancestors (has 2 great-grandparents)
			component.toggleCollapse('4');
			await new Promise(resolve => setTimeout(resolve, 100));

			const badges = container.querySelectorAll('.ancestor-badge');
			// William's badge should show +2 (James and Sarah)
			const badgeTexts = Array.from(badges).map(b => b.querySelector('text')?.textContent);
			expect(badgeTexts).toContain('+2');
		});

		it('shows plus sign when collapsed', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Collapse
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Find the toggle for Robert (the collapsed node)
			const toggleTexts = container.querySelectorAll('.toggle-text');
			const toggleTextContents = Array.from(toggleTexts).map(t => t.textContent);
			expect(toggleTextContents).toContain('+');
		});

		it('removes links when branch is collapsed', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Initial state: check that grandparents are in the tree
			expect(component.hasNode('4')).toBe(true); // William
			expect(component.hasNode('5')).toBe(true); // Elizabeth

			// Collapse Robert's ancestors
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// After collapse, grandparents should not be in the node map
			// (links between Robert and his parents won't exist in the tree structure)
			expect(component.isCollapsed('2')).toBe(true);
			expect(component.hasNode('4')).toBe(false);
			expect(component.hasNode('5')).toBe(false);
		});

		it('does not trigger person click when clicking toggle', async () => {
			const clickHandler = vi.fn();
			const { container } = render(PedigreeChart, {
				props: { data: mockPersonWithParents, onPersonClick: clickHandler }
			});

			const toggleButton = container.querySelector('.collapse-toggle');
			expect(toggleButton).not.toBeNull();

			// Click the toggle button
			toggleButton?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
			await new Promise(resolve => setTimeout(resolve, 100));

			// Person click should not have been called because event.stopPropagation
			expect(clickHandler).not.toHaveBeenCalled();
		});

		it('isCollapsed returns correct state', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Initially not collapsed
			expect(component.isCollapsed('2')).toBe(false);

			// Collapse
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Now collapsed
			expect(component.isCollapsed('2')).toBe(true);

			// Expand
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Not collapsed again
			expect(component.isCollapsed('2')).toBe(false);
		});

		it('expandAll expands all collapsed branches', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockFourGenerations } });

			// Collapse multiple branches
			component.toggleCollapse('2'); // Collapse Robert's ancestors
			await new Promise(resolve => setTimeout(resolve, 100));

			component.toggleCollapse('1'); // Collapse John's ancestors
			await new Promise(resolve => setTimeout(resolve, 100));

			expect(component.isCollapsed('1')).toBe(true);
			expect(component.isCollapsed('2')).toBe(true);

			// Expand all
			component.expandAll();
			await new Promise(resolve => setTimeout(resolve, 100));

			// Should be back to full tree - all nodes visible
			expect(component.isCollapsed('1')).toBe(false);
			expect(component.isCollapsed('2')).toBe(false);
			expect(component.hasNode('4')).toBe(true); // William back in tree
			expect(component.hasNode('8')).toBe(true); // James back in tree
		});

		it('collapseAll collapses all nodes with ancestors', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Collapse all
			component.collapseAll();
			await new Promise(resolve => setTimeout(resolve, 100));

			// All nodes with ancestors should be collapsed
			expect(component.isCollapsed('1')).toBe(true); // John collapsed
			expect(component.isCollapsed('2')).toBe(true); // Robert collapsed

			// Only root should be in the visible tree
			expect(component.hasNode('1')).toBe(true);
			expect(component.hasNode('2')).toBe(false); // Robert not visible (collapsed by John)
			expect(component.hasNode('3')).toBe(false); // Mary not visible
		});

		it('debounces rapid toggle operations', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Rapidly toggle multiple times (each call cancels the previous debounce)
			// The debounce is 50ms, so rapid calls should only trigger once
			component.toggleCollapse('2');
			component.toggleCollapse('2');
			component.toggleCollapse('2');

			// Immediately after, state should still be unchanged (debounce not fired)
			expect(component.isCollapsed('2')).toBe(false);

			// Wait for debounce to fire
			await new Promise(resolve => setTimeout(resolve, 100));

			// Final state should reflect last toggle (odd number of toggles = collapsed)
			expect(component.isCollapsed('2')).toBe(true);
			expect(component.hasNode('4')).toBe(false); // William not visible
		});
	});

	// Navigation tests with collapsed branches
	describe('navigation with collapsed branches', () => {
		it('getFatherId returns father ID from original data', async () => {
			const { component } = render(PedigreeChart, {
				props: { data: mockThreeGenerations, selectedPersonId: '1' }
			});

			// Father should be accessible initially
			expect(component.getFatherId()).toBe('2');

			// Collapse root (hide all ancestors)
			component.toggleCollapse('1');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Father is not in visible nodes, but getFatherId works on original data
			// So it should still return the father ID from the data
			expect(component.getFatherId()).toBe('2');
		});

		it('hasNode returns false for collapsed ancestors', async () => {
			const { component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });

			// Initially William should be in the tree
			expect(component.hasNode('4')).toBe(true);

			// Collapse Robert's ancestors
			component.toggleCollapse('2');
			await new Promise(resolve => setTimeout(resolve, 100));

			// Now William should not be in visible nodes
			expect(component.hasNode('4')).toBe(false);
		});
	});
	describe('layering (#1025)', () => {
		it('draws links in a layer below the node layer', () => {
			const { container } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			expect(container.querySelectorAll('g.links > .link')).toHaveLength(4);
			expect(container.querySelectorAll('g.nodes > .node')).toHaveLength(5);
		});

		it('keeps every link before every node after a collapse and expand', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			// Wait out the 300ms exit transition, so the expand re-enters the links
			component.toggleCollapse('2');
			await wait(450);
			component.toggleCollapse('2');
			await wait(100);

			const links = [...container.querySelectorAll('.link')];
			const nodes = [...container.querySelectorAll('.node')];
			expect(links.length).toBeGreaterThanOrEqual(4);
			expect(allPrecede(links, nodes)).toBe(true);
		});
	});

	describe('keyboard collapse toggles (#1100)', () => {
		function toggleOf(container: Element, name: RegExp): Element {
			const toggle = [...container.querySelectorAll('.collapse-toggle')].find((t) =>
				name.test(t.getAttribute('aria-label') ?? '')
			);
			expect(toggle, `no toggle labelled ${name}`).toBeDefined();
			return toggle!;
		}

		it('makes each toggle a focusable, labelled button that reports its state', () => {
			const { container } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			const toggle = toggleOf(container, /Robert Doe/);
			expect(toggle.getAttribute('role')).toBe('button');
			expect(toggle.getAttribute('tabindex')).toBe('0');
			expect(toggle.getAttribute('aria-label')).toBe('Collapse ancestors of Robert Doe');
			expect(toggle.getAttribute('aria-expanded')).toBe('true');
		});

		it('toggles the branch on Enter and Space, updating the label and state', async () => {
			const onWindowKey = vi.fn();
			window.addEventListener('keydown', onWindowKey);
			try {
				const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
				const toggle = toggleOf(container, /Robert Doe/);

				toggle.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
				await wait(100);
				expect(component.isCollapsed('2')).toBe(true);
				expect(toggle.getAttribute('aria-expanded')).toBe('false');
				expect(toggle.getAttribute('aria-label')).toBe('Expand ancestors of Robert Doe');

				const space = new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true });
				toggle.dispatchEvent(space);
				await wait(100);
				expect(component.isCollapsed('2')).toBe(false);
				expect(toggle.getAttribute('aria-expanded')).toBe('true');
				// Space must not scroll the page, and neither key may reach the page shortcuts
				expect(space.defaultPrevented).toBe(true);
				expect(onWindowKey).not.toHaveBeenCalled();
			} finally {
				window.removeEventListener('keydown', onWindowKey);
			}
		});

		it('labels a re-entering toggle too', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			component.toggleCollapse('1');
			await wait(450);
			component.toggleCollapse('1');
			await wait(100);
			const robert = toggleOf(container, /Robert Doe/);
			expect(robert.getAttribute('role')).toBe('button');
			expect(robert.getAttribute('aria-expanded')).toBe('true');
		});

		it('ignores other keys', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockThreeGenerations } });
			toggleOf(container, /Robert Doe/).dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
			await wait(100);
			expect(component.isCollapsed('2')).toBe(false);
		});
	});

	describe('font-size setting (#1103)', () => {
		afterEach(() => setFontSize('normal'));

		it('draws names and dates bigger at Larger, cards and spacing included', () => {
			const normal = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			const normalName = drawnFontSize(normal.container, '.given-name');
			const normalDates = drawnFontSize(normal.container, '.dates');
			cleanup();

			setFontSize('larger');
			const larger = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			expect(drawnFontSize(larger.container, '.given-name')).toBeGreaterThanOrEqual(normalName * 1.25);
			expect(drawnFontSize(larger.container, '.dates')).toBeGreaterThanOrEqual(normalDates * 1.25);
			// Cards and spacing are drawn in the same scaled group, so text keeps fitting its card
			const card = larger.container.querySelector('.node-card');
			expect(card?.closest('.chart-content')).not.toBeNull();
			expect(larger.container.querySelector('.link')?.closest('.chart-content')).not.toBeNull();
		});

		it('redraws when the setting changes', async () => {
			const { container } = render(PedigreeChart, { props: { data: mockPersonWithParents } });
			const before = drawnFontSize(container, '.given-name');
			setFontSize('large');
			await wait(0);
			expect(drawnFontSize(container, '.given-name')).toBeCloseTo(before * 1.25);
		});
	});

	describe('zoom step after an interrupted animation (#969)', () => {
		it('steps from where the chart stopped, not from the abandoned target', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockFourGenerations } });
			const svg = container.querySelector('svg')!;
			const k = () => d3.zoomTransform(svg).k;
			component.zoomIn();
			await wait(60);
			// A touch on the chart interrupts the running zoom animation (d3-zoom's touchstart)
			d3.select(svg).interrupt();
			const stopped = k();
			component.zoomIn();
			await wait(500);
			expect(k()).toBeCloseTo(stopped * 1.2, 2);
		});

		it('steps from the current view when the touch lands before the animation starts', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockFourGenerations } });
			const svg = container.querySelector('svg')!;
			const start = d3.zoomTransform(svg).k;
			component.zoomIn();
			d3.select(svg).interrupt();
			component.zoomIn();
			await wait(500);
			expect(d3.zoomTransform(svg).k).toBeCloseTo(start * 1.2, 2);
		});

		it('still adds up rapid steps', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockFourGenerations } });
			const svg = container.querySelector('svg')!;
			const start = d3.zoomTransform(svg).k;
			component.zoomIn();
			await wait(20);
			component.zoomIn();
			await wait(20);
			component.zoomIn();
			await wait(500);
			expect(d3.zoomTransform(svg).k).toBeCloseTo(start * 1.2 ** 3, 2);
		});
	});

	describe('reset (#1098)', () => {
		beforeEach(() => setReducedMotion(true));
		afterEach(() => setReducedMotion(false));

		it('returns to the first view', async () => {
			const { container, component } = render(PedigreeChart, { props: { data: mockFourGenerations } });
			const zoomed = () => container.querySelector('svg > g')?.getAttribute('transform');
			const first = zoomed();
			component.zoomIn();
			await wait(100);
			expect(zoomed()).not.toBe(first);
			component.resetZoom();
			await wait(100);
			expect(zoomed()).toBe(first);
		});
	});

	describe('first view on a narrow chart (#1098)', () => {
		/** `generations` full generations above a root: 2 parents, 4 grandparents and so on. */
		function fullTree(generations: number, id = 'r'): PedigreeNode {
			if (generations === 0) return { id, given_name: id };
			return { id, given_name: id, father: fullTree(generations - 1, `${id}f`), mother: fullTree(generations - 1, `${id}m`) };
		}
		/** Draws the chart in a `width` x `height` box (jsdom has no layout). */
		function chartSize(width: number, height: number) {
			vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, width, height));
		}
		const count = (container: Element) => container.querySelectorAll('.node').length;
		const badges = (container: Element) => [...container.querySelectorAll('.ancestor-badge text')].map((t) => t.textContent);

		beforeEach(() => setReducedMotion(true));
		afterEach(() => {
			setReducedMotion(false);
			setFontSize('normal');
			vi.restoreAllMocks();
		});

		it('folds the generations past the parents at phone size, behind +N badges', () => {
			chartSize(343, 240);
			const { container, component } = render(PedigreeChart, { props: { data: fullTree(3), layout: 'compact' } });
			expect(count(container)).toBe(3);
			expect(badges(container)).toEqual(['+6', '+6']);
			expect(component.isCollapsed('rf')).toBe(true);
			expect(component.isCollapsed('rm')).toBe(true);
		});

		it('keeps the generations that still fit', () => {
			// Wide enough for the grandparents, not the great-grandparents
			chartSize(560, 400);
			const { container } = render(PedigreeChart, { props: { data: fullTree(3), layout: 'compact' } });
			expect(count(container)).toBe(7);
			expect(badges(container)).toEqual(['+2', '+2', '+2', '+2']);
		});

		it('draws every generation when they fit, as on a desktop', () => {
			chartSize(1250, 600);
			const { container } = render(PedigreeChart, { props: { data: fullTree(3), layout: 'compact' } });
			expect(count(container)).toBe(15);
			expect(badges(container)).toEqual([]);
		});

		it('keeps an expansion through a redraw, and Reset folds it again', async () => {
			chartSize(343, 240);
			const { container, component } = render(PedigreeChart, { props: { data: fullTree(3), layout: 'compact' } });
			const zoomed = () => container.querySelector('svg > g')?.getAttribute('transform');
			const first = zoomed();
			component.toggleCollapse('rf');
			await wait(100);
			expect(count(container)).toBe(9);

			// A redraw (here the font-size setting) is not a new first view
			setFontSize('large');
			await wait(0);
			expect(count(container)).toBe(9);
			setFontSize('normal');
			await wait(0);

			component.resetZoom();
			await wait(100);
			expect(count(container)).toBe(3);
			expect(zoomed()).toBe(first);
		});

		it('works out the first view afresh for a new root', async () => {
			chartSize(343, 240);
			const { container, component, rerender } = render(PedigreeChart, { props: { data: fullTree(3), layout: 'compact' } });
			component.expandAll();
			await wait(100);
			expect(count(container)).toBe(15);
			await rerender({ data: fullTree(3, 'other') });
			expect(count(container)).toBe(3);
		});
	});
});
