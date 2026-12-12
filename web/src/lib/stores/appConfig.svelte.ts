/**
 * App Config Store
 *
 * Fetches application configuration from the backend (e.g., demo mode status,
 * whether the server's geocoder is enabled, #1562, and the media upload limit,
 * #1866).
 * Loaded once on app startup via the root layout.
 */

interface AppConfig {
	demo_mode: boolean;
	/** Whether `GET /geocode` may be called; the lookup controls are hidden when not (#1607). */
	geocoder_enabled: boolean;
	/** The largest media file, in bytes, the server accepts (`MEDIA_MAX_FILE_SIZE_MB`, #1866). */
	media_max_file_size: number;
}

/** The server's default media upload limit, used until the config loads. */
const DEFAULT_MEDIA_MAX_FILE_SIZE = 10 * 1024 * 1024;

let config = $state<AppConfig>({
	demo_mode: false,
	geocoder_enabled: false,
	media_max_file_size: DEFAULT_MEDIA_MAX_FILE_SIZE
});

export async function loadAppConfig(): Promise<void> {
	try {
		const res = await fetch('/api/v1/config');
		if (res.ok) {
			const data = await res.json();
			config.demo_mode = data.demo_mode ?? false;
			config.geocoder_enabled = data.geocoder_enabled ?? false;
			config.media_max_file_size = data.media_max_file_size ?? DEFAULT_MEDIA_MAX_FILE_SIZE;
		}
	} catch {
		// Silently fail - defaults are safe
	}
}

export async function resetDemo(): Promise<boolean> {
	try {
		const res = await fetch('/api/v1/demo/reset', { method: 'POST' });
		return res.ok;
	} catch {
		return false;
	}
}

export function getAppConfig(): AppConfig {
	return config;
}
