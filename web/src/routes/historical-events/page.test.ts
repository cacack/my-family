import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import HistoricalEventsPage from './+page.svelte';
import * as apiModule from '#lib/api/client.js';
import { auth } from '#lib/stores/access.svelte.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			listHistoricalEvents: vi.fn(),
			createHistoricalEvent: vi.fn(),
			updateHistoricalEvent: vi.fn(),
			deleteHistoricalEvent: vi.fn(),
			setBundledHistoricalEventHidden: vi.fn()
		}
	};
});

const { api } = apiModule as unknown as { api: Record<string, ReturnType<typeof vi.fn>> };

const fire: apiModule.HistoricalEvent = {
	id: '7f1c2a9e-0000-4000-8000-000000000001',
	origin: 'user',
	name: 'Mill fire',
	start_year: 1889,
	end_year: 1890,
	category: 'disaster',
	countries: ['Scotland'],
	citations: ['Dundee Courier, 3 Mar 1889'],
	version: 2
};
const civilWar: apiModule.HistoricalEvent = {
	id: 'wikidata:Q8676',
	origin: 'bundled',
	name: 'American Civil War',
	start_year: 1861,
	end_year: 1865,
	category: 'war',
	source_url: 'https://www.wikidata.org/wiki/Q8676',
	countries: ['United States of America', 'Confederate States of America']
};
const flu: apiModule.HistoricalEvent = {
	id: 'wikidata:Q10658304',
	origin: 'bundled',
	name: '1889–1892 flu pandemic',
	start_year: 1889,
	end_year: 1892,
	category: 'epidemic',
	source_url: 'https://www.wikidata.org/wiki/Q10658304',
	hidden: true
};

function list(items: apiModule.HistoricalEvent[]) {
	api.listHistoricalEvents.mockResolvedValue({ items, total: items.length });
}

const yours = () => screen.getByRole('region', { name: 'Entered for this tree' });
const bundled = () => screen.getByRole('region', { name: 'Included with the app' });

describe('Historical events page (#1893)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		list([civilWar, fire, flu]);
		api.createHistoricalEvent.mockResolvedValue(fire);
		api.updateHistoricalEvent.mockResolvedValue(fire);
		api.deleteHistoricalEvent.mockResolvedValue(undefined);
		api.setBundledHistoricalEventHidden.mockResolvedValue(undefined);
	});

	afterEach(() => {
		auth.phase = 'loading';
	});

	it('lists the events entered for the tree apart from the bundled ones', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		expect(within(yours()).getByText('1889–1890 · Disaster')).toBeTruthy();
		expect(within(yours()).getByText('Scotland')).toBeTruthy();
		expect(within(yours()).getByText('Dundee Courier, 3 Mar 1889')).toBeTruthy();
		expect(within(yours()).queryByText('American Civil War')).toBeNull();

		const war = within(bundled()).getByRole('link', { name: 'American Civil War' });
		expect(war.getAttribute('href')).toBe('https://www.wikidata.org/wiki/Q8676');
		expect(within(bundled()).getByText('Hidden')).toBeTruthy();
	});

	it('shows where each bundled event applied, or Worldwide (#2102)', async () => {
		render(HistoricalEventsPage);
		const war = await screen.findByRole('link', { name: 'American Civil War' });
		expect(war.closest('li')?.textContent).toContain('United States of America, Confederate States of America');
		const pandemic = within(bundled()).getByRole('link', { name: '1889–1892 flu pandemic' });
		expect(war.closest('section')).toBe(bundled());
		expect(pandemic.closest('li')?.textContent).toContain('Worldwide');
	});

	it('filters the bundled events by name', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(bundled()).getByText('American Civil War')).toBeTruthy());
		await fireEvent.input(screen.getByLabelText('Filter by name'), { target: { value: 'civil' } });
		expect(within(bundled()).queryByText('1889–1892 flu pandemic')).toBeNull();
		await fireEvent.input(screen.getByLabelText('Filter by name'), { target: { value: 'zzz' } });
		expect(within(bundled()).getByText('No event matches.')).toBeTruthy();
	});

	it('adds an event, one country and citation per line', async () => {
		list([civilWar]);
		render(HistoricalEventsPage);
		await waitFor(() => expect(screen.getByText(/No events entered yet/)).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Add Event' }));
		// One primary Add per view: the header's leaves while the form is open.
		expect(screen.getAllByRole('button', { name: 'Add Event' })).toHaveLength(1);
		const form = screen.getByRole('form', { name: 'Add historical event' });
		await fireEvent.input(within(form).getByLabelText(/Name/), { target: { value: ' County flood ' } });
		await fireEvent.input(within(form).getByLabelText(/Start year/), { target: { value: '1866' } });
		await fireEvent.change(within(form).getByLabelText(/^Category/), { target: { value: 'disaster' } });
		await fireEvent.input(within(form).getByLabelText(/^Countries/), { target: { value: 'England\n\n Wales ' } });
		list([civilWar, fire]);
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));

		await waitFor(() =>
			expect(api.createHistoricalEvent).toHaveBeenCalledWith({
				name: 'County flood',
				start_year: 1866,
				end_year: undefined,
				category: 'disaster',
				countries: ['England', 'Wales'],
				citations: undefined
			})
		);
		await waitFor(() => expect(screen.queryByRole('form')).toBeNull());
		expect(within(yours()).getByText('Mill fire')).toBeTruthy();
	});

	it('checks the years before saving', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Add Event' }));
		const form = screen.getByRole('form', { name: 'Add historical event' });
		await fireEvent.input(within(form).getByLabelText(/Name/), { target: { value: 'Flood' } });
		await fireEvent.input(within(form).getByLabelText(/Start year/), { target: { value: '1866' } });
		await fireEvent.input(within(form).getByLabelText(/End year/), { target: { value: '1866' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));
		expect((await screen.findByRole('alert')).textContent).toContain('End year must be after the start year');
		expect(api.createHistoricalEvent).not.toHaveBeenCalled();

		await fireEvent.input(within(form).getByLabelText(/Start year/), { target: { value: 'about 1866' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Start year must be a year'));
	});

	it('starts with no category, asks for one, and offers Other (#2101)', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Add Event' }));
		const form = screen.getByRole('form', { name: 'Add historical event' });
		const category = within(form).getByLabelText(/^Category/) as HTMLSelectElement;
		await waitFor(() => expect(document.activeElement).toBe(within(form).getByLabelText(/Name/)));
		expect(category.value).toBe('');
		expect(within(category).getByRole('option', { name: 'Other' })).toBeTruthy();
		await fireEvent.input(within(form).getByLabelText(/Name/), { target: { value: 'Mill strike' } });
		await fireEvent.input(within(form).getByLabelText(/Start year/), { target: { value: '1911' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));
		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('Choose a category');
		expect(api.createHistoricalEvent).not.toHaveBeenCalled();
		expect(category.getAttribute('aria-invalid')).toBe('true');
		expect(category.getAttribute('aria-describedby')).toBe(alert.id);
		expect(document.activeElement).toBe(category);

		await fireEvent.change(category, { target: { value: 'other' } });
		expect(category.getAttribute('aria-invalid')).toBeNull();
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));
		await waitFor(() => expect(api.createHistoricalEvent).toHaveBeenCalledWith(expect.objectContaining({ name: 'Mill strike', category: 'other' })));
	});

	it('shows the server’s refusal of a save', async () => {
		api.createHistoricalEvent.mockRejectedValue({ message: 'countries: "a, b" is not one place part' });
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Add Event' }));
		const form = screen.getByRole('form', { name: 'Add historical event' });
		await fireEvent.input(within(form).getByLabelText(/Name/), { target: { value: 'Flood' } });
		await fireEvent.input(within(form).getByLabelText(/Start year/), { target: { value: '1866' } });
		await fireEvent.change(within(form).getByLabelText(/^Category/), { target: { value: 'disaster' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Add Event' }));
		expect((await screen.findByRole('alert')).textContent).toContain('is not one place part');
	});

	it('edits an event, clearing what was emptied', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Edit Mill fire' }));
		const form = screen.getByRole('form', { name: 'Edit historical event' });
		expect((within(form).getByLabelText(/^Countries/) as HTMLTextAreaElement).value).toBe('Scotland');
		await fireEvent.input(within(form).getByLabelText(/End year/), { target: { value: '' } });
		await fireEvent.input(within(form).getByLabelText(/^Citations/), { target: { value: '' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
		await waitFor(() =>
			expect(api.updateHistoricalEvent).toHaveBeenCalledWith(fire.id, {
				version: 2,
				name: 'Mill fire',
				start_year: 1889,
				end_year: null,
				category: 'disaster',
				countries: ['Scotland'],
				citations: null
			})
		);
	});

	it('deletes an event once confirmed', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Delete Mill fire' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(api.deleteHistoricalEvent).toHaveBeenCalledWith(fire.id, 2));
	});

	it('hides a bundled event and shows a hidden one again', async () => {
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(bundled()).getByText('American Civil War')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War' }));
		await waitFor(() => expect(api.setBundledHistoricalEventHidden).toHaveBeenCalledWith('wikidata:Q8676', true));
		expect(await screen.findByRole('button', { name: 'Show American Civil War' })).toBeTruthy();

		await fireEvent.click(screen.getByRole('button', { name: 'Show 1889–1892 flu pandemic' }));
		await waitFor(() => expect(api.setBundledHistoricalEventHidden).toHaveBeenCalledWith('wikidata:Q10658304', false));
		expect(await screen.findByRole('button', { name: 'Hide 1889–1892 flu pandemic' })).toBeTruthy();
	});

	it('says when hiding fails', async () => {
		api.setBundledHistoricalEventHidden.mockRejectedValue(new Error('down'));
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(bundled()).getByText('American Civil War')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War' }));
		expect((await screen.findByRole('alert')).textContent).toContain('down');
	});

	const conflict = { status: 409, code: 'VERSION_CONFLICT', message: 'Version conflict' };

	it('keeps the typed edit and takes the latest version when someone else saved first', async () => {
		api.updateHistoricalEvent.mockRejectedValueOnce(conflict);
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Edit Mill fire' }));
		const form = screen.getByRole('form', { name: 'Edit historical event' });
		await fireEvent.input(within(form).getByLabelText(/Name/), { target: { value: 'Great mill fire' } });
		list([civilWar, { ...fire, version: 3 }, flu]);
		await fireEvent.click(within(form).getByRole('button', { name: 'Save' }));

		expect((await screen.findByRole('alert')).textContent).toContain('Someone else changed this event');
		expect((within(form).getByLabelText(/Name/) as HTMLInputElement).value).toBe('Great mill fire');
		await fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(api.updateHistoricalEvent).toHaveBeenLastCalledWith(fire.id, expect.objectContaining({ version: 3, name: 'Great mill fire' })));
	});

	it('does not retry a delete of a version nobody confirmed', async () => {
		api.deleteHistoricalEvent.mockRejectedValueOnce(conflict);
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Delete Mill fire' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(within(dialog).getByText(/Someone else changed this event/)).toBeTruthy());
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(within(dialog).getByText(/Someone else changed this event/)).toBeTruthy());
		expect(api.deleteHistoricalEvent).toHaveBeenCalledTimes(1);
	});

	it('keeps each hide in flight disabled until its own request settles', async () => {
		let settleWar: () => void = () => {};
		api.setBundledHistoricalEventHidden.mockImplementation((id: string) =>
			id === civilWar.id ? new Promise<void>((resolve) => (settleWar = resolve)) : Promise.resolve()
		);
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(bundled()).getByText('American Civil War')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Show 1889–1892 flu pandemic' }));
		await screen.findByRole('button', { name: 'Hide 1889–1892 flu pandemic' });
		expect((screen.getByRole('button', { name: 'Hide American Civil War' }) as HTMLButtonElement).disabled).toBe(true);
		settleWar();
		await waitFor(() => expect((screen.getByRole('button', { name: 'Show American Civil War' }) as HTMLButtonElement).disabled).toBe(false));
	});

	it('reads the list again when a hide lands while it loads', async () => {
		let settleHide: () => void = () => {};
		let settleList: (v: unknown) => void = () => {};
		api.setBundledHistoricalEventHidden.mockImplementation(() => new Promise<void>((resolve) => (settleHide = resolve)));
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(bundled()).getByText('American Civil War')).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Hide American Civil War' }));
		// A save starts a load that reads the war as shown; the hide then lands first.
		api.listHistoricalEvents.mockImplementationOnce(() => new Promise((resolve) => (settleList = resolve)));
		await fireEvent.click(screen.getByRole('button', { name: 'Edit Mill fire' }));
		await fireEvent.click(within(screen.getByRole('form')).getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(api.listHistoricalEvents).toHaveBeenCalledTimes(2));
		settleHide();
		await waitFor(() => expect(api.setBundledHistoricalEventHidden).toHaveBeenCalled());
		list([{ ...civilWar, hidden: true }, fire, flu]);
		settleList({ items: [civilWar, fire, flu], total: 3 });

		expect(await screen.findByRole('button', { name: 'Show American Civil War' })).toBeTruthy();
		expect(api.listHistoricalEvents).toHaveBeenCalledTimes(3);
	});

	it('offers a viewer no controls', async () => {
		auth.phase = 'visitor';
		render(HistoricalEventsPage);
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
		expect(screen.queryByRole('button', { name: /Add Event|Edit|Delete|Hide|Show/ })).toBeNull();
	});

	it('offers a retry when the list fails to load', async () => {
		api.listHistoricalEvents.mockRejectedValueOnce(new Error('down'));
		render(HistoricalEventsPage);
		await waitFor(() => expect(screen.getByText(/Failed to load historical events/)).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: /Retry|Try again/ }));
		await waitFor(() => expect(within(yours()).getByText('Mill fire')).toBeTruthy());
	});
});
