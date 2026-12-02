import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import LifeEventSection from './LifeEventSection.svelte';
import * as apiModule from '#lib/api/client.js';
import type { LifeEvent } from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';
import { PERSON_LIFE_EVENT_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPersonLifeEvents: vi.fn(),
			createPersonLifeEvent: vi.fn(),
			updateLifeEvent: vi.fn(),
			deleteLifeEvent: vi.fn()
		}
	};
});

const PERSON_ID = 'p1';
const api = vi.mocked(apiModule.api);

function lifeEvent(overrides: Partial<LifeEvent> = {}): LifeEvent {
	return {
		id: 'e1',
		owner_type: 'person',
		owner_id: PERSON_ID,
		fact_type: 'person_residence',
		is_negated: false,
		version: 3,
		...overrides
	};
}

const burial = lifeEvent({
	id: 'burial',
	fact_type: 'person_burial',
	date: { raw: '18 MAR 1901', year: 1901, month: 3, day: 18 },
	place: 'St. Patrick Cemetery, Lowell',
	version: 1
});
const service = lifeEvent({
	id: 'service',
	fact_type: 'person_generic_event',
	type_detail: 'Military service',
	date: { raw: 'BET 1862 AND 1865', qualifier: 'bet', year: 1862, year2: 1865 },
	place: 'New Orleans, Louisiana',
	description: 'Private, Co. G, 30th Massachusetts Infantry',
	version: 2
});
const undated = lifeEvent({ id: 'undated', fact_type: 'person_confirmation', place: 'Skibbereen' });
const noDeath = lifeEvent({ id: 'no-death', fact_type: 'person_death', is_negated: true });
const deathDetail = lifeEvent({ id: 'death-detail', fact_type: 'person_death', cause: 'Drowned', holds_record_detail: true });

function list(...items: LifeEvent[]) {
	return { items, total: items.length };
}

function rowFor(text: string): HTMLElement {
	return screen.getByText(text).closest('li')!;
}

async function editRow(text: string) {
	await screen.findByText(text);
	await fireEvent.click(within(rowFor(text)).getByRole('button', { name: 'Edit' }));
	return screen.getByRole('form', { name: /^Edit / }) as HTMLFormElement;
}

describe('LifeEventSection', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		signInAs('editor');
		api.getPersonLifeEvents.mockResolvedValue(list(service, burial, undated));
	});

	describe('list', () => {
		it("shows each event's type, detail, date, place and description in the order the API gives (date order, undated last)", async () => {
			render(LifeEventSection, { personId: PERSON_ID });

			await screen.findByText('Burial');
			const rows = screen.getAllByRole('listitem');
			expect(rows.map((row) => row.querySelector('.event-type strong')?.textContent)).toEqual([
				'Event',
				'Burial',
				'Confirmation'
			]);
			const first = within(rows[0]);
			expect(first.getByText('BET 1862 AND 1865')).toBeTruthy();
			expect(first.getByText('· Military service')).toBeTruthy();
			expect(first.getByText('New Orleans, Louisiana')).toBeTruthy();
			expect(first.getByText('Private, Co. G, 30th Massachusetts Infantry')).toBeTruthy();
			expect(within(rows[2]).getByText('No date')).toBeTruthy();
			expect(api.getPersonLifeEvents).toHaveBeenCalledWith(PERSON_ID);
		});

		it('labels a negative assertion as what did not happen, with no controls', async () => {
			api.getPersonLifeEvents.mockResolvedValue(list(noDeath));
			render(LifeEventSection, { personId: PERSON_ID });

			const row = rowFor(await screen.findByText('No death').then((el) => el.textContent!));
			expect(within(row).queryByText('Death')).toBeNull();
			expect(within(row).queryByRole('button')).toBeNull();
		});

		it("leaves out a row holding the record death's detail and hands it to the page", async () => {
			const onLoaded = vi.fn();
			api.getPersonLifeEvents.mockResolvedValue(list(burial, deathDetail));
			render(LifeEventSection, { personId: PERSON_ID, onLoaded });

			await screen.findByText('Burial');
			expect(screen.getAllByRole('listitem')).toHaveLength(1);
			expect(onLoaded).toHaveBeenCalledWith([burial, deathDetail]);
		});

		it('shows an empty state for a person with none', async () => {
			api.getPersonLifeEvents.mockResolvedValue(list());
			render(LifeEventSection, { personId: PERSON_ID });

			expect(await screen.findByText('No life events yet.')).toBeTruthy();
			expect(screen.queryByRole('list')).toBeNull();
		});

		it('offers a retry when the list fails to load', async () => {
			vi.spyOn(console, 'error').mockImplementation(() => {});
			api.getPersonLifeEvents.mockRejectedValueOnce(new Error('boom'));
			render(LifeEventSection, { personId: PERSON_ID });

			await fireEvent.click(await screen.findByRole('button', { name: 'Retry' }));
			expect(await screen.findByText('Burial')).toBeTruthy();
		});
		it("ignores the last person's list when it arrives after the next person's", async () => {
			const onLoaded = vi.fn();
			let resolveFirst!: (value: ReturnType<typeof list>) => void;
			api.getPersonLifeEvents
				.mockReturnValueOnce(new Promise((resolve) => (resolveFirst = resolve)))
				.mockResolvedValueOnce(list(lifeEvent({ id: 'b-burial', owner_id: 'p2', fact_type: 'person_burial' })));
			const { rerender } = render(LifeEventSection, { personId: PERSON_ID, onLoaded });

			await rerender({ personId: 'p2', onLoaded });
			await screen.findByText('Burial');
			resolveFirst(list(service, deathDetail));
			await new Promise((resolve) => setTimeout(resolve, 0));

			expect(screen.queryByText('Event')).toBeNull();
			expect(onLoaded).toHaveBeenCalledTimes(1);
			expect(onLoaded.mock.calls[0][0][0].owner_id).toBe('p2');
		});

		it('hands the page nothing from a read that lands after the section is gone', async () => {
			const onLoaded = vi.fn();
			let resolveFirst!: (value: ReturnType<typeof list>) => void;
			api.getPersonLifeEvents.mockReturnValueOnce(new Promise((resolve) => (resolveFirst = resolve)));
			const { unmount } = render(LifeEventSection, { personId: PERSON_ID, onLoaded });

			unmount();
			resolveFirst(list(deathDetail));
			await new Promise((resolve) => setTimeout(resolve, 0));

			expect(onLoaded).not.toHaveBeenCalled();
		});
	});

	describe('add', () => {
		it('offers only the types the API accepts for a person, not birth or death', async () => {
			render(LifeEventSection, { personId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));

			const options = within(screen.getByLabelText(/^Type/)).getAllByRole('option') as HTMLOptionElement[];
			const offered = options.filter((o) => !o.disabled).map((o) => o.value);
			expect(offered).toEqual(PERSON_LIFE_EVENT_TYPE_OPTIONS.map((o) => o.value));
			expect(offered).not.toContain('person_birth');
			expect(offered).not.toContain('person_death');
		});

		it('saves the type, date, place, description and detail and lists the new event without a page reload', async () => {
			const added = lifeEvent({ id: 'new', fact_type: 'person_emigration', type_detail: 'Assisted passage' });
			api.createPersonLifeEvent.mockResolvedValue(added);
			render(LifeEventSection, { personId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));

			await fireEvent.change(screen.getByLabelText(/^Type/), { target: { value: 'person_emigration' } });
			await fireEvent.input(screen.getByLabelText(/^Detail/), { target: { value: ' Assisted passage ' } });
			await fireEvent.input(screen.getByLabelText('Date'), { target: { value: 'APR 1851' } });
			await fireEvent.input(screen.getByLabelText('Place'), { target: { value: 'Queenstown, Cork' } });
			await fireEvent.input(screen.getByLabelText('Description'), { target: { value: 'Sailed on the Emerald Isle' } });
			api.getPersonLifeEvents.mockResolvedValue(list(added, service, burial, undated));
			await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

			await waitFor(() =>
				expect(api.createPersonLifeEvent).toHaveBeenCalledWith(PERSON_ID, {
					fact_type: 'person_emigration',
					type_detail: 'Assisted passage',
					date: 'APR 1851',
					place: 'Queenstown, Cork',
					description: 'Sailed on the Emerald Isle'
				})
			);
			expect(await screen.findByText('Emigration')).toBeTruthy();
			expect(screen.queryByRole('form')).toBeNull();
			expect(screen.getAllByRole('listitem')).toHaveLength(4);
		});

		it('asks for a type before saving', async () => {
			render(LifeEventSection, { personId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));
			await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

			expect((await screen.findByRole('alert')).textContent).toContain('Choose a type.');
			expect(api.createPersonLifeEvent).not.toHaveBeenCalled();
		});
	});

	describe('edit', () => {
		it('sends only the changed fields, clearing an emptied one, and shows the saved event', async () => {
			api.updateLifeEvent.mockResolvedValue(service);
			render(LifeEventSection, { personId: PERSON_ID });
			const form = await editRow('· Military service');

			expect((within(form).getByLabelText('Date') as HTMLInputElement).value).toBe('BET 1862 AND 1865');
			await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Baton Rouge, Louisiana' } });
			await fireEvent.input(within(form).getByLabelText('Description'), { target: { value: '' } });
			api.getPersonLifeEvents.mockResolvedValue(
				list({ ...service, place: 'Baton Rouge, Louisiana', description: undefined, version: 3 }, burial, undated)
			);
			await fireEvent.submit(form);

			await waitFor(() =>
				expect(api.updateLifeEvent).toHaveBeenCalledWith('service', {
					version: 2,
					place: 'Baton Rouge, Louisiana',
					description: null
				})
			);
			expect(await screen.findByText('Baton Rouge, Louisiana')).toBeTruthy();
			expect(screen.queryByRole('form')).toBeNull();
		});

		it('keeps the edit through a stale version with the save-conflict flow, and saves it over the latest', async () => {
			api.updateLifeEvent
				.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' })
				.mockResolvedValueOnce(service);
			render(LifeEventSection, { personId: PERSON_ID });
			const form = await editRow('· Military service');

			await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Baton Rouge' } });
			// Someone else changed the description meanwhile.
			const latest = { ...service, description: 'Corporal', version: 5 };
			api.getPersonLifeEvents.mockResolvedValue(list(latest, burial, undated));
			await fireEvent.submit(form);

			const alert = await screen.findByText(/was changed elsewhere while you were editing/);
			const conflict = alert.closest('[role="alert"]') as HTMLElement;
			expect(within(conflict).getByTestId('mine').textContent).toBe('Baton Rouge');
			expect(within(conflict).getByTestId('latest').textContent).toBe('New Orleans, Louisiana');
			// The edit is still in the form.
			expect((within(form).getByLabelText('Place') as HTMLInputElement).value).toBe('Baton Rouge');

			await fireEvent.click(within(conflict).getByRole('button', { name: 'Save my edits' }));
			await waitFor(() => expect(api.updateLifeEvent).toHaveBeenCalledTimes(2));
			expect(api.updateLifeEvent.mock.calls[1]).toEqual(['service', { version: 5, place: 'Baton Rouge' }]);
		});

		it("takes the latest version when asked, dropping the user's edit", async () => {
			api.updateLifeEvent.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
			render(LifeEventSection, { personId: PERSON_ID });
			const form = await editRow('· Military service');
			await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Baton Rouge' } });
			api.getPersonLifeEvents.mockResolvedValue(list({ ...service, place: 'Mobile, Alabama', version: 5 }, burial, undated));
			await fireEvent.submit(form);

			await fireEvent.click(await screen.findByRole('button', { name: 'Use the latest version' }));
			expect((within(form).getByLabelText('Place') as HTMLInputElement).value).toBe('Mobile, Alabama');
		});

		it("shows a date the server rejects on the date field with the server's message", async () => {
			api.updateLifeEvent.mockRejectedValue({
				status: 400,
				code: 'VALIDATION_ERROR',
				message: 'invalid input: date: "31 FEB 1900" is not a real calendar date',
				details: { field: 'date', unreadable: false }
			});
			render(LifeEventSection, { personId: PERSON_ID });
			const form = await editRow('· Military service');
			const date = within(form).getByLabelText('Date');
			await fireEvent.input(date, { target: { value: '31 FEB 1900' } });
			await fireEvent.submit(form);

			const error = await screen.findByText('"31 FEB 1900" is not a real calendar date');
			expect(error.id).toBe('date-error');
			expect(date.getAttribute('aria-invalid')).toBe('true');
			expect(date.getAttribute('aria-describedby')).toBe('date-error');
			await waitFor(() => expect(document.activeElement).toBe(date));
			expect(within(form).queryByRole('button', { name: 'Keep as text' })).toBeNull();
		});

		it('offers to keep an unreadable date as text when adding', async () => {
			api.createPersonLifeEvent
				.mockRejectedValueOnce({
					status: 400,
					code: 'VALIDATION_ERROR',
					message: 'invalid input: date: "Sept 5, 1850" is not a recognized date',
					details: { field: 'date', unreadable: true }
				})
				.mockResolvedValueOnce(burial);
			render(LifeEventSection, { personId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));
			await fireEvent.change(screen.getByLabelText(/^Type/), { target: { value: 'person_burial' } });
			await fireEvent.input(screen.getByLabelText('Date'), { target: { value: 'Sept 5, 1850' } });
			await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

			expect(await screen.findByText('"Sept 5, 1850" is not a recognized date')).toBeTruthy();
			await fireEvent.click(screen.getByRole('button', { name: 'Keep as text' }));
			await waitFor(() => expect(api.createPersonLifeEvent).toHaveBeenCalledTimes(2));
			expect(api.createPersonLifeEvent.mock.calls[1][1].date).toBe('(Sept 5, 1850)');
		});

		it('offers no edit or delete on a birth or death row the person record holds', async () => {
			api.getPersonLifeEvents.mockResolvedValue(
				list(lifeEvent({ id: 'other-death', fact_type: 'person_death', date: { raw: '1902', year: 1902 } }))
			);
			render(LifeEventSection, { personId: PERSON_ID });

			const row = rowFor(await screen.findByText('Death').then((el) => el.textContent!));
			expect(within(row).queryByRole('button')).toBeNull();
		});
	});

	describe('delete', () => {
		it('deletes an event after a confirmation, at the version it was read at', async () => {
			api.deleteLifeEvent.mockResolvedValue(undefined);
			render(LifeEventSection, { personId: PERSON_ID });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));

			const dialog = await screen.findByRole('alertdialog');
			expect(within(dialog).getByText('Delete this burial?')).toBeTruthy();
			expect(api.deleteLifeEvent).not.toHaveBeenCalled();
			api.getPersonLifeEvents.mockResolvedValue(list(service, undated));
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(api.deleteLifeEvent).toHaveBeenCalledWith('burial', 1));
			await waitFor(() => expect(screen.queryByText('Burial')).toBeNull());
		});

		it('shows a refusal, such as an event a citation names, in the dialog', async () => {
			api.deleteLifeEvent.mockRejectedValue({
				status: 409,
				code: 'CONFLICT',
				message: 'life event has citations and cannot be deleted'
			});
			render(LifeEventSection, { personId: PERSON_ID });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			const dialog = await screen.findByRole('alertdialog');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

			expect(await within(dialog).findByText('life event has citations and cannot be deleted')).toBeTruthy();
		});

		it('says so when the event changed since it was read, and re-reads the list', async () => {
			api.deleteLifeEvent.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
			render(LifeEventSection, { personId: PERSON_ID });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			expect(await screen.findByText(/changed elsewhere, so it was not deleted/)).toBeTruthy();
			await waitFor(() => expect(api.getPersonLifeEvents).toHaveBeenCalledTimes(2));
		});
	});

	it('shows a viewer the list and no add, edit or delete control (ADR-007)', async () => {
		signInAs('viewer');
		render(LifeEventSection, { personId: PERSON_ID });

		await screen.findByText('Burial');
		expect(screen.getAllByRole('listitem')).toHaveLength(3);
		expect(screen.queryByRole('button', { name: 'Add event' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
	});

	it('invites a viewer with no events to nothing', async () => {
		signInAs('viewer');
		api.getPersonLifeEvents.mockResolvedValue(list());
		render(LifeEventSection, { personId: PERSON_ID });

		await screen.findByText('No life events yet.');
		expect(screen.queryByText(/Add a burial/)).toBeNull();
		expect(screen.queryByRole('button')).toBeNull();
	});
});
