import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import LifeEventSection from './LifeEventSection.svelte';
import PersonPlaces from './PersonPlaces.svelte';
import * as apiModule from '#lib/api/client.js';
import type { LifeEvent, PersonDetail } from '#lib/api/client.js';
import { signInAs } from '#lib/test/roles.js';
import { FAMILY_LIFE_EVENT_TYPE_OPTIONS, PERSON_LIFE_EVENT_TYPE_OPTIONS } from '#lib/utils/enumOptions.js';

vi.mock('#lib/api/client.js', async (importOriginal) => {
	const actual = await importOriginal<typeof apiModule>();
	return {
		...actual,
		api: {
			getPersonLifeEvents: vi.fn(),
			getFamilyLifeEvents: vi.fn(),
			createPersonLifeEvent: vi.fn(),
			createFamilyLifeEvent: vi.fn(),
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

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

		it('labels a negative assertion as what did not happen, with Delete as its only control', async () => {
			api.getPersonLifeEvents.mockResolvedValue(list(noDeath));
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

			const row = rowFor(await screen.findByText('No death').then((el) => el.textContent!));
			expect(within(row).queryByText('Death')).toBeNull();
			expect(within(row).getAllByRole('button').map((b) => b.textContent?.trim())).toEqual(['Delete']);
		});

		it("leaves out a row holding the record death's detail and hands it to the page", async () => {
			const onLoaded = vi.fn();
			api.getPersonLifeEvents.mockResolvedValue(list(burial, deathDetail));
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onLoaded });

			await screen.findByText('Burial');
			expect(screen.getAllByRole('listitem')).toHaveLength(1);
			expect(onLoaded).toHaveBeenCalledWith([burial, deathDetail]);
		});

		it('offers Delete on a competing death but not on the row holding the record death\'s detail, which the API refuses (#2063)', async () => {
			const competing = lifeEvent({ id: 'competing', fact_type: 'person_death', cause: 'Fever' });
			api.getPersonLifeEvents.mockResolvedValue(list(deathDetail, competing));
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

			await screen.findByText('Death');
			const rows = screen.getAllByRole('listitem');
			expect(rows).toHaveLength(1);
			expect(within(rows[0]).getAllByRole('button').map((b) => b.textContent?.trim())).toEqual(['Delete']);
		});

		it('shows an empty state for a person with none', async () => {
			api.getPersonLifeEvents.mockResolvedValue(list());
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

			expect(await screen.findByText('No life events yet.')).toBeTruthy();
			expect(screen.queryByRole('list')).toBeNull();
		});

		it('offers a retry when the list fails to load', async () => {
			vi.spyOn(console, 'error').mockImplementation(() => {});
			api.getPersonLifeEvents.mockRejectedValueOnce(new Error('boom'));
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

			await fireEvent.click(await screen.findByRole('button', { name: 'Retry' }));
			expect(await screen.findByText('Burial')).toBeTruthy();
		});
		it("ignores the last person's list when it arrives after the next person's", async () => {
			const onLoaded = vi.fn();
			let resolveFirst!: (value: ReturnType<typeof list>) => void;
			api.getPersonLifeEvents
				.mockReturnValueOnce(new Promise((resolve) => (resolveFirst = resolve)))
				.mockResolvedValueOnce(list(lifeEvent({ id: 'b-burial', owner_id: 'p2', fact_type: 'person_burial' })));
			const { rerender } = render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onLoaded });

			await rerender({ ownerType: 'person', ownerId: 'p2', onLoaded });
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
			const { unmount } = render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onLoaded });

			unmount();
			resolveFirst(list(deathDetail));
			await new Promise((resolve) => setTimeout(resolve, 0));

			expect(onLoaded).not.toHaveBeenCalled();
		});

		it("keeps a save conflict's fresh list over an older read still in flight (#1954)", async () => {
			let rejectUpdate!: (reason: unknown) => void;
			api.updateLifeEvent.mockReturnValueOnce(new Promise((_, reject) => (rejectUpdate = reject)));
			api.deleteLifeEvent.mockResolvedValue(undefined);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await editRow('· Military service');
			await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Baton Rouge' } });
			await fireEvent.submit(form);

			// While the save is out, a delete reads the list again, slowly.
			let resolveOlder!: (value: ReturnType<typeof list>) => void;
			api.getPersonLifeEvents
				.mockReturnValueOnce(new Promise((resolve) => (resolveOlder = resolve)))
				.mockResolvedValueOnce(list({ ...service, version: 5 }, { ...undated, place: 'Skibbereen, Cork' }));
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));
			await waitFor(() => expect(api.getPersonLifeEvents).toHaveBeenCalledTimes(2));

			// The save's stale version reads the list afresh, then the older read lands.
			rejectUpdate({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
			await waitFor(() => expect(api.getPersonLifeEvents).toHaveBeenCalledTimes(3));
			await screen.findByText('Skibbereen, Cork');
			resolveOlder(list(service, undated));
			await new Promise((resolve) => setTimeout(resolve, 0));

			expect(screen.getByText('Skibbereen, Cork')).toBeTruthy();
			expect(screen.queryByText('Loading life events...')).toBeNull();
		});
		it("clears a failed re-read once a save conflict's own read succeeds, showing the conflict", async () => {
			vi.spyOn(console, 'error').mockImplementation(() => {});
			let rejectUpdate!: (reason: unknown) => void;
			api.updateLifeEvent.mockReturnValueOnce(new Promise((_, reject) => (rejectUpdate = reject)));
			api.deleteLifeEvent.mockResolvedValue(undefined);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await editRow('· Military service');
			await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Baton Rouge' } });
			await fireEvent.submit(form);

			// While the save is out, a delete's re-read fails.
			api.getPersonLifeEvents
				.mockRejectedValueOnce(new Error('boom'))
				.mockResolvedValueOnce(list({ ...service, version: 5 }, undated));
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));
			expect(await screen.findByRole('button', { name: 'Retry' })).toBeTruthy();

			rejectUpdate({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });

			expect(await screen.findByText(/was changed elsewhere while you were editing/)).toBeTruthy();
			expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
		});
	});

	describe('add', () => {
		it('offers only the types the API accepts for a person, not birth or death', async () => {
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));
			await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

			expect((await screen.findByRole('alert')).textContent).toContain('Choose a type.');
			expect(api.createPersonLifeEvent).not.toHaveBeenCalled();
		});
	});

	describe('edit', () => {
		it('sends only the changed fields, clearing an emptied one, and shows the saved event', async () => {
			api.updateLifeEvent.mockResolvedValue(service);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));
			await fireEvent.change(screen.getByLabelText(/^Type/), { target: { value: 'person_burial' } });
			await fireEvent.input(screen.getByLabelText('Date'), { target: { value: 'Sept 5, 1850' } });
			await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

			expect(await screen.findByText('"Sept 5, 1850" is not a recognized date')).toBeTruthy();
			await fireEvent.click(screen.getByRole('button', { name: 'Keep as text' }));
			await waitFor(() => expect(api.createPersonLifeEvent).toHaveBeenCalledTimes(2));
			expect(api.createPersonLifeEvent.mock.calls[1][1].date).toBe('(Sept 5, 1850)');
		});

		it('offers delete but no edit on a birth or death row the person record holds (#1951)', async () => {
			api.getPersonLifeEvents.mockResolvedValue(
				list(lifeEvent({ id: 'other-death', fact_type: 'person_death', date: { raw: '1902', year: 1902 } }))
			);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

			const row = rowFor(await screen.findByText('Death').then((el) => el.textContent!));
			expect(within(row).queryByRole('button', { name: 'Edit' })).toBeNull();
			expect(within(row).getByRole('button', { name: 'Delete' })).toBeTruthy();
		});
	});

	describe('coordinates (#1948)', () => {
		const located = { ...burial, place_latitude: 'N42.6334', place_longitude: 'W71.3162' };

		async function openAdd(place = 'St. Patrick Cemetery, Lowell') {
			await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));
			await fireEvent.change(screen.getByLabelText(/^Type/), { target: { value: 'person_burial' } });
			await fireEvent.input(screen.getByLabelText('Place'), { target: { value: place } });
			return screen.getByRole('form', { name: 'Add a life event' }) as HTMLFormElement;
		}

		it('offers latitude and longitude under the place on the add form, and sends the pair in GEDCOM form', async () => {
			api.createPersonLifeEvent.mockResolvedValue(located);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await openAdd();

			const group = within(form).getByRole('group', { name: 'Place coordinates' });
			await fireEvent.input(within(group).getByLabelText('Latitude'), { target: { value: '42.6334' } });
			await fireEvent.input(within(group).getByLabelText('Longitude'), { target: { value: '-71.3162' } });
			await fireEvent.submit(form);

			await waitFor(() =>
				expect(api.createPersonLifeEvent).toHaveBeenCalledWith(PERSON_ID, {
					fact_type: 'person_burial',
					place: 'St. Patrick Cemetery, Lowell',
					place_latitude: 'N42.6334',
					place_longitude: 'W71.3162'
				})
			);
		});

		it('rejects a half-filled pair on the empty input, without saving', async () => {
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await openAdd();
			await fireEvent.input(within(form).getByLabelText('Latitude'), { target: { value: '42.6334' } });
			await fireEvent.submit(form);

			const longitude = within(form).getByLabelText('Longitude');
			const error = await screen.findByText('Enter a longitude too, or clear the latitude.');
			expect(error.id).toBe('event-place-longitude-error');
			expect(longitude.getAttribute('aria-invalid')).toBe('true');
			expect(longitude.getAttribute('aria-describedby')).toBe('event-place-longitude-error');
			await waitFor(() => expect(document.activeElement).toBe(longitude));
			expect(api.createPersonLifeEvent).not.toHaveBeenCalled();
		});

		it('rejects a pair out of range, or one with no place, on the field', async () => {
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await openAdd('');
			await fireEvent.input(within(form).getByLabelText('Latitude'), { target: { value: '42.6' } });
			await fireEvent.input(within(form).getByLabelText('Longitude'), { target: { value: '-200' } });
			await fireEvent.submit(form);
			expect(await screen.findByText('Longitude must be between -180 and 180.')).toBeTruthy();

			await fireEvent.input(within(form).getByLabelText('Longitude'), { target: { value: '-71.3' } });
			await fireEvent.submit(form);
			expect(await screen.findByText('Enter a place name for these coordinates.')).toBeTruthy();
			expect(api.createPersonLifeEvent).not.toHaveBeenCalled();
		});

		it("shows the stored pair on the edit form, and sends only a changed pair, or both nulls when it's cleared", async () => {
			api.getPersonLifeEvents.mockResolvedValue(list(located));
			api.updateLifeEvent.mockResolvedValue(located);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			let form = await editRow('Burial');

			const latitude = within(form).getByLabelText('Latitude') as HTMLInputElement;
			const longitude = within(form).getByLabelText('Longitude') as HTMLInputElement;
			expect([latitude.value, longitude.value]).toEqual(['42.6334', '-71.3162']);
			// Left as stored, the pair is not sent.
			await fireEvent.input(within(form).getByLabelText('Description'), { target: { value: 'Family plot' } });
			await fireEvent.submit(form);
			await waitFor(() =>
				expect(api.updateLifeEvent).toHaveBeenLastCalledWith('burial', { version: 1, description: 'Family plot' })
			);

			form = await editRow('Burial');
			await fireEvent.input(within(form).getByLabelText('Latitude'), { target: { value: '-33.8688' } });
			await fireEvent.submit(form);
			await waitFor(() =>
				expect(api.updateLifeEvent).toHaveBeenLastCalledWith('burial', {
					version: 1,
					place_latitude: 'S33.8688',
					place_longitude: 'W71.3162'
				})
			);

			form = await editRow('Burial');
			await fireEvent.input(within(form).getByLabelText('Latitude'), { target: { value: '' } });
			await fireEvent.input(within(form).getByLabelText('Longitude'), { target: { value: '' } });
			await fireEvent.submit(form);
			await waitFor(() =>
				expect(api.updateLifeEvent).toHaveBeenLastCalledWith('burial', {
					version: 1,
					place_latitude: null,
					place_longitude: null
				})
			);
		});

		it('rejects a half-cleared pair on the edit form', async () => {
			api.getPersonLifeEvents.mockResolvedValue(list(located));
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await editRow('Burial');
			await fireEvent.input(within(form).getByLabelText('Longitude'), { target: { value: '' } });
			await fireEvent.submit(form);

			expect((await screen.findByText('Enter a longitude too, or clear the latitude.')).id).toBe(
				'event-place-longitude-error'
			);
			expect(api.updateLifeEvent).not.toHaveBeenCalled();
		});

		it("hints at the place's own pair while the event has none", async () => {
			api.getPersonLifeEvents.mockResolvedValue(
				list({ ...burial, place_resolved: { id: 'pl', latitude: 'N42.6334', longitude: 'W71.3162' } })
			);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			const form = await editRow('Burial');

			expect(within(form).getByTestId('coordinates-place-hint').textContent).toContain('42.6334, -71.3162');
		});

		it("draws a saved pair as a marker on the person's Places map", async () => {
			const onLoaded = vi.fn();
			api.getPersonLifeEvents.mockResolvedValue(list());
			api.createPersonLifeEvent.mockResolvedValue(located);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onLoaded });
			const form = await openAdd();
			await fireEvent.input(within(form).getByLabelText('Latitude'), { target: { value: '42.6334' } });
			await fireEvent.input(within(form).getByLabelText('Longitude'), { target: { value: '-71.3162' } });
			// The list read after the save returns the event with the pair the API stored.
			api.getPersonLifeEvents.mockResolvedValue(list(located));
			await fireEvent.submit(form);
			await waitFor(() => expect(onLoaded).toHaveBeenLastCalledWith([located]));

			// The person page hands the section's rows to the map.
			const person = { id: PERSON_ID, given_name: 'Patrick', surname: 'Clancy', version: 1 } as PersonDetail;
			render(PersonPlaces, { person, lifeEvents: onLoaded.mock.lastCall![0] });
			await waitFor(() => expect(document.querySelectorAll('.marker')).toHaveLength(1));
			expect(document.querySelector('.marker')?.getAttribute('aria-label')).toBe(
				'1. Burial, 18 MAR 1901, St. Patrick Cemetery, Lowell'
			);
		});
	});

	describe('delete', () => {
		it('deletes an event after a confirmation, at the version it was read at', async () => {
			api.deleteLifeEvent.mockResolvedValue(undefined);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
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

		it('tells the page after a delete, so it can re-read the media the delete moved, and focuses the heading', async () => {
			api.deleteLifeEvent.mockResolvedValue(undefined);
			const onDeleted = vi.fn();
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onDeleted });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			api.getPersonLifeEvents.mockResolvedValue(list(service, undated));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
			await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('heading', { name: /^Life events/ })));
		});

		it('does not tell the page when the delete is refused', async () => {
			api.deleteLifeEvent.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
			const onDeleted = vi.fn();
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID, onDeleted });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			expect(await screen.findByText(/changed elsewhere, so it was not deleted/)).toBeTruthy();
			expect(onDeleted).not.toHaveBeenCalled();
		});

		it('deletes an imported negative assertion such as NO BIRT (#1951)', async () => {
			const noBirth = lifeEvent({ id: 'no-birth', fact_type: 'person_birth', is_negated: true, version: 3 });
			api.getPersonLifeEvents.mockResolvedValue(list(noBirth, burial));
			api.deleteLifeEvent.mockResolvedValue(undefined);
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			await screen.findByText('No birth');
			await fireEvent.click(within(rowFor('No birth')).getByRole('button', { name: 'Delete' }));

			const dialog = await screen.findByRole('alertdialog');
			expect(within(dialog).getByText('Delete "No birth"?')).toBeTruthy();
			api.getPersonLifeEvents.mockResolvedValue(list(burial));
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

			await waitFor(() => expect(api.deleteLifeEvent).toHaveBeenCalledWith('no-birth', 3));
			await waitFor(() => expect(screen.queryByText('No birth')).toBeNull());
		});

		it('shows a refusal, such as an event a citation names, in the dialog', async () => {
			api.deleteLifeEvent.mockRejectedValue({
				status: 409,
				code: 'CONFLICT',
				message: 'life event has citations and cannot be deleted'
			});
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			const dialog = await screen.findByRole('alertdialog');
			await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

			expect(await within(dialog).findByText('life event has citations and cannot be deleted')).toBeTruthy();
		});

		it('says so when the event changed since it was read, and re-reads the list', async () => {
			api.deleteLifeEvent.mockRejectedValue({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
			render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });
			await screen.findByText('Burial');
			await fireEvent.click(within(rowFor('Burial')).getByRole('button', { name: 'Delete' }));
			await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }));

			expect(await screen.findByText(/changed elsewhere, so it was not deleted/)).toBeTruthy();
			await waitFor(() => expect(api.getPersonLifeEvents).toHaveBeenCalledTimes(2));
		});
	});

	it('shows a viewer the list and no add, edit or delete control (ADR-007)', async () => {
		signInAs('viewer');
		render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

		await screen.findByText('Burial');
		expect(screen.getAllByRole('listitem')).toHaveLength(3);
		expect(screen.queryByRole('button', { name: 'Add event' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
	});

	it('invites a viewer with no events to nothing', async () => {
		signInAs('viewer');
		api.getPersonLifeEvents.mockResolvedValue(list());
		render(LifeEventSection, { ownerType: 'person', ownerId: PERSON_ID });

		await screen.findByText('No life events yet.');
		expect(screen.queryByText(/Add a burial/)).toBeNull();
		expect(screen.queryByRole('button')).toBeNull();
	});
});

// The family page's section (#1949): the same list and controls as a
// person's, over the family's endpoints and types.
describe('LifeEventSection for a family', () => {
	const FAMILY_ID = 'f1';
	const familyEvent = (overrides: Partial<LifeEvent>) =>
		lifeEvent({ owner_type: 'family', owner_id: FAMILY_ID, ...overrides });
	const engagement = familyEvent({
		id: 'engagement',
		fact_type: 'family_engagement',
		date: { raw: '3 JUN 1849', year: 1849, month: 6, day: 3 },
		place: 'Cork, Ireland',
		version: 1
	});
	const contract = familyEvent({
		id: 'contract',
		fact_type: 'family_marriage_contract',
		type_detail: 'Dowry agreement',
		date: { raw: '1 SEP 1849', year: 1849, month: 9, day: 1 },
		place: 'Skibbereen',
		description: 'Witnessed by the parish priest',
		version: 2
	});
	const residence = familyEvent({ id: 'residence', fact_type: 'family_residence', place: 'Lowell' });
	const noMarriage = familyEvent({ id: 'no-marriage', fact_type: 'family_marriage', is_negated: true });
	const marriageDetail = familyEvent({ id: 'marriage-detail', fact_type: 'family_marriage', holds_record_detail: true });

	function renderFamily() {
		return render(LifeEventSection, { ownerType: 'family', ownerId: FAMILY_ID });
	}

	beforeEach(() => {
		vi.clearAllMocks();
		signInAs('editor');
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, contract, residence));
	});

	it("lists the family's events in date order with type, detail, date, place and description", async () => {
		renderFamily();

		await screen.findByText('Engagement');
		const rows = screen.getAllByRole('listitem');
		expect(rows.map((row) => row.querySelector('.event-type strong')?.textContent)).toEqual([
			'Engagement',
			'Marriage contract',
			'Residence'
		]);
		const second = within(rows[1]);
		expect(second.getByText(apiModule.formatGenDate(contract.date!))).toBeTruthy();
		expect(second.getByText('· Dowry agreement')).toBeTruthy();
		expect(second.getByText('Skibbereen')).toBeTruthy();
		expect(second.getByText('Witnessed by the parish priest')).toBeTruthy();
		expect(within(rows[2]).getByText('No date')).toBeTruthy();
		expect(api.getFamilyLifeEvents).toHaveBeenCalledWith(FAMILY_ID);
		expect(api.getPersonLifeEvents).not.toHaveBeenCalled();
	});

	it('shows an empty state for a family with none, inviting an editor to add one', async () => {
		api.getFamilyLifeEvents.mockResolvedValue(list());
		renderFamily();

		expect(await screen.findByText('No life events yet.')).toBeTruthy();
		expect(screen.getByText(/Add an engagement, a divorce/)).toBeTruthy();
		expect(screen.queryByRole('list')).toBeNull();
	});

	it("leaves out the row holding the record marriage's detail, and offers only Delete on a negated marriage", async () => {
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, noMarriage, marriageDetail));
		renderFamily();

		await screen.findByText('No marriage');
		expect(screen.getAllByRole('listitem')).toHaveLength(2);
		expect(within(rowFor('No marriage')).getAllByRole('button').map((b) => b.textContent?.trim())).toEqual(['Delete']);
	});

	it('offers only the family life event types and adds one to the family', async () => {
		const added = familyEvent({ id: 'divorce', fact_type: 'family_divorce' });
		api.createFamilyLifeEvent.mockResolvedValue(added);
		renderFamily();
		await fireEvent.click(await screen.findByRole('button', { name: 'Add event' }));

		const select = screen.getByLabelText(/^Type/) as HTMLSelectElement;
		const offered = [...select.options].filter((o) => !o.disabled).map((o) => o.value);
		expect(offered).toEqual(FAMILY_LIFE_EVENT_TYPE_OPTIONS.map((o) => o.value));
		expect(screen.getByText('The marriage is edited on the family.')).toBeTruthy();

		await fireEvent.change(select, { target: { value: 'family_divorce' } });
		await fireEvent.input(screen.getByLabelText('Date'), { target: { value: '1872' } });
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, contract, residence, added));
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a life event' }));

		await waitFor(() =>
			expect(api.createFamilyLifeEvent).toHaveBeenCalledWith(FAMILY_ID, { fact_type: 'family_divorce', date: '1872' })
		);
		expect(await screen.findByText('Divorce')).toBeTruthy();
		expect(api.createPersonLifeEvent).not.toHaveBeenCalled();
	});

	it('edits an event, sending only the changed field', async () => {
		api.updateLifeEvent.mockResolvedValue(contract);
		renderFamily();
		const form = await editRow('· Dowry agreement');

		await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Bantry' } });
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, { ...contract, place: 'Bantry', version: 3 }, residence));
		await fireEvent.submit(form);

		await waitFor(() => expect(api.updateLifeEvent).toHaveBeenCalledWith('contract', { version: 2, place: 'Bantry' }));
		expect(await screen.findByText('Bantry')).toBeTruthy();
	});

	it('opens the save-conflict flow on a stale version, comparing with the family list as now saved', async () => {
		api.updateLifeEvent.mockRejectedValueOnce({ status: 409, code: 'VERSION_CONFLICT', message: 'version conflict' });
		renderFamily();
		const form = await editRow('· Dowry agreement');

		await fireEvent.input(within(form).getByLabelText('Place'), { target: { value: 'Bantry' } });
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, { ...contract, place: 'Clonakilty', version: 4 }, residence));
		await fireEvent.submit(form);

		const alert = await screen.findByText(/was changed elsewhere while you were editing/);
		const conflict = alert.closest('[role="alert"]') as HTMLElement;
		expect(within(conflict).getByTestId('mine').textContent).toBe('Bantry');
		expect(within(conflict).getByTestId('latest').textContent).toBe('Clonakilty');
		expect(api.getFamilyLifeEvents).toHaveBeenCalledTimes(2);
	});

	it('deletes an event from the family', async () => {
		api.deleteLifeEvent.mockResolvedValue(undefined);
		renderFamily();
		await screen.findByText('Residence');
		await fireEvent.click(within(rowFor('Residence')).getByRole('button', { name: 'Delete' }));

		const dialog = await screen.findByRole('alertdialog');
		expect(within(dialog).getByText('It will be removed from this family. This cannot be undone.')).toBeTruthy();
		api.getFamilyLifeEvents.mockResolvedValue(list(engagement, contract));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		await waitFor(() => expect(api.deleteLifeEvent).toHaveBeenCalledWith('residence', 3));
		await waitFor(() => expect(screen.queryByText('Residence')).toBeNull());
	});

	it('shows a refused delete in the dialog, linking to the source of the citation that blocks it', async () => {
		api.deleteLifeEvent.mockRejectedValue({
			status: 409,
			code: 'CONFLICT',
			message: 'Life event is cited from the source "Parish register" and cannot be deleted.',
			details: { citation_id: 'c1', source_id: 's1' }
		});
		renderFamily();
		await screen.findByText('Engagement');
		await fireEvent.click(within(rowFor('Engagement')).getByRole('button', { name: 'Delete' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

		const alert = await within(dialog).findByRole('alert');
		expect(alert.textContent).toContain('cited from the source "Parish register"');
		expect(within(alert).getByRole('link', { name: 'Open the citing source' }).getAttribute('href')).toBe('/sources/s1');
	});

	it('shows a viewer the list and no add, edit or delete control', async () => {
		signInAs('viewer');
		renderFamily();

		await screen.findByText('Engagement');
		expect(screen.getAllByRole('listitem')).toHaveLength(3);
		expect(screen.queryByRole('button')).toBeNull();
	});
});
