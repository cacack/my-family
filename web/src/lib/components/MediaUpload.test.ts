import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/svelte';
import MediaUpload from './MediaUpload.svelte';
import { getAppConfig } from '#lib/stores/appConfig.svelte.js';

const MB = 1024 * 1024;

/** A PNG file reporting size bytes, without allocating them. */
function pngOfSize(size: number): File {
	const file = new File(['x'], 'smith-john_letter_1925_001.png', { type: 'image/png' });
	Object.defineProperty(file, 'size', { value: size });
	return file;
}

function pick(container: HTMLElement, file: File) {
	const input = container.querySelector('input[type="file"]') as HTMLInputElement;
	fireEvent.change(input, { target: { files: [file] } });
}

describe('MediaUpload size limit (#1866)', () => {
	afterEach(() => {
		getAppConfig().media_max_file_size = null;
	});

	it('leaves the size to the server until its limit is known', async () => {
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		expect(screen.getByText('Images, PDFs, and documents')).toBeTruthy();

		pick(container, pngOfSize(14 * MB));
		expect(await screen.findByDisplayValue('smith-john_letter_1925_001')).toBeTruthy();
		expect(screen.queryByText(/File is too large/)).toBeNull();
	});

	it('shows the 10MB default in the hint and the too-large message', async () => {
		getAppConfig().media_max_file_size = 10 * MB;
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		expect(screen.getByText('Images, PDFs, and documents up to 10MB')).toBeTruthy();

		pick(container, pngOfSize(11 * MB));
		expect((await screen.findByRole('alert')).textContent).toContain('Maximum size is 10MB');
	});

	it('shows and enforces the limit the server reports', async () => {
		getAppConfig().media_max_file_size = 50 * MB;
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });
		expect(screen.getByText('Images, PDFs, and documents up to 50MB')).toBeTruthy();

		pick(container, pngOfSize(51 * MB));
		expect((await screen.findByRole('alert')).textContent).toContain('Maximum size is 50MB. Your file is 51.0MB.');
	});

	it('accepts a file under the reported limit', async () => {
		getAppConfig().media_max_file_size = 50 * MB;
		const { container } = render(MediaUpload, { ownerType: 'person', ownerId: 'p1' });

		pick(container, pngOfSize(14 * MB));
		expect(await screen.findByDisplayValue('smith-john_letter_1925_001')).toBeTruthy();
		expect(screen.queryByText(/File is too large/)).toBeNull();
	});
});
